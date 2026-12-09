package storage

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/company/service-registry/internal/health"
)

func TestRetirementPreservesExistingHostnameScope(t *testing.T) {
	ctx := t.Context()
	db := newTestDatabase(t)
	defer db.Close()
	e := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly}})
	legacy := health.NetworkAuthorization{ManagementMode: health.PolicyOnly}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE network_policy_revision SET deployment_fingerprint=?,authorization_document=? WHERE id=1", e.DeploymentFingerprint(), string(raw)); err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "fixture"}
	rule, err := db.SaveNetworkRule(ctx, actor, "", health.NetworkRule{Name: "Old Redis", DestinationType: "Hostname", Destination: "fixture.example", Action: "Allow", Ports: "6379", Protocol: "redis", EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = db.RecordNetworkDeployment(ctx, e.DeploymentFingerprint(), e.BuiltinNetworkRules(), e.NetworkBootstrap()); err != nil {
			t.Fatal(err)
		}
	}
	migrated, err := db.NetworkRule(ctx, rule.ID)
	if err != nil || !migrated.LegacyPublicOnly || migrated.Version != rule.Version+1 {
		t.Fatalf("old grant changed or migration replayed: %+v %v", migrated, err)
	}
	migrated.LegacyPublicOnly = false
	migrated, err = db.SaveNetworkRule(ctx, actor, rule.ID, migrated, false)
	if err != nil || !migrated.LegacyPublicOnly {
		t.Fatal("an ordinary update cleared the preserved address scope", err)
	}
}

func TestLegacyEligibilityMigratesExactlyOnce(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "sqlite" {
				db = newTestDatabase(t)
				defer db.Close()
			} else {
				db = postgresContractDB(t, ctx)
			}
			e := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly, PortsDeclared: true}})
			legacy := health.NetworkAuthorization{ManagementMode: health.RuntimeManaged, Networks: []health.ManagedNetwork{{Network: "10.1.2.0/24", Enabled: true}}}
			raw, _ := json.Marshal(legacy)
			if _, err := db.Exec(ctx, "UPDATE network_policy_revision SET deployment_fingerprint=?,authorization_document=? WHERE id=1", e.NetworkBootstrap().PreviousRuntimeFingerprint, string(raw)); err != nil {
				t.Fatal(err)
			}
			actor := AdminActor{Name: "fixture"}
			rule, err := db.SaveNetworkRule(ctx, actor, "", health.NetworkRule{Name: "Private Redis", DestinationType: "CIDR", Destination: "10.1.0.0/16", Action: "Allow", Protocol: "redis", Ports: "6379", EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true}, false)
			if err != nil {
				t.Fatal(err)
			}
			publish := func() {
				t.Helper()
				if err := db.RecordNetworkDeployment(ctx, e.DeploymentFingerprint(), e.BuiltinNetworkRules(), e.NetworkBootstrap()); err != nil {
					t.Fatal(err)
				}
			}
			publish()
			after, err := db.NetworkPolicy(ctx)
			if err != nil || len(after.Rules) != 1 || after.Rules[0].ID != rule.ID || after.Rules[0].Destination != "10.1.2.0/24" || !after.Authorization.LegacyImported || len(after.Authorization.Networks) != 0 {
				t.Fatal(after, err)
			}
			if _, err = db.SaveNetworkRule(ctx, actor, rule.ID, after.Rules[0], true); err != nil {
				t.Fatal(err)
			}
			publish()
			publish()
			after, err = db.NetworkPolicy(ctx)
			if err != nil || len(after.Rules) != 0 {
				t.Fatal("deleted rule reappeared", after, err)
			}
		})
	}
}
func TestPreMarkerPortCeilingRequiresExplicitRemoval(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	old := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, Networks: []string{"10.0.0.0/8"}, Ports: []int{443}})
	if err := db.RecordNetworkDeployment(ctx, old.DeploymentFingerprint(), old.BuiltinNetworkRules()); err != nil {
		t.Fatal(err)
	}
	d := health.NetworkDeployment{ManagementMode: health.PolicyOnly, CeilingEnabled: true, CeilingNetworks: []string{"10.0.0.0/8"}}
	publish := func() error {
		e := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, Networks: []string{"10.0.0.0/8"}, NetworkSecurity: &d})
		return db.RecordNetworkDeployment(ctx, e.DeploymentFingerprint(), e.BuiltinNetworkRules(), e.NetworkBootstrap())
	}
	if err := publish(); !errors.Is(err, ErrAdminProtected) {
		t.Fatal("upgrade silently discarded the historical port boundary", err)
	}
	if err := publish(); !errors.Is(err, ErrAdminProtected) {
		t.Fatal("changed migration inputs accepted", err)
	}
}
