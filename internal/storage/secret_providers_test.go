package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"os"
	"path/filepath"
	"testing"
)

func TestSecretMetadataSQLite(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	secretMetadataContract(t, db)
}
func TestSecretMetadataPostgres(t *testing.T) {
	db := postgresContractDB(t, context.Background())
	secretMetadataContract(t, db)
}

func TestProviderCredentialPolicyUpgrade(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "upgrade.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "038_provider_credential_policy.sql"); err != nil {
				t.Fatal(err)
			}
			check := seedLegacyHealthCheck(t, ctx, db)
			if _, err := db.Exec(ctx, "UPDATE service_instances SET address='redis.example',port=6379 WHERE id=?", check.InstanceId); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "UPDATE health_checks SET type=?,metadata=? WHERE id=?",
				"HEALTH_CHECK_TYPE_REDIS", `{"verificationObjective":"OperationalHealth","authenticationMode":"ExternalSecretProvider"}`, check.Id); err != nil {
				t.Fatal(err)
			}
			target := legacyHealthTarget(t, ctx, db, check.Id)
			legacy := providerDocument{Provider: secrets.Provider{ID: "legacy", Name: "Existing provider", CredentialSource: "Direct", Revision: 2,
				Type: "Infisical", Method: "TokenAuth", Profile: secrets.RuntimeProfileID, Endpoint: "https://example.test", Environment: target.EnvironmentID,
				Project: "project", ProviderEnvironment: "dev", Path: "/protected", Source: "Core", Enabled: true, Timeout: 2}}
			vault := secrets.NewCustody(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{12}, 32)))
			input := secrets.Credentials{AccessToken: "synthetic-upgrade-token"}
			ciphertext, err := vault.Seal(legacy.Provider, legacy.ApplicationProfile(), input)
			if err != nil {
				t.Fatal(err)
			}
			legacy.Ciphertext = ciphertext
			raw, err := json.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES(?,?,?,?,?,?)",
				legacy.ID, legacy.Revision, string(raw), legacy.Name, target.EnvironmentID, 1); err != nil {
				t.Fatal(err)
			}
			ref := secrets.Reference{ID: "legacy-ref", Name: "Probe", ProviderID: legacy.ID, Project: legacy.Project,
				ProviderEnvironment: legacy.ProviderEnvironment, Path: legacy.Path, Key: "MONITOR", Role: "credential", Revision: 1, Enabled: true,
				Destination: secrets.Destination{Environment: target.EnvironmentID, Service: target.ServiceID, Host: "redis.example", Protocol: "redis", Port: 6379, Source: "Core", Operation: "RedisPing"}}
			ref.Approval = (secrets.Entry{Provider: legacy.Provider, Reference: ref}).Stamp(legacy.ApplicationProfile())
			refJSON, _ := json.Marshal(ref)
			if _, err = db.Exec(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled) VALUES(?,?,?,?,?,?,?,?)", ref.ID, legacy.ID, ref.Revision, string(refJSON), ref.Name, target.ServiceID, target.EnvironmentID, 1); err != nil {
				t.Fatal(err)
			}
			var checkUpdated string
			if err := db.QueryRow(ctx, "SELECT updated_at FROM health_checks WHERE id=?", check.Id).Scan(&checkUpdated); err != nil {
				t.Fatal(err)
			}
			legacyBinding, _ := json.Marshal(secrets.Binding{CheckID: check.Id, CredentialID: ref.ID, CredentialStamp: ref.Approval,
				Configuration: migrationFixtureFingerprint(target), Updated: checkUpdated, Revision: "legacy-binding"})
			if _, err = db.Exec(ctx, "INSERT INTO health_secret_bindings(check_id,credential_id,document) VALUES(?,?,?)", check.Id, ref.ID, string(legacyBinding)); err != nil {
				t.Fatal(err)
			}
			// Older deployment credentials allowed each reference to name its upstream environment.
			delegated := legacy.Provider
			delegated.ID = "deployment"
			delegated.CredentialSource = "Deployment"
			delegated.Profile = "deployment"
			delegated.ProviderEnvironment = ""
			delegatedDoc, _ := json.Marshal(delegated)
			if _, err = db.Exec(ctx, "INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES(?,?,?,?,?,?)", delegated.ID, delegated.Revision, string(delegatedDoc), delegated.Name, target.EnvironmentID, 1); err != nil {
				t.Fatal(err)
			}
			oldRef := ref
			oldRef.ID = "deployed-ref"
			oldRef.ProviderID = delegated.ID
			oldRef.Approval = ""
			oldRefDoc, _ := json.Marshal(oldRef)
			if _, err = db.Exec(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled) VALUES(?,?,?,?,?,?,?,?)", oldRef.ID, delegated.ID, oldRef.Revision, string(oldRefDoc), oldRef.Name, target.ServiceID, target.EnvironmentID, 1); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(ctx, "UPDATE secret_providers SET verification=?,verified_at=? WHERE id=?", "Connected", "2026-01-02T03:04:05Z", legacy.ID); err != nil {
				t.Fatal(err)
			}
			// Conflicting historical remote environments require an explicit operator decision.
			conflict := ref
			conflict.ID = "conflict"
			conflict.ProviderEnvironment = "different"
			conflictingJSON, _ := json.Marshal(conflict)
			if _, err = db.Exec(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled) VALUES(?,?,?,?,?,?,?,?)", conflict.ID, legacy.ID, 1, string(conflictingJSON), ref.Name, target.ServiceID, target.EnvironmentID, 1); err != nil {
				t.Fatal(err)
			}
			if err = db.RunMigrations(ctx); err == nil {
				t.Fatal("ambiguous mapping migrated")
			}
			var unchanged string
			if err = db.QueryRow(ctx, "SELECT document FROM secret_providers WHERE id=?", legacy.ID).Scan(&unchanged); err != nil || unchanged != string(raw) {
				t.Fatal("failed backfill modified provider", err)
			}
			if _, err = db.Exec(ctx, "DELETE FROM secret_references WHERE id=?", conflict.ID); err != nil {
				t.Fatal(err)
			}
			if err := db.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			if got, err := db.SecretProvider(ctx, legacy.ID); err != nil || got.CredentialEnvelope != legacy.Ciphertext || got.Revision != legacy.Revision || got.Verification != "Connected" || got.VerifiedAt == nil {
				t.Fatal("migration changed the existing provider", err)
			}
			deployed, err := db.SecretEntry(ctx, oldRef.ID)
			if err != nil || deployed.Provider.ID != delegated.ID || len(deployed.Provider.Mappings) != 1 || deployed.Provider.Mappings[0].Remote != oldRef.ProviderEnvironment || !deployed.Reference.Valid(deployed.Provider) {
				t.Fatal("legacy reference environment was lost", err)
			}
			entry, err := db.SecretEntry(ctx, ref.ID)
			if err != nil || len(entry.Provider.Mappings) != 1 || entry.Authorize(entry.Provider.ApplicationProfile(), ref.Destination) != nil {
				t.Fatal("upgrade invalidated reference approval", err)
			}
			if stored, err := vault.Open(entry.Provider, entry.Provider.ApplicationProfile()); err != nil || stored != input {
				t.Fatal("upgrade invalidated credential", err)
			}
			if binding, err := db.SecretBinding(ctx, check.Id); err != nil || binding.CredentialStamp != ref.Approval || binding.CredentialID != ref.ID {
				t.Fatal("upgrade invalidated health binding", err)
			}
			keyFile := filepath.Join(t.TempDir(), "security", "custody.key")
			if _, err := db.OpenAutomaticProviderKey(ctx, keyFile, true); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("existing encrypted data was rekeyed without authorization", err)
			}
			if _, err := os.Stat(keyFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unexpected replacement key", err)
			}
			if policy, err := db.CredentialPolicy(ctx); err != nil || !policy.AllowRegistration || policy.Revision != 1 {
				t.Fatal("migration did not initialize registration policy", err)
			}
		})
	}
}

