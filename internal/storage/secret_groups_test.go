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
	password, err := d.SaveRegisteredSecret(ctx, actor, secrets.Reference{Name: "Password", Source: "External", ProviderID: p.ID, Path: "/redis", Key: "PASSWORD", Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	username, err := d.SaveRegisteredSecret(ctx, actor, secrets.Reference{Name: "Username", Source: "External", ProviderID: p.ID, Path: "/redis", Key: "USER", Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := d.SaveSecretGroup(ctx, actor, SecretGroup{Name: "Redis", Enabled: true, References: []secrets.Reference{{ID: password.ID, Alias: "password"}, {ID: username.ID, Alias: "username"}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.References) != 2 || !g.References[0].Reusable || g.References[0].Destination.Valid() {
		t.Fatal("consumer scope persisted")
	}
	original := g
	original.References = append([]secrets.Reference{}, g.References...)
	e, err := d.SecretEntry(ctx, password.ID, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	stamp := e.DefinitionStamp()
	g.References[0].Alias = "renamed"
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, password.ID, g.ID)
	if e.DefinitionStamp() != stamp || e.Reference.ID != password.ID {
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
	b := secrets.Binding{CheckID: check.Id, CredentialID: password.ID, CredentialStamp: stamp, GroupID: g.ID}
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
	g.References = append(g.References, secrets.Reference{ID: password.ID, Alias: "fallback"})
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	var fallback secrets.Reference
	for _, member := range g.References {
		if member.Alias == "fallback" {
			fallback = member
		}
	}
	if fallback.MappingID == "" || fallback.MappingID == password.ID {
		t.Fatal("aliases did not get distinct mapping identities", fallback)
	}
	second, err := d.SecretEntry(ctx, password.ID, g.ID, fallback.MappingID)
	if err != nil || second.Reference.Alias != "fallback" {
		t.Fatal("alias retrieval mismatch", err)
	}
	if _, err := d.SecretEntry(ctx, username.ID, g.ID, fallback.MappingID); err == nil {
		t.Fatal("mapping ID could be reassigned to a different secret at resolution")
	}

	password.Key = "NEW_PASSWORD"
	password, err = d.SaveRegisteredSecret(ctx, actor, password, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, password.ID, g.ID)
	if e.DefinitionStamp() == stamp {
		t.Fatal("location retained authorization")
	}
	g.Enabled = false
	g, err = d.SaveSecretGroup(ctx, actor, g, false)
	if err != nil {
		t.Fatal(err)
	}
	e, _ = d.SecretEntry(ctx, password.ID, g.ID)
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
			check := seedLegacyHealthCheck(t, ctx, d)
			target := legacyHealthTarget(t, ctx, d, check.Id)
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
			if err = runMigrationsBefore(ctx, d, "049_registered_secrets.sql"); err != nil {
				t.Fatal(err)
			}
			groupID := "existing-group"
			registered := secrets.Reference{ID: "existing-reference", Name: "Monitor", GroupID: groupID,
				ProviderID: p.ID, Path: "/redis", Key: "PASSWORD", Enabled: true, Revision: 1, Reusable: true, Alias: "password"}
			data, _ := json.Marshal(registered)
			if _, err = d.Exec(ctx, "INSERT INTO secret_groups(id,provider_id,name,enabled,revision) VALUES(?,?,?,?,?)", groupID, p.ID, "Existing group", 1, 4); err != nil {
				t.Fatal(err)
			}
			if _, err = d.Exec(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,environment_id,service_id,enabled,group_id) VALUES(?,?,?,?,?,?,?,?,?)",
				registered.ID, p.ID, 1, string(data), registered.Name, "", "", 1, groupID); err != nil {
				t.Fatal(err)
			}
			var updated string
			if err = d.QueryRow(ctx, "SELECT updated_at FROM health_checks WHERE id=?", check.Id).Scan(&updated); err != nil {
				t.Fatal(err)
			}
			stamp := (secrets.Entry{Provider: p, Reference: registered}).DefinitionStamp()
			data, _ = json.Marshal(secrets.Binding{CheckID: check.Id, CredentialID: registered.ID, GroupID: groupID, Updated: updated,
				CredentialStamp: stamp, Revision: "original-binding"})
			if _, err = d.Exec(ctx, "INSERT INTO health_secret_bindings(check_id,credential_id,document) VALUES(?,?,?)", check.Id, registered.ID, string(data)); err != nil {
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
			if e.Reference.Reusable || e.Reference.Destination != r.Destination || e.Reference.Approval != e.Stamp(profile) {
				t.Fatal("legacy authority changed")
			}
			groups, err := d.SecretGroups(ctx)
			if err != nil || len(groups) != 2 {
				t.Fatal("migration not idempotent", err)
			}
			group, err := d.SecretGroup(ctx, groupID)
			if err != nil || group.Revision != 4 || group.UsedBy != 1 || len(group.References) != 1 || group.References[0].Alias != "password" {
				t.Fatal("group metadata or membership was lost", err)
			}
			bound, err := d.SecretBinding(ctx, check.Id)
			entry, lookupErr := d.SecretEntry(ctx, registered.ID, groupID)
			if err != nil || lookupErr != nil || bound.GroupID != groupID || bound.CredentialStamp != stamp || entry.DefinitionStamp() != stamp {
				t.Fatal("group binding was changed on upgrade", err, lookupErr)
			}
		})
	}
}
