package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/company/service-registry/internal/secrets"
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
func secretMetadataContract(t *testing.T, d *Database) {
	ctx := context.Background()
	actor := AdminActor{Name: "fixture", CorrelationID: "fixture"}
	check := createTestHealthCheck(t, ctx, d)
	target, err := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	profile := secrets.Profile{ID: "core", Type: "Infisical", Method: "UniversalAuth", Endpoint: "https://example.test", ClientIDEnv: "ALAUDA_INFISICAL_FIXTURE_ID", ClientSecretEnv: "ALAUDA_INFISICAL_FIXTURE_SECRET"}
	provider, err := d.SaveSecretProvider(ctx, actor, secrets.Provider{Name: "Provider", Profile: profile.ID, Endpoint: profile.Endpoint, Environment: target.EnvironmentID, Project: "project", Source: "Core", Path: "/monitor", Timeout: 2, Enabled: true}, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := d.SaveSecretReference(ctx, actor, secrets.Reference{Name: "Reference", ProviderID: provider.ID, Project: "project", ProviderEnvironment: "production", Path: "/monitor", Key: "MONITOR", Role: "credential", Enabled: true, Destination: secrets.Destination{Host: "redis.example.com", Port: 6379, Source: "Core", Protocol: "redis", Operation: "RedisPing", Environment: target.EnvironmentID, Service: target.ServiceID}, Approval: "forged"}, profile, "update")
	if err != nil || ref.Approval != "" {
		t.Fatalf("create %v", err)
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
	p, err := db.SaveSecretProviderWithCredentials(ctx, actor, p, profile, false, func(saved secrets.Provider) (string, error) {
		return store.Seal(saved, profile, input)
	})
	if err != nil {
		t.Fatal(err)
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
	data, err := json.Marshal(entry.Provider)
	if err != nil || bytes.Contains(data, []byte(input.AccessToken)) || bytes.Contains(data, []byte(p.CredentialEnvelope)) {
		t.Fatal("provider response exposed custody material")
	}
	p.Enabled = false
	if _, err := db.SaveSecretProvider(ctx, actor, p, profile, false); err != nil {
		t.Fatal(err)
	}
	ref.ID = ""
	ref.Revision = 0
	if _, err := db.SaveSecretReference(ctx, actor, ref, profile, "update"); !errors.Is(err, ErrAdminInvalid) {
		t.Fatal("disabled provider accepted a new reference")
	}
}
