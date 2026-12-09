package storage

import (
	"context"
	"testing"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/testutil"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestBlockedExecutionDoesNotMeasureDowntime(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	alerts := &recordingAlertDispatcher{}
	repo := NewHealthRepositoryWithAlerts(db, alerts)
	check := createTestHealthCheck(t, ctx, db)
	target, err := repo.GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	e := health.NewPolicyExecutor(health.TargetPolicy{Provider: db, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly}})
	if err = db.RecordNetworkDeployment(ctx, e.DeploymentFingerprint(), e.BuiltinNetworkRules(), e.NetworkBootstrap()); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Minute)
	run := func(at time.Time) {
		result := e.Execute(ctx, health.Target{Check: check, Address: target.Address, Port: target.Port, EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID})
		result.Timestamp = timestamppb.New(at)
		if result.ErrorType != "policy_denied" || health.ResultEvidence(result).Outcome != "Blocked" {
			t.Fatal(result)
		}
		view, err := repo.RecordHealthResult(ctx, check, result)
		if err != nil || view.GetCurrentState() != registryv1.HealthState_HEALTH_STATE_UNKNOWN || view.GetConsecutiveFailures() != 0 {
			t.Fatal(view, err)
		}
	}
	run(start)
	day, err := NewAvailabilityRepository(db).GetAvailability(ctx, &registryv1.GetAvailabilityRequest{ServiceId: target.ServiceID})
	if err != nil || day.GetAvailability_24H().ObservedAvailabilityPercent != nil || day.GetAvailability_24H().GetIncidentCount() != 0 || len(alerts.calls) != 0 {
		t.Fatal(day, alerts.calls, err)
	}
	items, err := db.BlockedDestinations(ctx, BlockedFilters{Since: start.Add(-time.Second)}, 10, 0)
	if err != nil || len(items) != 1 || items[0].CheckID != check.Id || items[0].EnvironmentID != target.EnvironmentID {
		t.Fatal(items, err)
	}
	if _, err = repo.RecordHealthResult(ctx, check, resultAt(false, start.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	if len(alerts.calls) != 1 {
		t.Fatal("missing measured outage alert", alerts.calls)
	}
	run(start.Add(2 * time.Second))
	if len(alerts.calls) != 1 {
		t.Fatal("blocked attempt triggered an alert")
	}
	if _, err = repo.RecordHealthResult(ctx, check, resultAt(true, start.Add(3*time.Second))); err != nil {
		t.Fatal(err)
	}
	if len(alerts.calls) != 2 || alerts.calls[1].notificationType != "recovered" {
		t.Fatal("blocked interval prevented measured recovery", alerts.calls)
	}
}

func TestRecordHealthResultUsesLatestCompletedResult(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	repo := NewHealthRepository(db)
	check := createTestHealthCheck(t, ctx, db)

	firstFailure, err := repo.RecordHealthResult(ctx, check, resultAt(false, time.Now().UTC()))
	if err != nil {
		t.Fatalf("record first failure: %v", err)
	}
	if firstFailure.GetCurrentState() != registryv1.HealthState_HEALTH_STATE_UNHEALTHY {
		t.Fatalf("first failure state = %s, want UNHEALTHY", firstFailure.GetCurrentState())
	}
	if firstFailure.GetConsecutiveFailures() != 1 {
		t.Fatalf("failures = %d, want 1", firstFailure.GetConsecutiveFailures())
	}

	secondFailure, err := repo.RecordHealthResult(ctx, check, resultAt(false, time.Now().UTC().Add(time.Second)))
	if err != nil {
		t.Fatalf("record second failure: %v", err)
	}
	if secondFailure.GetCurrentState() != registryv1.HealthState_HEALTH_STATE_UNHEALTHY {
		t.Fatalf("second failure state = %s, want UNHEALTHY", secondFailure.GetCurrentState())
	}
	if secondFailure.GetConsecutiveFailures() != 2 {
		t.Fatalf("failures = %d, want 2", secondFailure.GetConsecutiveFailures())
	}

	firstSuccess, err := repo.RecordHealthResult(ctx, check, resultAt(true, time.Now().UTC().Add(2*time.Second)))
	if err != nil {
		t.Fatalf("record first success: %v", err)
	}
	if firstSuccess.GetCurrentState() != registryv1.HealthState_HEALTH_STATE_HEALTHY {
		t.Fatalf("first success state = %s, want HEALTHY", firstSuccess.GetCurrentState())
	}
	if firstSuccess.GetConsecutiveSuccesses() != 1 || firstSuccess.GetConsecutiveFailures() != 0 {
		t.Fatalf("unexpected counters: successes=%d failures=%d", firstSuccess.GetConsecutiveSuccesses(), firstSuccess.GetConsecutiveFailures())
	}

	secondSuccess, err := repo.RecordHealthResult(ctx, check, resultAt(true, time.Now().UTC().Add(3*time.Second)))
	if err != nil {
		t.Fatalf("record second success: %v", err)
	}
	if secondSuccess.GetCurrentState() != registryv1.HealthState_HEALTH_STATE_HEALTHY {
		t.Fatalf("second success state = %s, want HEALTHY", secondSuccess.GetCurrentState())
	}

	results, _, err := repo.ListHealthResults(ctx, check.GetId(), check.GetInstanceId(), 10, "")
	if err != nil {
		t.Fatalf("list results: %v", err)
	}
	if len(results) != 4 {
		t.Fatalf("results count = %d, want 4", len(results))
	}
}

func TestRecordHealthResultDispatchesAlertsAfterTransitions(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	dispatcher := &recordingAlertDispatcher{}
	healthRepo := NewHealthRepositoryWithAlerts(db, dispatcher)
	check := createTestHealthCheck(t, ctx, db)
	start := time.Now().UTC()

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start)); err != nil {
		t.Fatalf("record first failure: %v", err)
	}
	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start.Add(time.Second))); err != nil {
		t.Fatalf("record second failure: %v", err)
	}
	if len(dispatcher.calls) != 1 || dispatcher.calls[0].notificationType != "unhealthy" {
		t.Fatalf("dispatcher calls after unhealthy = %+v, want unhealthy", dispatcher.calls)
	}
	if dispatcher.calls[0].incident.GetId() == "" {
		t.Fatalf("dispatcher received incident without id")
	}

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(true, start.Add(2*time.Second))); err != nil {
		t.Fatalf("record first success: %v", err)
	}
	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(true, start.Add(3*time.Second))); err != nil {
		t.Fatalf("record second success: %v", err)
	}
	if len(dispatcher.calls) != 2 || dispatcher.calls[1].notificationType != "recovered" {
		t.Fatalf("dispatcher calls after recovery = %+v, want recovered", dispatcher.calls)
	}
}

