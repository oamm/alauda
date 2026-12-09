package storage

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestInstanceEnvironmentMigrationPreservesExistingIdentity(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if driver == "postgres" {
				db = openPostgresContractDB(t, ctx)
			} else {
				var err error
				db, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "instances.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
			}
			if err := runMigrationsBefore(ctx, db, "051_instance_environments.sql"); err != nil {
				t.Fatal(err)
			}
			check := seedLegacyHealthCheck(t, ctx, db)
			at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
			if _, err := db.Exec(ctx, `INSERT INTO endpoints(id,instance_id,name,kind,port,path,created_at,updated_at)
				VALUES('existing-endpoint',?,'ready',1,8080,'/ready',?,?)`, check.InstanceId, at, at); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `UPDATE health_checks SET endpoint_id='existing-endpoint' WHERE id=?`, check.Id); err != nil {
				t.Fatal(err)
			}
			original := legacyHealthTarget(t, ctx, db, check.Id)
			if _, err := db.Exec(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
				VALUES('before-memberships',?,?,?,TRUE,'{}')`, check.Id, check.InstanceId, at); err != nil {
				t.Fatal(err)
			}
			if err := RunMigrations(ctx, db); err != nil {
				t.Fatal(err)
			}
			instance, err := NewInstanceRepository(db).Get(ctx, check.InstanceId)
			if err != nil || instance.Id != check.InstanceId || len(instance.EnvironmentIds) != 1 || instance.EnvironmentIds[0] != original.EnvironmentID {
				t.Fatal("migration changed instance identity or lost the original environment", instance, err)
			}
			health := NewHealthRepository(db)
			target, err := health.GetHealthCheckTarget(ctx, check.Id)
			if err != nil || target.Check.Id != check.Id || target.EnvironmentID != original.EnvironmentID || target.Address != original.Address || target.Check.EndpointId != "existing-endpoint" || target.Path != "/ready" {
				t.Fatal("migration changed the monitor target or execution context", target, err)
			}
			history, _, err := health.QueryHealthResults(ctx, HealthResultsQuery{CheckID: check.Id, EnvironmentID: original.EnvironmentID})
			if err != nil || len(history) != 1 || history[0].ID != "before-memberships" {
				t.Fatal("migration lost historical execution evidence", history, err)
			}
		})
	}
}

func TestSharedInstanceEnvironmentDeletion(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if driver == "postgres" {
				db = openPostgresContractDB(t, ctx)
				if err := RunMigrations(ctx, db); err != nil {
					t.Fatal(err)
				}
			} else {
				db = newTestDatabase(t)
				defer db.Close()
			}
			check := createTestHealthCheck(t, ctx, db)
			health := NewHealthRepository(db)
			target, err := health.GetHealthCheckTarget(ctx, check.Id)
			if err != nil {
				t.Fatal(err)
			}
			environmentRepo := NewEnvironmentRepository(db)
			source, err := environmentRepo.Get(ctx, target.EnvironmentID)
			if err != nil {
				t.Fatal(err)
			}
			other, err := environmentRepo.Create(ctx, &v1.CreateEnvironmentRequest{Key: "secondary", Name: "Secondary"})
			if err != nil {
				t.Fatal(err)
			}
			instances := NewInstanceRepository(db)
			if _, err := instances.Update(ctx, &v1.UpdateInstanceRequest{Id: check.InstanceId, Enabled: true, Address: target.Address, Port: target.Port,
				Environments: &v1.InstanceEnvironments{EnvironmentIds: []string{source.Id, other.Id}}}); err != nil {
				t.Fatal(err)
			}
			checks, _, err := health.ListHealthChecks(ctx, &v1.ListHealthChecksRequest{InstanceId: check.InstanceId}, 20, "")
			if err != nil || len(checks) != 1 || checks[0].ExecutionEnvironmentId != source.Id {
				t.Fatal("membership edited monitor schedules", checks, err)
			}
			if _, err := health.RecordHealthResult(ctx, target.Check, &v1.HealthResult{Success: true}); err != nil {
				t.Fatal(err)
			}
			review, err := environmentRepo.ReviewDeletion(ctx, source.Id, "")
			if err != nil || !review.Blocked || review.SharedInstances != 1 || review.ReassignmentInstances != 0 {
				t.Fatal("review failed to identify the retained instance and execution dependency", review, err)
			}
			if _, err := environmentRepo.DeleteReviewed(ctx, AdminActor{Name: "test"}, source.Id, EnvironmentDeletionInput{Confirmation: source.Name, Revision: review.Revision}); !errors.Is(err, ErrEnvironmentDependencies) {
				t.Fatal("deletion bypassed the execution environment dependency", err)
			}
			if _, err := health.UpdateHealthCheck(ctx, &v1.UpdateHealthCheckRequest{Id: check.Id, ExecutionEnvironmentId: other.Id,
				Enabled: true, IntervalSeconds: check.IntervalSeconds, TimeoutSeconds: check.TimeoutSeconds,
				FailuresBeforeUnhealthy: check.FailuresBeforeUnhealthy, SuccessesBeforeHealthy: check.SuccessesBeforeHealthy}); err != nil {
				t.Fatal(err)
			}
			review, err = environmentRepo.ReviewDeletion(ctx, source.Id, "")
			if err != nil || review.Blocked {
				t.Fatal(review, err)
			}
			if _, err := environmentRepo.DeleteReviewed(ctx, AdminActor{Name: "test"}, source.Id, EnvironmentDeletionInput{Confirmation: source.Name, Revision: review.Revision}); err != nil {
				t.Fatal(err)
			}
			item, err := instances.Get(ctx, check.InstanceId)
			if err != nil || item.Id != check.InstanceId || len(item.EnvironmentIds) != 1 || item.EnvironmentIds[0] != other.Id {
				t.Fatal("shared instance did not survive environment removal", item, err)
			}
			current, err := health.GetHealthCheckTarget(ctx, check.Id)
			if err != nil || current.EnvironmentID != other.Id || current.Address != target.Address {
				t.Fatal("monitor execution context changed on deletion", current, err)
			}
			history, _, err := health.QueryHealthResults(ctx, HealthResultsQuery{EnvironmentID: source.Id})
			if err != nil || len(history) != 1 || history[0].EnvironmentID != source.Id {
				t.Fatal("historical result did not retain its execution environment", history, err)
			}
		})
	}
}
