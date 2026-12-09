package storage

import (
	"context"
	"testing"
	"time"
)

func TestPostgresScopedDependencyEvidence(t *testing.T) {
	ctx := context.Background()
	db := postgresContractDB(t, ctx)
	check := createTestHealthCheck(t, ctx, db)
	var service, environment, serviceID string
	if err := db.QueryRow(ctx, `SELECT s.name,e.key,s.id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id
 JOIN services s ON s.id=d.service_id JOIN environments e ON e.id=d.environment_id WHERE i.id=?`, check.InstanceId).Scan(&service, &environment, &serviceID); err != nil {
		t.Fatal(err)
	}
	observed := time.Now().UTC()
	if _, err := db.Exec(ctx, `INSERT INTO application_keys(id,name,secret_hash,scopes,created_at,created_by)
 VALUES('evidence-key','reporter','fixture-only','["health.report"]',?,'test')`, observed.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	health := NewHealthRepository(db)
	if err := health.BindReporter(ctx, "evidence-key", check.InstanceId, []string{serviceID}, 60); err != nil {
		t.Fatal(err)
	}
	var reporter string
	if err := db.QueryRow(ctx, "SELECT name FROM service_instances WHERE id=?", check.InstanceId).Scan(&reporter); err != nil {
		t.Fatal(err)
	}
	report := []Observation{{Name: "fixture", TargetService: service, Status: "Healthy", ReasonCode: "Success", DurationMS: 5, EvidenceLevel: "Operational", TargetInstanceID: check.InstanceId}}
	for _, want := range []int{1, 0} {
		count, err := health.RecordObservations(ctx, "evidence-key", service, reporter, environment, observed, observed, report)
		if err != nil || count != want {
			t.Fatalf("accepted=%d err=%v", count, err)
		}
	}
	fresh, err := health.ReportedObservations(ctx, serviceID, "", observed)
	if err != nil || len(fresh) != 1 || fresh[0].OperationalHealth != "Healthy" || fresh[0].EvidenceLevel != "Operational" {
		t.Fatalf("fresh=%+v err=%v", fresh, err)
	}
	stale, err := health.ReportedObservations(ctx, serviceID, "", observed.Add(time.Minute+time.Second))
	if err != nil || len(stale) != 1 || stale[0].OperationalHealth != "Unknown" || stale[0].Freshness != "Stale" {
		t.Fatalf("stale=%+v err=%v", stale, err)
	}
	def, err := retentionDataset("application-observations")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if count, err := cleanupBatch(ctx, tx, def, observed.Add(time.Minute+time.Second), 10); err != nil || count != 1 {
		t.Fatalf("deleted=%d err=%v", count, err)
	}
}

func TestDependencyEvidenceMigrationKeepsLegacyReports(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = runMigrationsBefore(ctx, db, "033_dependency_evidence.sql"); err != nil {
		t.Fatal(err)
	}
	check := seedLegacyHealthCheck(t, ctx, db)
	observed := time.Now().UTC()
	if _, err = db.Exec(ctx, `INSERT INTO application_keys(id,name,secret_hash,scopes,created_at,created_by)
 VALUES('legacy-reporter','reporter','fixture-secret-hash','["health.report"]',?,'test')`, observed.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "INSERT INTO health_reporter_bindings(application_key_id,instance_id) VALUES('legacy-reporter',?)", check.InstanceId); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO reported_health(application_key_id,reporter_instance_id,target_service_id,environment_id,
 check_name,status,reason_code,duration_ms,observed_at_us,received_at_us,expires_at_us)
 SELECT 'legacy-reporter',i.id,d.service_id,d.environment_id,'legacy','Healthy','Success',5,?,?,?
 FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=?`,
		observed.UnixMicro(), observed.UnixMicro(), observed.Add(5*time.Minute).UnixMicro(), check.InstanceId); err != nil {
		t.Fatal(err)
	}
	if err = db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	var scopeAbsent bool
	var level, status string
	var expires int64
	if err = db.QueryRow(ctx, `SELECT b.target_service_ids IS NULL,h.evidence_level,h.status,h.expires_at_us
 FROM health_reporter_bindings b JOIN reported_health h ON h.application_key_id=b.application_key_id WHERE b.application_key_id='legacy-reporter'`).Scan(&scopeAbsent, &level, &status, &expires); err != nil {
		t.Fatal(err)
	}
	if !scopeAbsent || level != "" || status != "Healthy" || expires != observed.Add(5*time.Minute).UnixMicro() {
		t.Fatalf("legacy report changed: scopeAbsent=%v level=%q status=%q expiry=%d", scopeAbsent, level, status, expires)
	}
}