func secretMetadataContract(t *testing.T, d *Database) {
	ctx := context.Background()
	actor := AdminActor{Name: "fixture", CorrelationID: "fixture"}
	check := createTestHealthCheck(t, ctx, d)
	target, err := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	profile := secrets.Profile{ID: "core", Type: "Infisical", Method: "UniversalAuth", Endpoint: "https://example.test", ClientIDEnv: "ALAUDA_INFISICAL_FIXTURE_ID", ClientSecretEnv: "ALAUDA_INFISICAL_FIXTURE_SECRET"}
	provider, err := d.SaveSecretProvider(ctx, actor, secrets.Provider{Name: "Provider", Profile: profile.ID, Endpoint: profile.Endpoint, Environment: target.EnvironmentID, ProviderEnvironment: "production", Project: "project", Source: "Core", Path: "/monitor", Timeout: 2, Enabled: true}, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewEnvironmentRepository(d).Create(ctx, &v1.CreateEnvironmentRequest{Key: "second", Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	provider.Mappings = append(provider.Mappings, secrets.EnvironmentMapping{Environment: other.Id, Remote: "dev"})
	provider, err = d.SaveSecretProvider(ctx, actor, provider, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, environment := range []string{other.Id, target.EnvironmentID} {
		ids, err := d.SecretIDs(ctx, false, 0, 10, "", environment, "", "")
		if err != nil || len(ids) != 1 || ids[0] != provider.ID {
			t.Fatal("mapping filter", err)
		}
	}
	ref, err := d.SaveSecretReference(ctx, actor, secrets.Reference{Name: "Reference", ProviderID: provider.ID, Project: "project", ProviderEnvironment: "production", Path: "/monitor", Key: "MONITOR", Role: "credential", Enabled: true, Destination: secrets.Destination{Host: "redis.example.com", Port: 6379, Source: "Core", Protocol: "redis", Operation: "RedisPing", Environment: target.EnvironmentID, Service: target.ServiceID}, Approval: "forged"}, profile, "update")
	if err != nil || ref.Approval != "" {
		t.Fatalf("create %v", err)
	}
	for _, mappings := range [][]secrets.EnvironmentMapping{
		{{Environment: other.Id, Remote: "dev"}},
		{{Environment: target.EnvironmentID, Remote: "dev"}, {Environment: other.Id, Remote: "dev"}},
	} {
		changed := provider
		changed.Mappings = mappings
		if _, err = d.SaveSecretProvider(ctx, actor, changed, profile, false); !errors.Is(err, ErrAdminConflict) {
			t.Fatal("permitted retargeting", err)
		}
	}
	forged := ref
	forged.Project = ""
	forged.Destination.Environment = other.Id
	if _, err = d.SaveSecretReference(ctx, actor, forged, profile, "update"); !errors.Is(err, ErrAdminInvalid) {
		t.Fatal("accepted mismatched remote environment", err)
	}
	derived := ref
	derived.ID = ""
	derived.Revision = 0
	derived.Destination.Environment = other.Id
	derived.Project = ""
	derived.ProviderEnvironment = ""
	derived, err = d.SaveSecretReference(ctx, actor, derived, profile, "update")
	if err != nil || derived.Project != provider.Project || derived.ProviderEnvironment != "dev" {
		t.Fatal("failed to resolve second mapping", err)
	}
	ref, err = d.SaveSecretReference(ctx, actor, ref, profile, "approve")
	if err != nil || ref.Approval == "" {
		t.Fatal("approval failed", err)
	}
	b := secrets.Binding{CheckID: check.Id, CredentialID: ref.ID, CredentialStamp: ref.Approval, Configuration: "snapshot"}
	if err = d.SaveSecretBinding(ctx, actor, b, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SaveSecretReference(ctx, actor, ref, profile, "delete"); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("deleted used reference", err)
	}
	if _, err = d.SaveSecretProvider(ctx, actor, provider, profile, true); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("deleted used provider", err)
	}
	got, err := d.SecretBinding(ctx, check.Id)
	if err != nil || got.Revision == "" {
		t.Fatal("unreadable grant", err)
	}
	if err = d.SaveSecretBinding(ctx, actor, b, "stale", false); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale write", err)
	}
	if _, err = d.Exec(ctx, "UPDATE health_checks SET updated_at=? WHERE id=?", "2030-01-01T00:00:00Z", check.Id); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SecretBinding(ctx, check.Id); !errors.Is(err, secrets.Code("SecretBindingRevisionMismatch")) {
		t.Fatal("edited check kept authorization")
	}
	provider.Enabled = false
	if _, err = d.SaveSecretProvider(ctx, actor, provider, profile, false); err != nil {
		t.Fatal(err)
	}
	entry, err := d.SecretEntry(ctx, ref.ID)
	if err != nil || entry.Authorize(profile, ref.Destination) == nil {
		t.Fatal("disabled provider accepted")
	}
	ids, err := d.SecretUsages(ctx, ref.ID)
	if err != nil || len(ids) != 1 || ids[0] != check.Id {
		t.Fatal("missing usage")
	}
	logs, _, err := NewAuditRepository(d).List(ctx, AuditFilters{ResourceID: ref.ID}, 25, "")
	if err != nil || len(logs) != 2 {
		t.Fatal("missing reference audit", err)
	}
	if err = d.SaveSecretBinding(ctx, actor, b, got.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SaveSecretReference(ctx, actor, ref, profile, "delete"); err != nil {
		t.Fatal(err)
	}
	directCustodyContract(t, d, target.EnvironmentID, target.ServiceID)
}

func directCustodyContract(t *testing.T, db *Database, environment, service string) {
	t.Helper()
	ctx := t.Context()
	actor := AdminActor{Name: "custody-fixture", CorrelationID: "custody"}
	profile := secrets.Profile{Direct: true, ID: "custody", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://infisical.example",
		Environments: []string{environment}, Projects: []string{"p"}, ProviderEnvironments: []string{"dev"}, Paths: []string{"/monitoring"}}
	p := secrets.Provider{Name: "Encrypted", Method: profile.Method, Profile: profile.ID, Endpoint: profile.Endpoint,
		Environment: environment, Project: "p", ProviderEnvironment: "dev", Path: "/monitoring", Source: "Core",
		CredentialSource: "Direct", Enabled: true, Timeout: 2}
	input := secrets.Credentials{AccessToken: "synthetic-storage-token"}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{35}, 32))
	store := secrets.NewCustody(key)
	rollback := errors.New("fixture sealing failure")
	if _, err := db.SaveSecretProviderWithCredentials(ctx, actor, p, profile, false, func(secrets.Provider) (string, error) {
		return "", rollback
	}); !errors.Is(err, rollback) {
		t.Fatal("failed seal did not abort", err)
	}
	path := filepath.Join(t.TempDir(), "security", "primary.key")
	automatic, err := db.OpenAutomaticProviderKey(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, restart := range []string{path, filepath.Join(t.TempDir(), "security", "other.key")} {
		restored, err := db.OpenAutomaticProviderKey(ctx, restart, true)
		if restart == path {
			if err != nil || restored.KeyVersion() != automatic.KeyVersion() {
				t.Fatal("automatic key changed on restart", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("separate Core instance silently created a new key", err)
		}
	}
	p, err = db.SaveSecretProviderWithCredentials(ctx, actor, p, profile, false, func(saved secrets.Provider) (string, error) {
		return store.Seal(saved, profile, input)
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.CredentialRevision != 1 || p.CredentialUpdatedAt == nil || p.CredentialUpdatedBy != actor.Name {
		t.Fatal("missing credential change metadata")
	}
	if _, err := db.RemoveProviderCredentials(ctx, actor, p.ID, p.Revision); !errors.Is(err, ErrAdminInvalid) {
		t.Fatal("enabled credentials were removable", err)
	}
	policy, err := db.CredentialPolicy(ctx)
	if err != nil || !policy.AllowRegistration {
		t.Fatal("missing default policy", err)
	}
	policy.AllowRegistration = false
	if _, err := db.SetCredentialPolicy(ctx, actor, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetCredentialPolicy(ctx, actor, policy); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale policy change accepted", err)
	}
	if _, err := db.SaveSecretProviderWithCredentials(ctx, actor, p, profile, false, func(saved secrets.Provider) (string, error) {
		return store.Seal(saved, profile, input)
	}); !errors.Is(err, ErrAdminPermission) {
		t.Fatal("registration policy was bypassed", err)
	}
	ref, err := db.SaveSecretReference(ctx, actor, secrets.Reference{Name: "Token reference", ProviderID: p.ID, Project: "p", ProviderEnvironment: "dev",
		Path: p.Path, Key: "VALUE", Role: "credential", Enabled: true,
		Destination: secrets.Destination{Service: service, Environment: environment, Source: "Core",
			Protocol: "redis", Port: 6379, Host: "redis.example", Operation: "RedisPing"}}, profile, "update")
	if err != nil {
		t.Fatal(err)
	}
	entry, err := db.SecretEntry(ctx, ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := secrets.NewCustody(key).Open(entry.Provider, profile); err != nil || stored != input {
		t.Fatal("reference lookup lost encrypted credentials")
	}
	if entries, err := db.CandidateSecretEntries(ctx, environment, service); err != nil || len(entries) != 1 || entries[0].Reference.ID != ref.ID {
		t.Fatal("application-managed reference is missing from eligible entries", err)
	}
	data, err := json.Marshal(entry.Provider)
	if err != nil || bytes.Contains(data, []byte(input.AccessToken)) || bytes.Contains(data, []byte(p.CredentialEnvelope)) {
		t.Fatal("provider response exposed custody material")
	}
	p.Enabled = false
	p, err = db.SaveSecretProvider(ctx, actor, p, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RemoveProviderCredentials(ctx, actor, p.ID, p.Revision-1); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale removal accepted", err)
	}
	if p, err = db.RemoveProviderCredentials(ctx, actor, p.ID, p.Revision); err != nil || p.CredentialEnvelope != "" || p.CredentialRevision != 2 {
		t.Fatal("removal did not update encrypted state", err)
	}
	if _, err := db.SecretEntry(ctx, ref.ID); err != nil {
		t.Fatal("removal deleted dependent references", err)
	}
	ref.ID = ""
	ref.Revision = 0
	if _, err := db.SaveSecretReference(ctx, actor, ref, profile, "update"); !errors.Is(err, ErrAdminInvalid) {
		t.Fatal("disabled provider accepted a new reference")
	}
}