func TestCreateHealthCheckRestoresSoftDeletedName(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	repo := NewHealthRepository(db)
	check := createTestHealthCheck(t, ctx, db)

	if err := repo.DeleteHealthCheck(ctx, check.GetId()); err != nil {
		t.Fatalf("delete health check: %v", err)
	}

	restored, err := repo.CreateHealthCheck(ctx, &registryv1.CreateHealthCheckRequest{
		InstanceId:              check.GetInstanceId(),
		EndpointId:              check.GetEndpointId(),
		Name:                    check.GetName(),
		Type:                    registryv1.HealthCheckType_HEALTH_CHECK_TYPE_TCP,
		Enabled:                 true,
		IntervalSeconds:         15,
		TimeoutSeconds:          4,
		FailuresBeforeUnhealthy: 3,
		SuccessesBeforeHealthy:  2,
		Description:             "restored",
		Metadata:                map[string]string{"path": "/healthz"},
	})
	if err != nil {
		t.Fatalf("restore health check: %v", err)
	}
	if restored.GetId() != check.GetId() {
		t.Fatalf("restored id = %q, want original %q", restored.GetId(), check.GetId())
	}
	if restored.GetType() != registryv1.HealthCheckType_HEALTH_CHECK_TYPE_TCP {
		t.Fatalf("restored type = %s, want TCP", restored.GetType())
	}
	if restored.GetIntervalSeconds() != 15 || restored.GetTimeoutSeconds() != 4 {
		t.Fatalf("restored timing = %ds/%ds, want 15s/4s", restored.GetIntervalSeconds(), restored.GetTimeoutSeconds())
	}
}

type recordingAlertDispatcher struct {
	calls []recordedAlertCall
}

