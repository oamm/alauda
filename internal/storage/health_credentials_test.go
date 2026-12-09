package storage

import (
	"testing"
)

func TestHealthCredentialUpgrade(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, ":memory:")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "045_health_credentials.sql"); err != nil {
				t.Fatal(err)
			}
			legacy := seedLegacyHealthCheck(t, ctx, db)
			if _, err := db.Exec(ctx, `UPDATE health_checks SET enabled=TRUE,metadata=? WHERE id=?`,
				`{"authenticationMode":"ExternalSecretProvider","verificationObjective":"ProtocolAvailability","impact":"warning"}`, legacy.Id); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := RunMigrations(ctx, db); err != nil {
					t.Fatal(err)
				}
				check, err := NewHealthRepository(db).GetHealthCheck(ctx, legacy.Id)
				if err != nil || check.Enabled || check.Metadata["reconfigurationRequired"] == "" ||
					check.Metadata["authenticationMode"] != "ExternalSecretProvider" || check.Metadata["impact"] != "warning" {
					t.Fatalf("unexpected migrated check: %v %v", check, err)
				}
				envelope, err := db.DirectHealthEnvelope(ctx, legacy.Id)
				if err != nil || envelope != "" {
					t.Fatal("migration generated unrelated credential material")
				}
			}
		})
	}
}
