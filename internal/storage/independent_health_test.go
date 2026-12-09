package storage

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
)

func TestIndependentHealthChecks(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "health.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
			}
			if err := runMigrationsBefore(ctx, db, "048_independent_health_checks.sql"); err != nil {
				t.Fatal(err)
			}
			registered := seedLegacyHealthCheck(t, ctx, db)
			original := legacyHealthTarget(t, ctx, db, registered.Id)
			at := time.Now().UTC().Add(-time.Minute)
			if _, err := db.Exec(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success)
				VALUES('original-result',?,?,?,TRUE)`, registered.Id, registered.InstanceId, at.Format(time.RFC3339Nano)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, "UPDATE health_checks SET direct_credential_envelope='fixture-envelope' WHERE id=?", registered.Id); err != nil {
				t.Fatal(err)
			}
			if err := RunMigrations(ctx, db); err != nil {
				t.Fatal(err)
			}
			if value, err := db.DirectHealthEnvelope(ctx, registered.Id); err != nil || value != "fixture-envelope" {
				t.Fatalf("migration did not preserve the existing envelope: %v", err)
			}
			dispatcher := &recordingAlertDispatcher{}
			repo := NewHealthRepositoryWithAlerts(db, dispatcher)
			target := &v1.DirectHealthTarget{EnvironmentId: original.EnvironmentID, Address: "direct.example.test", Port: 8080, Path: "/ready"}
			request := &v1.CreateHealthCheckRequest{Name: "independent", Type: registered.Type, DirectTarget: target,
				Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 4, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 1}
			request.InstanceId = registered.InstanceId
			if _, err := repo.CreateHealthCheck(ctx, request); !errors.Is(err, ErrAdminInvalid) {
				t.Fatalf("accepted ambiguous target: %v", err)
			}
			request.InstanceId = ""
			wrong := WithEnvironmentAccess(ctx, []string{"different-environment"})
			if _, err := repo.CreateHealthCheck(wrong, request); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("accepted unauthorized environment: %v", err)
			}
			check, err := repo.CreateHealthCheck(ctx, request)
			if err != nil || check.InstanceId != "" || check.DirectTarget == nil {
				t.Fatalf("direct check: %v %v", check, err)
			}
			due, err := repo.ListDueHealthCheckTargets(ctx, 20)
			if err != nil {
				t.Fatal(err)
			}
			var scheduled HealthCheckTarget
			for _, candidate := range due {
				if candidate.Check.Id == check.Id {
					scheduled = candidate
				}
			}
			if scheduled.Check == nil || scheduled.ServiceID != "" || scheduled.EnvironmentID != target.EnvironmentId || scheduled.Path != target.Path {
				t.Fatalf("incorrect scheduler target: %+v", scheduled)
			}
			checkAt := time.Now().UTC().Add(-time.Second)
			record := func(success bool, status, outcome string) *v1.HealthStateView {
				t.Helper()
				checkAt = checkAt.Add(time.Millisecond)
				result := resultAt(success, checkAt)
				result.Metadata = map[string]string{"operationalHealth": status, "status": status, "checkOutcome": outcome}
				state, err := repo.RecordHealthResult(ctx, scheduled.Check, result)
				if err != nil {
					t.Fatal(err)
				}
				return state
			}
			if record(false, "Unknown", "Blocked").CurrentState != v1.HealthState_HEALTH_STATE_UNKNOWN {
				t.Fatal("blocked execution became service evidence")
			}
			record(false, "Unhealthy", "Failed")
			if record(false, "Unhealthy", "Failed").CurrentState != v1.HealthState_HEALTH_STATE_UNHEALTHY {
				t.Fatal("direct check failure threshold was ignored")
			}
			incidents := NewIncidentRepository(db)
			items, _, err := incidents.List(ctx, target.EnvironmentId, "", "", "", v1.IncidentState_INCIDENT_STATE_OPEN, 20, "")
			if err != nil || len(items) != 1 || items[0].InstanceId != "" || items[0].Metadata["health_check_id"] != check.Id {
				t.Fatalf("standalone incident: %v %v", items, err)
			}
			record(true, "Healthy", "Passed")
			if len(dispatcher.calls) != 2 || dispatcher.calls[0].notificationType != "unhealthy" ||
				dispatcher.calls[1].notificationType != "recovered" || dispatcher.calls[0].incident.Metadata["health_check_id"] != check.Id {
				t.Fatal("standalone incident transitions did not reach alert dispatch")
			}
			history, _, err := repo.QueryHealthResults(ctx, HealthResultsQuery{CheckID: check.Id})
			if err != nil || len(history) != 4 || history[0].Address != target.Address || history[0].Path != target.Path {
				t.Fatalf("direct history: %v %v", history, err)
			}
			available, err := NewAvailabilityRepository(db).GetAvailability(ctx, &v1.GetAvailabilityRequest{HealthCheckId: check.Id})
			if err != nil || available.Availability_24H.ObservedAvailabilityPercent == nil {
				t.Fatalf("missing direct availability evidence: %v %v", available, err)
			}
			statusSettings, err := db.PublicStatusSettings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			statusSettings.Environments = []StatusPublishedEnvironment{{ID: target.EnvironmentId, Label: "Public environment"}}
			statusSettings.Groups = []StatusPresentationGroup{{ID: "public-group", Name: "External systems", Components: []StatusComponent{{
				ID: "component", EnvironmentID: target.EnvironmentId, Name: "Public check label", CheckIDs: []string{check.Id}, Visibility: "public",
			}}}}
			actor := AdminActor{Name: "fixture"}
			if _, err := db.SetPublicStatusSettings(ctx, actor, statusSettings); !errors.Is(err, ErrAdminPermission) {
				t.Fatalf("unapproved standalone check publication: %v", err)
			}
			approval, err := db.StatusVisibility(ctx, check.Id)
			if err != nil {
				t.Fatal(err)
			}
			statusSettings.CheckApprovals = []StatusCheckApproval{{
				ID: check.Id, DisplayName: "Public check label", Revision: approval.Revision, CheckRevision: approval.CheckRevision,
			}}
			statusSettings, err = db.SetPublicStatusSettings(ctx, actor, statusSettings)
			if err != nil {
				t.Fatal(err)
			}
			checkAt = time.Now().UTC().Add(time.Second)
			record(true, "Healthy", "Passed")
			public, _, err := db.ComposedStatus(ctx, statusSettings, StatusFilter{Public: true, Range: "1h"}, checkAt.Add(time.Second))
			if err != nil || len(public) != 1 || public[0].Name != "Public check label" || public[0].Status != StatusOperational {
				t.Fatalf("standalone publication: %v %v", public, err)
			}
			if err := NewInstanceRepository(db).Delete(ctx, registered.InstanceId); !errors.Is(err, ErrHealthCheckDependency) {
				t.Fatalf("orphaned a registered check: %v", err)
			}
			move := &v1.UpdateHealthCheckRequest{Id: registered.Id, DirectTarget: target, Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 4}
			authority := secrets.WithAuthority(ctx, secrets.Authority{Execute: true, Actor: "fixture"})
			moved, err := repo.UpdateHealthCheck(authority, move)
			if err != nil || moved.Id != registered.Id || moved.MeasurementStartedAt == "" {
				t.Fatalf("reassociation: %v %v", moved, err)
			}
			if value, err := db.DirectHealthEnvelope(ctx, moved.Id); err != nil || value != "" {
				t.Fatalf("credential envelope survived reassociation: %v", err)
			}
			if err := NewInstanceRepository(db).Delete(ctx, registered.InstanceId); err != nil {
				t.Fatal(err)
			}
			history, _, err = repo.QueryHealthResults(ctx, HealthResultsQuery{CheckID: moved.Id})
			if err != nil || len(history) != 1 || history[0].InstanceID != registered.InstanceId || history[0].Address == target.Address {
				t.Fatalf("reassociation relabeled historical target: %v %v", history, err)
			}
			list, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{TargetSource: "direct"})
			if err != nil || list.Total != 2 {
				t.Fatalf("direct catalog: %+v %v", list, err)
			}
		})
	}
}