type recordedAlertCall struct {
	incident         *registryv1.Incident
	notificationType string
	at               time.Time
}

func (d *recordingAlertDispatcher) ProcessIncident(_ context.Context, incident *registryv1.Incident, notificationType string, at time.Time) error {
	d.calls = append(d.calls, recordedAlertCall{
		incident:         incident,
		notificationType: notificationType,
		at:               at,
	})
	return nil
}

func TestListDueHealthCheckTargets(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	repo := NewHealthRepository(db)
	check := createTestHealthCheck(t, ctx, db)
	if _, err := db.Exec(ctx, "UPDATE service_deployments SET health_enabled=0"); err != nil {
		t.Fatal(err)
	}
	if targets, err := repo.ListDueHealthCheckTargets(ctx, 10); err != nil || len(targets) != 0 {
		t.Fatalf("monitoring disabled scheduled targets: %d %v", len(targets), err)
	}
	if _, err := db.Exec(ctx, "UPDATE service_deployments SET health_enabled=1"); err != nil {
		t.Fatal(err)
	}

	targets, err := repo.ListDueHealthCheckTargets(ctx, 10)
	if err != nil {
		t.Fatalf("list due targets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("due targets = %d, want 1", len(targets))
	}
	if targets[0].Check.GetId() != check.GetId() {
		t.Fatalf("due target check id = %q, want %q", targets[0].Check.GetId(), check.GetId())
	}
	if targets[0].Address != "127.0.0.1" || targets[0].Port != 8080 {
		t.Fatalf("unexpected target address: %s:%d", targets[0].Address, targets[0].Port)
	}

	if _, err := repo.RecordHealthResult(ctx, check, resultAt(true, time.Now().UTC())); err != nil {
		t.Fatalf("record result: %v", err)
	}

	targets, err = repo.ListDueHealthCheckTargets(ctx, 10)
	if err != nil {
		t.Fatalf("list due targets after result: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("due targets after fresh result = %d, want 0", len(targets))
	}
}

func TestRecordHealthResultOpensAndResolvesIncidentOnStateTransitions(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	healthRepo := NewHealthRepository(db)
	incidentRepo := NewIncidentRepository(db)
	check := createTestHealthCheck(t, ctx, db)
	start := time.Now().UTC()

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start)); err != nil {
		t.Fatalf("record first failure: %v", err)
	}
	openIncidents, _, err := incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil {
		t.Fatalf("list open incidents after first failure: %v", err)
	}
	if len(openIncidents) != 1 {
		t.Fatalf("open incidents after first failure = %d, want 1", len(openIncidents))
	}

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start.Add(time.Second))); err != nil {
		t.Fatalf("record second failure: %v", err)
	}
	openIncidents, _, err = incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil {
		t.Fatalf("list open incidents after unhealthy: %v", err)
	}
	if len(openIncidents) != 1 {
		t.Fatalf("open incidents after unhealthy = %d, want 1", len(openIncidents))
	}
	if openIncidents[0].GetReason() != "health check failed" {
		t.Fatalf("incident reason = %q, want default health failure reason", openIncidents[0].GetReason())
	}

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start.Add(2*time.Second))); err != nil {
		t.Fatalf("record additional failure: %v", err)
	}
	openIncidents, _, err = incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil {
		t.Fatalf("list open incidents after additional failure: %v", err)
	}
	if len(openIncidents) != 1 {
		t.Fatalf("open incidents after additional failure = %d, want 1", len(openIncidents))
	}

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(true, start.Add(3*time.Second))); err != nil {
		t.Fatalf("record first success: %v", err)
	}
	openIncidents, _, err = incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil {
		t.Fatalf("list open incidents before recovery threshold: %v", err)
	}
	if len(openIncidents) != 0 {
		t.Fatalf("open incidents after first recovery = %d, want 0", len(openIncidents))
	}

	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(true, start.Add(4*time.Second))); err != nil {
		t.Fatalf("record second success: %v", err)
	}
	resolvedIncidents, _, err := incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_RESOLVED, 10, "")
	if err != nil {
		t.Fatalf("list resolved incidents: %v", err)
	}
	if len(resolvedIncidents) != 1 {
		t.Fatalf("resolved incidents = %d, want 1", len(resolvedIncidents))
	}
	if resolvedIncidents[0].GetResolvedAt() == nil {
		t.Fatalf("resolved incident has nil resolved_at")
	}
	if resolvedIncidents[0].GetDurationSeconds() <= 0 {
		t.Fatalf("duration_seconds = %d, want positive", resolvedIncidents[0].GetDurationSeconds())
	}
	if resolvedIncidents[0].GetResolutionMethod() != "AutoRecovered" {
		t.Fatalf("resolution method = %q, want AutoRecovered", resolvedIncidents[0].GetResolutionMethod())
	}
	if resolvedIncidents[0].GetResolutionEvidenceHealthResultId() == "" {
		t.Fatal("automatic recovery has no health result evidence")
	}

	events, _, err := NewEventRepository(db).List(ctx, EventFilters{InstanceID: check.GetInstanceId()}, 10, "")
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("events = %d, want 4", len(events))
	}
	types := map[string]int{}
	for _, event := range events {
		types[event.GetType()]++
	}
	if types["incident.resolved"] != 1 || types["incident.opened"] != 1 || types["health.changed"] != 2 {
		t.Fatalf("unexpected event types: %+v", types)
	}

	availability, err := NewAvailabilityRepository(db).Calculate(ctx, &registryv1.GetAvailabilityRequest{
		InstanceId: check.GetInstanceId(),
	}, 1, start.Add(10*time.Second))
	if err != nil {
		t.Fatalf("calculate availability: %v", err)
	}
	if availability.GetIncidentCount() != 1 {
		t.Fatalf("incident count = %d, want 1", availability.GetIncidentCount())
	}
	if availability.GetDowntimeSeconds() != 3 {
		t.Fatalf("downtime seconds = %d, want 3", availability.GetDowntimeSeconds())
	}
	if availability.GetAvailabilityPercent() <= 99.9 || availability.GetAvailabilityPercent() >= 100 {
		t.Fatalf("availability percent = %f, want between 99.9 and 100", availability.GetAvailabilityPercent())
	}

	var historyCount int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM availability_history WHERE instance_id = ?`, check.GetInstanceId()).Scan(&historyCount); err != nil {
		t.Fatalf("count availability history: %v", err)
	}
	if historyCount != 1 {
		t.Fatalf("availability history rows = %d, want 1", historyCount)
	}
}

func TestRecordHealthResultForIncidentVerifiesOnlyTheRequestedIncident(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()

	healthRepo := NewHealthRepository(db)
	incidentRepo := NewIncidentRepository(db)
	check := createTestHealthCheck(t, ctx, db)
	start := time.Now().UTC()
	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start)); err != nil {
		t.Fatal(err)
	}
	if _, err := healthRepo.RecordHealthResult(ctx, check, resultAt(false, start.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	open, _, err := incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil || len(open) != 1 {
		t.Fatalf("open incidents = %d, err=%v", len(open), err)
	}

	failed := resultAt(false, start.Add(2*time.Second))
	if _, err := healthRepo.RecordHealthResultForIncident(ctx, check, failed, open[0].GetId()); err != nil {
		t.Fatal(err)
	}
	open, _, err = incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_OPEN, 10, "")
	if err != nil || len(open) != 1 {
		t.Fatalf("failed verification changed incident state: %d, err=%v", len(open), err)
	}

	success := resultAt(true, start.Add(3*time.Second))
	if _, err := healthRepo.RecordHealthResultForIncident(ctx, check, success, open[0].GetId()); err != nil {
		t.Fatal(err)
	}
	resolved, _, err := incidentRepo.List(ctx, "", "", "", check.GetInstanceId(), registryv1.IncidentState_INCIDENT_STATE_RESOLVED, 10, "")
	if err != nil || len(resolved) != 1 {
		t.Fatalf("successful verification did not resolve incident: %d, err=%v", len(resolved), err)
	}
	if resolved[0].GetResolutionMethod() != "VerifiedRecovery" || resolved[0].GetResolutionEvidenceHealthResultId() != success.GetId() {
		t.Fatalf("verification resolution = %q/%q", resolved[0].GetResolutionMethod(), resolved[0].GetResolutionEvidenceHealthResultId())
	}
}

func newTestDatabase(t *testing.T) *Database {
	t.Helper()

	db, err := NewDatabase(context.Background(), testutil.DatabasePath(t))
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	if err := RunMigrations(context.Background(), db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return db
}

func resultAt(success bool, at time.Time) *registryv1.HealthResult {
	return &registryv1.HealthResult{
		Timestamp: timestamppb.New(at),
		Success:   success,
		Metadata:  map[string]string{},
	}
}

func createTestHealthCheck(t testing.TB, ctx context.Context, db *Database) *registryv1.HealthCheck {
	t.Helper()
	instance := createTestHealthInstance(t, ctx, db)
	check, err := NewHealthRepository(db).CreateHealthCheck(ctx, &registryv1.CreateHealthCheckRequest{
		InstanceId: instance.Id, Name: "ready", Type: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP,
		Enabled: true, IntervalSeconds: 10, TimeoutSeconds: 3, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 2,
	})
	if err != nil {
		t.Fatalf("create health check: %v", err)
	}
	return check
}

func seedLegacyHealthCheck(t testing.TB, ctx context.Context, db *Database) *registryv1.HealthCheck {
	t.Helper()
	instance := createTestHealthInstance(t, ctx, db)
	check := &registryv1.HealthCheck{
		Id: uuid.NewString(), InstanceId: instance.Id, Name: "ready",
		Type: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP, Enabled: true,
		IntervalSeconds: 10, TimeoutSeconds: 3, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 2,
	}
	writeLegacyHealthCheck(t, ctx, db, check)
	return check
}

func writeLegacyHealthCheck(t testing.TB, ctx context.Context, db *Database, check *registryv1.HealthCheck) {
	t.Helper()
	now := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	if _, err := db.Exec(ctx, `INSERT INTO health_checks
		(id,instance_id,name,type,enabled,interval_seconds,timeout_seconds,failures_before_unhealthy,successes_before_healthy,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, check.Id, check.InstanceId, check.Name, check.Type.String(), check.Enabled,
		check.IntervalSeconds, check.TimeoutSeconds, check.FailuresBeforeUnhealthy, check.SuccessesBeforeHealthy, now, now); err != nil {
		t.Fatalf("seed pre-migration check: %v", err)
	}
}

