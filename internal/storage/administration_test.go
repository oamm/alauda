package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/testutil"
	"github.com/google/uuid"
)

func TestPolicyVersionAndAuditAtomic(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()
	actor := AdminActor{Name: "admin", CorrelationID: "network-test"}
	executor := health.NewPolicyExecutor(health.TargetPolicy{Networks: []string{"10.1.0.1/16", "10.1.0.0/16"}, Provider: db})
	if len(executor.BuiltinNetworkRules()) != 1 {
		t.Fatal("deployment grants are still presented as rules")
	}
	for i := 0; i < 2; i++ {
		if err := db.RecordNetworkDeployment(ctx, executor.DeploymentFingerprint(), executor.BuiltinNetworkRules()); err != nil {
			t.Fatal(err)
		}
	}
	rule, err := db.SaveNetworkRule(ctx, actor, "", health.NetworkRule{Name: "Test", Justification: "Limit database checks", Action: "Allow", Destination: "192.168.4.1", DestinationType: "IP", Ports: "5432", Protocol: "postgres", EnvironmentID: "*", ServiceID: "*", Source: "Core", Enabled: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	old := rule
	rule.Enabled = false
	if _, err = db.SaveNetworkRule(ctx, actor, rule.ID, rule, false); err != nil {
		t.Fatal(err)
	}
	if _, err = db.SaveNetworkRule(ctx, actor, old.ID, old, false); !errors.Is(err, ErrAdminConflict) {
		t.Fatalf("stale rule err=%v", err)
	}
	if _, err = db.SaveNetworkRule(ctx, actor, "system:protected", old, true); !errors.Is(err, ErrAdminProtected) {
		t.Fatalf("protected rule err=%v", err)
	}
	snapshot, err := db.NetworkPolicy(ctx)
	if err != nil || len(snapshot.Rules) != 1 || snapshot.Rules[0].Enabled || snapshot.Version != "4" {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	item, err := db.NetworkRule(ctx, rule.ID)
	if err != nil || item.Name != "Test" || item.Version != 2 {
		t.Fatalf("rule=%+v err=%v", item, err)
	}
	logs, _, err := NewAuditRepository(db).List(ctx, AuditFilters{ResourceType: "network_policy"}, 25, "")
	if err != nil || len(logs) != 3 {
		t.Fatalf("logs=%v err=%v", logs, err)
	}
	seen := map[string]int{}
	for _, entry := range logs {
		seen[entry.Action]++
		if (entry.Action == "create" || entry.Action == "disable") && entry.Metadata["correlationId"] != "network-test" {
			t.Fatalf("incorrect audit correlation for %s", entry.Action)
		}
	}
	if seen["create"] != 1 || seen["disable"] != 1 || seen["deployment.sync"] != 1 {
		t.Fatalf("unexpected audit actions: %v", seen)
	}
}

func TestNetworkPolicyUpgradeAndBlockedHistory(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			path := filepath.Join(t.TempDir(), "network.db")
			if driver == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "039_network_policy_default.sql"); err != nil {
				t.Fatal(err)
			}
			rule := health.NetworkRule{ID: uuid.NewString(), Version: 1, Name: "Existing rule", Justification: "Existing network grant", Action: "Allow", Destination: "192.0.2.8", DestinationType: "IP", Ports: "5432", Protocol: "postgres", EnvironmentID: "*", ServiceID: "*", Source: "Core", Enabled: true}
			raw, err := json.Marshal(rule)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "INSERT INTO network_policy_rules(id,version,document) VALUES(?,?,?)", rule.ID, rule.Version, string(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "UPDATE network_policy_revision SET version=2 WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			if err := db.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			snapshot, err := db.NetworkPolicy(ctx)
			if err != nil || snapshot.DefaultAction != "Deny" || snapshot.Version != "2" || len(snapshot.Rules) != 1 ||
				snapshot.Rules[0].ID != rule.ID || snapshot.Rules[0].Destination != rule.Destination ||
				snapshot.Rules[0].Source != rule.Source || len(snapshot.Rules[0].Destinations) != 0 {
				t.Fatalf("upgrade changed policy: %+v %v", snapshot, err)
			}
			if driver == "sqlite" {
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				db, err = NewDatabase(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
			}
			if snapshot, err = db.NetworkPolicy(ctx); err != nil || snapshot.DefaultAction != "Deny" || snapshot.Version != "2" {
				t.Fatalf("persisted default missing: %+v %v", snapshot, err)
			}
			check := createTestHealthCheck(t, ctx, db)
			now := time.Now().UTC()
			for i, host := range []string{"DB.EXAMPLE.", "db.example", "other.example"} {
				raw, err := json.Marshal(health.Diagnostic{
					Target: health.DiagnosticTarget{Host: host, Port: 5432, Protocol: "postgres"},
					Policy: &health.DiagnosticPolicy{ReasonCode: "ExplicitDenyRule", Version: fmt.Sprint(i + 1), MatchedRuleID: fmt.Sprintf("rule-%d", i)},
				})
				if err != nil {
					t.Fatal(err)
				}
				result := resultAt(false, now.Add(time.Duration(i)*time.Second))
				result.ErrorType = "policy_denied"
				result.Metadata = map[string]string{"diagnostics": string(raw)}
				if _, err := NewHealthRepository(db).RecordHealthResult(ctx, check, result); err != nil {
					t.Fatal(err)
				}
			}
			since := now.Add(-time.Hour)
			groups, err := db.BlockedDestinations(ctx, BlockedFilters{Since: since, Search: "db.example"}, 25, 0)
			if err != nil || len(groups) != 1 || groups[0].Attempts != 2 || groups[0].PolicyVersion != "2" {
				t.Fatalf("grouped results=%+v err=%v", groups, err)
			}
			history, err := db.BlockedAttempts(ctx, groups[0], since, 25, 0)
			if err != nil || len(history) != 2 || history[0].PolicyVersion != "2" || history[1].PolicyVersion != "1" {
				t.Fatalf("historic evidence=%+v err=%v", history, err)
			}
			if count, err := db.BlockedAttemptCount(ctx, since); err != nil || count != 3 {
				t.Fatalf("aggregation changed evidence: %d %v", count, err)
			}
		})
	}
}

func TestRetentionPreviewCleanupAggregationAndProtection(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runRetentionContract(t, db)
}

func TestPostgresRetentionAdministration(t *testing.T) {
	db := postgresContractDB(t, context.Background())
	runRetentionContract(t, db)
}

func runRetentionContract(t *testing.T, db *Database) {
	ctx := context.Background()
	if err := db.InitializeRetention(ctx, 720); err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "admin", CorrelationID: "cleanup-test"}
	check := createTestHealthCheck(t, ctx, db)
	repo := NewHealthRepository(db)
	old := time.Now().UTC().AddDate(0, 0, -20)
	for i := 0; i < 5; i++ {
		result := resultAt(true, old.Add(time.Duration(i)*time.Second))
		if i == 1 {
			result.Success = false
			result.Metadata = map[string]string{"status": "Unknown", "reasonCode": "PolicyDenied"}
		}
		if _, err := repo.RecordHealthResult(ctx, check, result); err != nil {
			t.Fatal(err)
		}
	}
	impact, err := db.PreviewRetention(ctx, "health-executions", RetentionChange{Hours: 360})
	if err != nil || impact.Eligible != 4 || impact.Protected != 1 || impact.PendingAggregation != 4 {
		t.Fatalf("impact=%+v err=%v", impact, err)
	}
	p, err := db.SaveRetention(ctx, actor, "health-executions", RetentionChange{Hours: 360, Version: 1, Reason: "Preserve capacity", Confirmed: true}, true)
	if err != nil || p.Enabled {
		t.Fatalf("policy=%+v err=%v", p, err)
	}
	var raw int
	if err = db.QueryRow(ctx, "SELECT COUNT(*) FROM health_results").Scan(&raw); err != nil || raw != 5 {
		t.Fatalf("save or preview deleted records: %d %v", raw, err)
	}
	if _, err = db.SaveRetention(ctx, actor, "security-audit", RetentionChange{Hours: 1, Version: 1, Reason: "test"}, true); !errors.Is(err, ErrAdminProtected) {
		t.Fatalf("security audit: %v", err)
	}
	if _, err = db.SaveRetention(ctx, actor, "health-hourly", RetentionChange{Hours: 24, Version: 1, Reason: "test", Confirmed: true}, true); !errors.Is(err, ErrAdminInvalid) {
		t.Fatalf("incompatible retention: %v", err)
	}
	p, err = db.SaveRetention(ctx, actor, p.Key, RetentionChange{Hours: p.Hours, Enabled: true, Version: p.Version, Reason: "Activate after review", Confirmed: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := db.SaveCleanupSchedule(ctx, actor, ScheduleChange{CleanupSchedule: CleanupSchedule{Version: 1, Enabled: true, Hour: 2, IntervalDays: 1, BatchSize: 2, MaxSeconds: 120}, Reason: "Daily maintenance", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	req := CleanupRequest{Datasets: []CleanupSelection{{Dataset: p.Key, Version: p.Version, Receipt: testPreviewReceipt(t, db, actor, p)}}, ScheduleVersion: schedule.Version, Confirmed: true, Reason: "Check a bounded run"}
	jobs, err := db.QueueCleanup(ctx, actor, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.QueueCleanup(ctx, actor, req); !errors.Is(err, ErrAdminConflict) {
		t.Fatalf("duplicate queued job: %v", err)
	}
	runTestCleanup(t, db, 8)
	job, err := db.CleanupExecution(ctx, jobs[0].ID)
	if err != nil || job.Status != "Completed" || job.Deleted != 4 || job.Protected == nil || *job.Protected != 1 || job.Batches != 2 {
		t.Fatalf("history=%+v err=%v", job, err)
	}
	for _, table := range []string{"health_aggregate_hourly", "health_aggregate_daily"} {
		var passed, blocked int
		if err = db.QueryRow(ctx, "SELECT SUM(passed),SUM(blocked) FROM "+table).Scan(&passed, &blocked); err != nil || passed != 3 || blocked != 1 {
			t.Fatalf("%s passed=%d blocked=%d err=%v", table, passed, blocked, err)
		}
	}
	snapshot := db.StorageSnapshot(ctx)
	if snapshot.DatabaseBytes == nil || *snapshot.DatabaseBytes <= 0 {
		t.Fatalf("missing physical database size: %+v", snapshot)
	}
	found := false
	for _, m := range snapshot.Datasets {
		if m.Dataset == "health-executions" {
			found = true
			if m.Oldest == nil || m.Newest == nil || m.Oldest.After(*m.Newest) {
				t.Fatalf("missing retained execution dates: %+v", m)
			}
			if db.Provider() == "postgres" && (m.Bytes == nil || *m.Bytes <= 0) {
				t.Fatal("missing relation size")
			}
		}
	}
	if !found {
		t.Fatal("health metrics missing")
	}
	if err = db.QueryRow(ctx, "SELECT COUNT(*) FROM health_results").Scan(&raw); err != nil || raw != 1 {
		t.Fatalf("raw=%d err=%v", raw, err)
	}
}

func runTestCleanup(t *testing.T, db *Database, steps int) {
	t.Helper()
	for i := 0; i < steps; i++ {
		_, x, err := db.cleanupStep(context.Background())
		if err != nil {
			t.Fatalf("step %d: %+v %v", i, x, err)
		}
	}
}

func TestCleanupRollbackAndPolicyChange(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()
	if err := db.InitializeRetention(ctx, 0); err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "admin"}
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	check := createTestHealthCheck(t, ctx, db)
	repo := NewHealthRepository(db)
	for i := 0; i < 3; i++ {
		if _, err := repo.RecordHealthResult(ctx, check, resultAt(true, old.Add(time.Duration(i)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
	p, err := db.SaveRetention(ctx, actor, "health-executions", RetentionChange{Hours: 720, Version: 1, Enabled: true, Reason: "Enable", Confirmed: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.SaveCleanupSchedule(ctx, actor, ScheduleChange{CleanupSchedule: CleanupSchedule{Version: 1, Enabled: true, Hour: 2, IntervalDays: 1, BatchSize: 1, MaxSeconds: 60}, Reason: "Enable", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	request := CleanupRequest{Datasets: []CleanupSelection{{Dataset: p.Key, Version: p.Version, Receipt: testPreviewReceipt(t, db, actor, p)}}, ScheduleVersion: s.Version, Confirmed: true, Reason: "Test failure"}
	jobs, err := db.QueueCleanup(ctx, actor, request)
	if err != nil {
		t.Fatal(err)
	}
	runTestCleanup(t, db, 1)
	if _, err = db.Exec(ctx, `CREATE TRIGGER reject_rollup BEFORE INSERT ON health_aggregate_daily BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, x, err := db.cleanupStep(ctx)
	if err == nil {
		t.Fatal("expected aggregation failure")
	}
	if err = db.failCleanup(ctx, x); err != nil {
		t.Fatal(err)
	}
	job, err := db.CleanupExecution(ctx, jobs[0].ID)
	if err != nil || job.Status != "Failed" || job.Deleted != 0 {
		t.Fatalf("job=%+v err=%v", job, err)
	}
	var n int
	if err = db.QueryRow(ctx, "SELECT COUNT(*) FROM health_aggregate_hourly").Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial aggregation committed: %d %v", n, err)
	}
	if _, err = db.Exec(ctx, "DROP TRIGGER reject_rollup"); err != nil {
		t.Fatal(err)
	}
	jobs, err = db.QueueCleanup(ctx, actor, request)
	if err != nil {
		t.Fatal(err)
	}
	runTestCleanup(t, db, 2)
	if _, err = db.SaveRetention(ctx, actor, p.Key, RetentionChange{Hours: 720, Version: p.Version, Reason: "Pause"}, true); err != nil {
		t.Fatal(err)
	}
	runTestCleanup(t, db, 2)
	job, err = db.CleanupExecution(ctx, jobs[0].ID)
	if err != nil || job.Status != "Cancelled" || job.Deleted != 1 {
		t.Fatalf("job=%+v err=%v", job, err)
	}
}

func TestCleanupCoordinatesSQLiteInstances(t *testing.T) {
	ctx := context.Background()
	path := testutil.DatabasePath(t)
	first, err := NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err = first.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if err = first.InitializeRetention(ctx, 0); err != nil {
		t.Fatal(err)
	}
	second, err := NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	p, err := first.SaveRetention(ctx, AdminActor{Name: "admin"}, "operational-events", RetentionChange{Hours: 24, Version: 1, Enabled: true, Reason: "Enable", Confirmed: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := first.SaveCleanupSchedule(ctx, AdminActor{Name: "admin"}, ScheduleChange{CleanupSchedule: CleanupSchedule{Version: 1, Enabled: true, Hour: 2, IntervalDays: 1, BatchSize: 2, MaxSeconds: 60}, Reason: "Enable", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		_, err = first.Exec(ctx, "INSERT INTO events(id,type,timestamp,resource_type,resource_id,actor,message) VALUES(?,?,?,?,?,?,?)", uuid.NewString(), "test", time.Now().UTC().Add(-48*time.Hour).Format(time.RFC3339Nano), "service", "id", "test", "message")
		if err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := first.QueueCleanup(ctx, AdminActor{Name: "admin"}, CleanupRequest{Datasets: []CleanupSelection{{Dataset: p.Key, Version: p.Version, Receipt: testPreviewReceipt(t, first, AdminActor{Name: "admin"}, p)}}, ScheduleVersion: schedule.Version, Confirmed: true, Reason: "Check coordination"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, db := range []*Database{first, second} {
		wg.Go(func() {
			for i := 0; i < 7; i++ {
				if _, _, err := db.cleanupStep(ctx); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	job, err := second.CleanupExecution(ctx, jobs[0].ID)
	if err != nil || job.Status != "Completed" || job.Deleted != 7 || job.Batches != 4 {
		t.Fatalf("job=%+v err=%v", job, err)
	}
}

func BenchmarkRetentionHealthBatch(b *testing.B) {
	ctx := context.Background()
	db, err := NewDatabase(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err = db.RunMigrations(ctx); err != nil {
		b.Fatal(err)
	}
	check := createTestHealthCheck(b, ctx, db)
	oldest := time.Now().UTC().Add(-60 * 24 * time.Hour)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		tx, err := db.BeginTx(ctx)
		if err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 5001; j++ {
			if _, err = tx.ExecContext(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata) VALUES(?,?,?,?,?,?)`,
				fmt.Sprintf("%d-%d", i, j), check.Id, check.InstanceId, oldest.Add(time.Duration(j)*time.Second).Format(time.RFC3339Nano), true, "{}"); err != nil {
				b.Fatal(err)
			}
		}
		if err = tx.Commit(); err != nil {
			b.Fatal(err)
		}
		tx, err = db.BeginTx(ctx)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		n, err := cleanupBatch(ctx, tx, retentionDatasets[0], time.Now(), 5000)
		if err == nil {
			err = tx.Commit()
		}
		if errors.Is(err, sql.ErrTxDone) || err != nil || n != 5000 {
			b.Fatalf("deleted=%d err=%v", n, err)
		}
	}
}

func testPreviewReceipt(t *testing.T, db *Database, actor AdminActor, p RetentionPolicy) string {
	t.Helper()
	receipt, err := db.RetentionPreviewReceipt(context.Background(), actor, p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func BenchmarkRetentionPreview288000(b *testing.B) {
	ctx := context.Background()
	db, err := NewDatabase(ctx, ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if err = db.RunMigrations(ctx); err != nil {
		b.Fatal(err)
	}
	if err = db.InitializeRetention(ctx, 720); err != nil {
		b.Fatal(err)
	}
	first := createTestHealthCheck(b, ctx, db)
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("benchmark-%03d", i)
		_, err = db.Exec(ctx, `INSERT INTO health_checks(id,instance_id,name,type,enabled,interval_seconds,timeout_seconds,created_at,updated_at)
  SELECT ?,instance_id,?,type,TRUE,30,5,created_at,updated_at FROM health_checks WHERE id=?`, id, id, first.Id)
		if err != nil {
			b.Fatal(err)
		}
	}
	_, err = db.Exec(ctx, `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<2880)
 INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
 SELECT hc.id||'-'||seq.n,hc.id,hc.instance_id,strftime('%Y-%m-%dT%H:%M:%fZ','now','-20 days',(seq.n*30)||' seconds'),TRUE,'{}'
 FROM health_checks hc CROSS JOIN seq WHERE hc.id LIKE 'benchmark-%'`)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		impact, err := db.PreviewRetention(ctx, "health-executions", RetentionChange{Hours: 360})
		if err != nil || !impact.AtLeast || impact.Eligible < 10000 {
			b.Fatalf("impact=%+v err=%v", impact, err)
		}
	}
}

func TestCleanupKeepsOpenIncidentsAndReferencedEvidence(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()
	check := createTestHealthCheck(t, ctx, db)
	old := time.Now().UTC().Add(-400 * 24 * time.Hour)
	for i, id := range []string{"evidence", "eligible", "latest"} {
		_, err := db.Exec(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success) VALUES(?,?,?,?,TRUE)`,
			id, check.Id, check.InstanceId, old.Add(time.Duration(i)*time.Second).Format(time.RFC3339Nano))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, incident := range []struct {
		id, state string
		resolved  any
		evidence  string
	}{
		{"open", "INCIDENT_STATE_OPEN", nil, ""},
		{"resolved", "INCIDENT_STATE_RESOLVED", old.Format(time.RFC3339Nano), "evidence"},
	} {
		_, err := db.Exec(ctx, `INSERT INTO incidents(id,instance_id,deployment_id,environment_id,service_id,state,opened_at,resolved_at,reason,created_at,resolution_evidence_health_result_id)
 SELECT ?,i.id,d.id,d.environment_id,d.service_id,?,?,?,'test',?,? FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=?`,
			incident.id, incident.state, old.Format(time.RFC3339Nano), incident.resolved, old.Format(time.RFC3339Nano), incident.evidence, check.InstanceId)
		if err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if deleted, err := cleanupBatch(ctx, tx, retentionDatasets[0], time.Now().UTC(), 25); err != nil || deleted != 1 {
		t.Fatalf("execution cleanup deleted %d: %v", deleted, err)
	}
	def, err := retentionDataset("resolved-incidents")
	if err != nil {
		t.Fatal(err)
	}
	if deleted, err := cleanupBatch(ctx, tx, def, time.Now().UTC(), 25); err != nil || deleted != 1 {
		t.Fatalf("incident cleanup deleted %d: %v", deleted, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var remains bool
	if err = db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM incidents WHERE id='open')").Scan(&remains); err != nil || !remains {
		t.Fatalf("open incident missing: %v", err)
	}
	if err = db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM health_results WHERE id='evidence')").Scan(&remains); err != nil || !remains {
		t.Fatalf("incident evidence missing: %v", err)
	}
}
