package storage

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

func TestRuntimeNetworkPersistenceAndMigration(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var db *Database
			if engine == "sqlite" {
				db = newTestDatabase(t)
				defer db.Close()
			} else {
				db = postgresContractDB(t, t.Context())
			}
			ctx := t.Context()
			actor := AdminActor{Name: "network-admin"}
			makeExecutor := func(mode string, ceiling bool) *health.Executor {
				d := &health.NetworkDeployment{ManagementMode: mode, CeilingEnabled: ceiling, CeilingDeclared: true}
				if ceiling {
					d.CeilingNetworks = []string{"192.168.0.109/32"}
				}
				return health.NewPolicyExecutor(health.TargetPolicy{Provider: db, Networks: []string{"192.168.0.109/32"}, NetworkSecurity: d})
			}
			publish := func(e *health.Executor) {
				t.Helper()
				if err := db.RecordNetworkDeployment(ctx, e.DeploymentFingerprint(), e.BuiltinNetworkRules(), e.NetworkBootstrap()); err != nil {
					t.Fatal(err)
				}
			}
			read := func() health.PolicySnapshot {
				t.Helper()
				s, err := db.NetworkPolicy(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			legacy := makeExecutor(health.DeploymentManaged, false)
			publish(legacy)
			rule, err := db.SaveNetworkRule(ctx, actor, "", health.NetworkRule{Name: "Infisical", Justification: "Isolated migration fixture", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true}, false)
			if err != nil {
				t.Fatal(err)
			}
			public := health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: "100.61.160.33", Port: 443, Protocol: "https"}, EnvironmentID: health.All, ServiceID: health.All, Source: "Core"}
			before, err := legacy.ExplainPolicy(ctx, public)
			if err != nil || before.ReasonCode != "DeploymentNetworkDenied" {
				t.Fatalf("legacy boundary: %+v %v", before, err)
			}
			runtime := makeExecutor(health.RuntimeManaged, false)
			publish(runtime)
			s := read()
			if s.Authorization == nil || !s.Authorization.LegacyImported || s.Authorization.AllowPublicHostnames || len(s.Authorization.Networks) != 1 || s.Authorization.Networks[0].Network != "192.168.0.109/32" || s.DefaultAction != "Deny" {
				t.Fatalf("unsafe migration: %+v", s)
			}
			saved, err := db.NetworkRule(ctx, rule.ID)
			if err != nil || saved.Version != rule.Version {
				t.Fatal("existing policy changed", err)
			}
			private := public
			private.Host = "192.168.0.109"
			decision, err := runtime.ExplainPolicy(ctx, private)
			if err != nil || decision.Decision != "Allowed" {
				t.Fatalf("legacy inherited grant not retained: %+v %v", decision, err)
			}
			version, _ := strconv.ParseInt(s.Version, 10, 64)
			if err = db.SaveNetworkAuthorization(ctx, actor, version, runtime.DeploymentFingerprint(), s.Authorization.Networks, true, false); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("expansion without confirmation", err)
			}
			if read().Version != s.Version {
				t.Fatal("rejected configuration changed revision")
			}
			if err = db.SaveNetworkAuthorization(ctx, actor, version, runtime.DeploymentFingerprint(), s.Authorization.Networks, true, true); err != nil {
				t.Fatal(err)
			}
			s = read()
			beforeNoOp := s.Version
			vNoOp, _ := strconv.ParseInt(s.Version, 10, 64)
			if err = db.SaveNetworkAuthorization(ctx, actor, vNoOp, runtime.DeploymentFingerprint(), s.Authorization.Networks, true, false); err != nil {
				t.Fatal(err)
			}
			if read().Version != beforeNoOp {
				t.Fatal("unchanged configuration invalidated policy revision")
			}
			version, _ = strconv.ParseInt(s.Version, 10, 64)
			p := secrets.Provider{Profile: secrets.RuntimeProfileID, Endpoint: "https://us.infisical.com", Environment: health.All}
			decision, err = runtime.ExplainProviderPolicy(ctx, p)
			if err != nil || decision.Decision != "Indeterminate" || decision.CandidateRuleID != rule.ID {
				t.Fatalf("hostname candidate: %+v %v", decision, err)
			}
			// Removal revokes eligibility even though the old imported Allow remains.
			if err = db.SaveNetworkAuthorization(ctx, actor, version, runtime.DeploymentFingerprint(), []health.ManagedNetwork{}, true, false); err != nil {
				t.Fatal(err)
			}
			s = read()
			publish(makeExecutor(health.RuntimeManaged, false))
			after := read()
			if after.Version != s.Version || len(after.Authorization.Networks) != 0 {
				t.Fatal("restart re-imported legacy bootstrap")
			}
			decision, err = runtime.ExplainPolicy(ctx, private)
			if err != nil || decision.ReasonCode != "ManagedNetworkDenied" {
				t.Fatalf("removed eligibility retained permission: %+v %v", decision, err)
			}
			// A single policy revision serializes complete configurations on both DBs.
			version, _ = strconv.ParseInt(after.Version, 10, 64)
			var wg sync.WaitGroup
			results := make(chan error, 2)
			start := make(chan struct{})
			for _, n := range []string{"10.0.0.1", "10.0.0.2"} {
				wg.Add(1)
				go func(network string) {
					defer wg.Done()
					<-start
					results <- db.SaveNetworkAuthorization(ctx, actor, version, runtime.DeploymentFingerprint(), []health.ManagedNetwork{{Network: network, Description: "fixture", Enabled: true}}, false, true)
				}(n)
			}
			close(start)
			wg.Wait()
			close(results)
			passed, conflicted := 0, 0
			for err := range results {
				if err == nil {
					passed++
				} else if errors.Is(err, ErrAdminConflict) {
					conflicted++
				} else {
					t.Fatal(err)
				}
			}
			if passed != 1 || conflicted != 1 {
				t.Fatalf("concurrent updates %d/%d", passed, conflicted)
			}
			s = read()
			if len(s.Authorization.Networks) != 1 || !s.Authorization.Networks[0].Enabled || s.Authorization.Networks[0].CreatedBy != actor.Name {
				t.Fatal("lost metadata or update")
			}
			// A failed audit write must roll back the entire configuration and revision.
			var document string
			if err = db.QueryRow(ctx, "SELECT authorization_document FROM network_policy_revision WHERE id=1").Scan(&document); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(ctx, "ALTER TABLE audit_logs RENAME TO audit_logs_fixture_saved"); err != nil {
				t.Fatal(err)
			}
			version, _ = strconv.ParseInt(s.Version, 10, 64)
			failure := db.SaveNetworkAuthorization(ctx, actor, version, runtime.DeploymentFingerprint(), []health.ManagedNetwork{}, true, true)
			if _, err = db.Exec(ctx, "ALTER TABLE audit_logs_fixture_saved RENAME TO audit_logs"); err != nil {
				t.Fatal(err)
			}
			if failure == nil {
				t.Fatal("missing audit allowed partial persistence")
			}
			failed := read()
			encoded, _ := json.Marshal(failed.Authorization)
			if failed.Version != s.Version || string(encoded) != document {
				t.Fatal("failed transaction partially applied")
			}
			var audits int
			if err = db.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action='authorization.update' AND status='success'").Scan(&audits); err != nil || audits != 3 {
				t.Fatalf("audit count %d %v", audits, err)
			}
			// Separate external restrictions survive public hostname eligibility.
			ceiling := makeExecutor(health.RuntimeManaged, true)
			publish(ceiling)
			decision, err = ceiling.ExplainPolicy(ctx, public)
			if err != nil || decision.ReasonCode != "ExternalDeploymentDenied" {
				t.Fatalf("external ceiling: %+v %v", decision, err)
			}
			if _, err = runtime.ExplainPolicy(ctx, private); !errors.Is(err, health.ErrNetworkPolicyUnavailable) {
				t.Fatal("stale deployment fingerprint admitted authorization", err)
			}
			recordedVersion := read().Version
			missingDeclaration := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.RuntimeManaged}})
			err = db.RecordNetworkDeployment(ctx, missingDeclaration.DeploymentFingerprint(), missingDeclaration.BuiltinNetworkRules(), missingDeclaration.NetworkBootstrap())
			if !errors.Is(err, ErrAdminProtected) || read().Version != recordedVersion {
				t.Fatal("omission silently removed an operator ceiling", err)
			}
			automaticRollback := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, Networks: []string{"192.168.0.109/32"}, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.DeploymentManaged, AutomaticMode: true}})
			err = db.RecordNetworkDeployment(ctx, automaticRollback.DeploymentFingerprint(), automaticRollback.BuiltinNetworkRules(), automaticRollback.NetworkBootstrap())
			if !errors.Is(err, ErrAdminProtected) || read().Version != recordedVersion {
				t.Fatal("stale automatic mode overwrote runtime management", err)
			}

		})
	}
}
