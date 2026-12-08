package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/company/service-registry/internal/secrets"
	"path/filepath"
	"testing"
)

func TestSecretGroupsSQLite(t *testing.T) {
	d := newTestDatabase(t)
	defer d.Close()
	secretGroupsContract(t, d)
}
func TestSecretGroupsPostgres(t *testing.T) {
	secretGroupsContract(t, postgresContractDB(t, context.Background()))
}
func secretGroupsContract(t *testing.T, d *Database) {
	ctx := t.Context()
	actor := AdminActor{Name: "fixture"}
	check := createTestHealthCheck(t, ctx, d)
	target, err := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	profile := secrets.Profile{ID: "core", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://example.test", AccessTokenEnv: "ALAUDA_INFISICAL_FIXTURE_TOKEN"}
	p, err := d.SaveSecretProvider(ctx, actor, secrets.Provider{Name: "Provider", Profile: profile.ID, Endpoint: profile.Endpoint, Environment: target.EnvironmentID, ProviderEnvironment: "dev", Project: "project", Source: "Core", Path: "/", Timeout: 2, Enabled: true}, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	g, err := d.SaveSecretGroup(ctx, actor, SecretGroup{Name: "Redis", ProviderID: p.ID, Enabled: true, References: []secrets.Reference{{Alias: "password", Path: "/redis", Key: "PASSWORD", Enabled: true}, {Alias: "username", Path: "/redis", Key: "USER", Enabled: true}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.References) != 2 || !g.References[0].Reusable || g.References[0].Destination.Valid() {
		t.Fatal("consumer scope persisted")
	}
	original := g
	original.References = append([]secrets.Reference{}, g.References...)
	e, err := d.SecretEntry(ctx, g.References[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	stamp := e.DefinitionStamp()
	g.References[0].Alias = "renamed"
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, g.References[0].ID)
	if e.DefinitionStamp() != stamp || e.Reference.ID != original.References[0].ID {
		t.Fatal("alias invalidated identity")
	}
	if _, err = d.SaveSecretGroup(ctx, actor, original, false); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("lost update permitted", err)
	}
	g.References[1].Alias = "RENAMED"
	if _, err = d.SaveSecretGroup(ctx, actor, g, false); !errors.Is(err, ErrAdminInvalid) {
		t.Fatal("duplicate alias", err)
	}
	g.References[1].Alias = "username"
	b := secrets.Binding{CheckID: check.Id, CredentialID: g.References[0].ID, CredentialStamp: stamp, GroupID: g.ID}
	if err = d.SaveSecretBinding(ctx, actor, b, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SaveSecretGroup(ctx, actor, g, true); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("deleted used group", err)
	}
	removed := g
	removed.References = g.References[1:]
	if _, err = d.SaveSecretGroup(ctx, actor, removed, false); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("deleted used reference", err)
	}
	g.References[0].Key = "NEW_PASSWORD"
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, g.References[0].ID)
	if e.DefinitionStamp() == stamp {
		t.Fatal("location retained authorization")
	}
	g.Enabled = false
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, g.References[0].ID)
	if e.Reference.Enabled {
		t.Fatal("disabled group consumable")
	}
	groups, err := d.SecretGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].UsedBy != 1 {
		t.Fatal("group usage", err)
	}
}
func TestSecretGroupLegacyMigration(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var d *Database
			var err error
			if provider == "postgres" {
				d = openPostgresContractDB(t, ctx)
			} else {
				d, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "legacy.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
			}
			if err = runMigrationsBefore(ctx, d, "044_secret_groups.sql"); err != nil {
				t.Fatal(err)
			}
			check := createTestHealthCheck(t, ctx, d)
			target, _ := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
			profile := secrets.Profile{ID: "core", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://example.test", AccessTokenEnv: "ALAUDA_INFISICAL_FIXTURE_TOKEN"}
			p, err := d.SaveSecretProvider(ctx, AdminActor{Name: "fixture"}, secrets.Provider{Name: "Provider", Profile: profile.ID, Endpoint: profile.Endpoint, Environment: target.EnvironmentID, ProviderEnvironment: "dev", Project: "project", Source: "Core", Path: "/", Timeout: 2, Enabled: true}, profile, false)
			if err != nil {
				t.Fatal(err)
			}
			r := secrets.Reference{ID: "legacy", Name: "Legacy", ProviderID: p.ID, Path: "/redis", Key: "PASSWORD", Project: "project", ProviderEnvironment: "dev", Enabled: true, Revision: 1, Role: "credential", Destination: secrets.Destination{Service: target.ServiceID, Environment: target.EnvironmentID, Source: "Core", Host: "redis.example", Port: 6379, Protocol: "redis", Operation: "RedisPing"}}
			r.Approval = (secrets.Entry{Provider: p, Reference: r}).Stamp(profile)
			raw, _ := json.Marshal(r)
			_, err = d.Exec(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,environment_id,service_id,enabled) VALUES(?,?,?,?,?,?,?,1)", r.ID, p.ID, 1, string(raw), r.Name, target.EnvironmentID, target.ServiceID)
			if err != nil {
				t.Fatal(err)
			}
			if err = RunMigrations(ctx, d); err != nil {
				t.Fatal(err)
			}
			if err = RunMigrations(ctx, d); err != nil {
				t.Fatal(err)
			}
			e, err := d.SecretEntry(ctx, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if e.Reference.Reusable || e.Reference.GroupID == "" || e.Reference.Destination != r.Destination || e.Reference.Approval != e.Stamp(profile) {
				t.Fatal("legacy authority changed")
			}
			groups, err := d.SecretGroups(ctx)
			if err != nil || len(groups) != 1 {
				t.Fatal("migration not idempotent", err)
			}
		})
	}
}