func legacyHealthTarget(t testing.TB, ctx context.Context, db *Database, id string) HealthCheckTarget {
	t.Helper()
	tx, err := db.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	target, err := readHealthMigrationTarget(ctx, tx, id)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func createTestHealthInstance(t testing.TB, ctx context.Context, db *Database) *registryv1.ServiceInstance {
	t.Helper()

	env, err := NewEnvironmentRepository(db).Create(ctx, &registryv1.CreateEnvironmentRequest{
		Key:  "test",
		Name: "Test",
	})
	if err != nil {
		t.Fatalf("create environment: %v", err)
	}
	svc, err := NewServiceRepository(db).Create(ctx, &registryv1.CreateServiceRequest{
		Name:        "svc",
		DisplayName: "Service",
	})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	deployment, err := NewDeploymentRepository(db).Create(ctx, &registryv1.CreateDeploymentRequest{
		ServiceId:     svc.GetId(),
		EnvironmentId: env.GetId(),
		HealthEnabled: true,
	})
	if err != nil {
		t.Fatalf("create deployment: %v", err)
	}
	var currentSchema bool
	if err := db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM migrations WHERE name='051_instance_environments.sql')").Scan(&currentSchema); err != nil {
		t.Fatal(err)
	}
	if !currentSchema {
		id := uuid.NewString()
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := db.Exec(ctx, "INSERT INTO service_instances(id,deployment_id,name,address,port,enabled,created_at,updated_at) VALUES(?,?,?,?,?,TRUE,?,?)", id, deployment.Id, "inst-1", "127.0.0.1", 8080, now, now); err != nil {
			t.Fatal(err)
		}
		return &registryv1.ServiceInstance{Id: id, DeploymentId: deployment.Id, Name: "inst-1", Address: "127.0.0.1", Port: 8080, Enabled: true}
	}
	instance, err := NewInstanceRepository(db).Create(ctx, &registryv1.CreateInstanceRequest{
		DeploymentId: deployment.GetId(),
		Name:         "inst-1",
		Address:      "127.0.0.1",
		Port:         8080,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}
	return instance
}
