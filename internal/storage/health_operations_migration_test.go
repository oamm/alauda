package storage

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

func TestHealthOperationUpgrade(t *testing.T) {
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
			if err := runMigrationsBefore(ctx, db, "046_health_operations.sql"); err != nil {
				t.Fatal(err)
			}
			repo := NewHealthRepository(db)
			check := seedLegacyHealthCheck(t, ctx, db)
			legacyMetadata := `{"scheme":"https","authenticationMode":"ExternalSecretProvider","verificationObjective":"OperationalHealth","credentialOperation":"HttpsBearer","policyVersion":"1"}`
			mustWrite := func(sql string, args ...any) {
				t.Helper()
				if _, err := db.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			mustWrite("UPDATE health_checks SET metadata=? WHERE id=?", legacyMetadata, check.Id)
			target := legacyHealthTarget(t, ctx, db, check.Id)
			destination := secrets.Destination{Protocol: "https", Operation: "HttpsBearer", Source: "Core",
				Environment: target.EnvironmentID, Service: target.ServiceID, Host: target.Address, Port: int(target.Port), Path: "/"}
			mustWrite("INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES('provider',1,'{}','provider',?,1)", target.EnvironmentID)
			mustWrite("INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled) VALUES('reference','provider',1,'{}','reference',?,?,1)", target.ServiceID, target.EnvironmentID)
			bind := func(target HealthCheckTarget, stale bool) secrets.Binding {
				b := secrets.Binding{CheckID: target.Check.Id, CredentialID: "reference", CredentialStamp: "approved",
					Revision: "original-approval", Updated: target.Check.Metadata["_registryRevision"], Destination: destination,
					Configuration: migrationFixtureFingerprint(target)}
				if stale {
					b.Configuration = "stale"
				}
				raw, _ := json.Marshal(b)
				mustWrite("INSERT INTO health_secret_bindings(check_id,credential_id,document) VALUES(?,'reference',?)", b.CheckID, string(raw))
				return b
			}
			approved := bind(target, false)
			create := func(name, typ, raw string) string {
				t.Helper()
				item := &v1.HealthCheck{Id: uuid.NewString(), InstanceId: check.InstanceId,
					Name: name, Type: parseHealthCheckType(typ), Enabled: true, TimeoutSeconds: 3, IntervalSeconds: 10}
				writeLegacyHealthCheck(t, ctx, db, item)
				mustWrite("UPDATE health_checks SET metadata=? WHERE id=?", raw, item.Id)
				return item.Id
			}
			oldBindingID := create("stale", "HEALTH_CHECK_TYPE_HTTP", legacyMetadata)
			staleTarget := legacyHealthTarget(t, ctx, db, oldBindingID)
			stale := bind(staleTarget, true)
			grpcID := create("transport", "HEALTH_CHECK_TYPE_GRPC", `{"verificationObjective":"NetworkReachability"}`)
			postgresID := create("negotiation", "HEALTH_CHECK_TYPE_POSTGRES", `{"verificationObjective":"ProtocolAvailability"}`)
			redisID := create("plaintext", "HEALTH_CHECK_TYPE_REDIS", `{"tls":"false","verificationObjective":"ProtocolAvailability"}`)
			directID := create("direct", "HEALTH_CHECK_TYPE_HTTP", `{"authenticationMode":"Direct","scheme":"https","verificationObjective":"OperationalHealth"}`)
			direct := legacyHealthTarget(t, ctx, db, directID)
			custody := secrets.NewCustody(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{31}, 32)))
			priorContext := secrets.Digest([]any{"alauda:health:direct:v1", directID, direct.Check.InstanceId, direct.Check.EndpointId,
				direct.Check.Type.String(), destination, secrets.Digest([]string{"Direct", "", "https", "", "", "", "", "", "", "OperationalHealth"})})
			material := health.DirectCredentials{Secret: []byte("synthetic-credential")}
			payload, _ := json.Marshal([2][]byte{material.Username, material.Secret})
			oldEnvelope, err := custody.SealBound(priorContext, payload)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite("UPDATE health_checks SET direct_credential_envelope=? WHERE id=?", oldEnvelope, directID)
			past := `{"verificationObjective":"OperationalHealth","checkOutcome":"Passed"}`
			result := resultAt(true, time.Now().UTC())
			result.Id = uuid.NewString()
			result.Metadata = map[string]string{"diagnostics": `{"executionId":"old","evidence":` + past + `}`}
			rawResult, err := json.Marshal(result.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			mustWrite(`INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
				VALUES(?,?,?,?,?,?)`, result.Id, check.Id, check.InstanceId, time.Now().UTC().Format(time.RFC3339Nano), result.Success, string(rawResult))
			mustWrite("UPDATE service_instances SET enabled=FALSE WHERE id=?", check.InstanceId)
			upgrades := make(chan error, 2)
			for range 2 {
				go func() { upgrades <- RunMigrations(ctx, db) }()
			}
			for range 2 {
				if err := <-upgrades; err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				if err := RunMigrations(ctx, db); err != nil {
					t.Fatal(err)
				}
				mustWrite("UPDATE service_instances SET enabled=TRUE WHERE id=?", check.InstanceId)
				got, err := db.SecretBinding(ctx, check.Id)
				current, targetErr := repo.CredentialConfigurationTarget(ctx, check.Id)
				if err != nil || targetErr != nil || got.Configuration == approved.Configuration ||
					got.Configuration != migrationFixtureFingerprint(current) || got.Revision != approved.Revision ||
					got.CredentialStamp != approved.CredentialStamp || got.Destination != approved.Destination {
					t.Fatalf("approved binding changed scope or lost authority: %v %v", err, targetErr)
				}
				if b, err := db.SecretBinding(ctx, oldBindingID); b != stale || !errors.Is(err, secrets.Code("SecretBindingRevisionMismatch")) {
					t.Fatal("stale binding was refreshed")
				}
				for _, tc := range []struct {
					id, typ, op, tls string
					enabled          bool
				}{
					{grpcID, "HEALTH_CHECK_TYPE_TCP", health.OperationConnect, "", true},
					{postgresID, "HEALTH_CHECK_TYPE_POSTGRES", health.OperationPostgres, health.TLSVerifyFull, false},
					{redisID, "HEALTH_CHECK_TYPE_REDIS", health.OperationRedis, health.TLSDisabled, true},
				} {
					migrated, err := repo.GetHealthCheck(ctx, tc.id)
					if err != nil || migrated.Type.String() != tc.typ || migrated.Enabled != tc.enabled ||
						migrated.Metadata[health.OperationKey] != tc.op || migrated.Metadata[health.TLSModeKey] != tc.tls ||
						migrated.Metadata["verificationObjective"] != "" || migrated.Metadata["tls"] != "" {
						t.Fatalf("unexpected converted definition: %v %v", migrated, err)
					}
				}
				if raw, err := db.DirectHealthEnvelope(ctx, directID); err != nil || raw != oldEnvelope {
					t.Fatal("direct envelope changed")
				}
				migratedDirect, err := repo.CredentialConfigurationTarget(ctx, directID)
				if err != nil {
					t.Fatal(err)
				}
				to := health.Target{Check: migratedDirect.Check, Address: migratedDirect.Address, Port: migratedDirect.Port,
					Path: migratedDirect.Path, EnvironmentID: migratedDirect.EnvironmentID, ServiceID: migratedDirect.ServiceID}
				replacement, err := (&health.CredentialRuntime{DirectCustody: custody}).SealDirect(to, material)
				if err != nil {
					t.Fatal(err)
				}
				opened, err := custody.OpenBound(priorContext, replacement)
				if err != nil || !bytes.Equal(opened, payload) {
					t.Fatal("converted definition changed the direct credential binding context")
				}
				results, _, err := repo.ListHealthResults(ctx, check.Id, check.InstanceId, 10, "")
				if err != nil || len(results) != 1 || results[0].Metadata["diagnostics"] != result.Metadata["diagnostics"] {
					t.Fatal("recorded observation changed")
				}
			}
		})
	}
}

func migrationFixtureFingerprint(t HealthCheckTarget) string {
	return health.CredentialFingerprint(health.Target{
		Check: t.Check, Address: t.Address, Port: t.Port, Path: t.Path, ServiceID: t.ServiceID, EnvironmentID: t.EnvironmentID,
	})
}
