package storage

import (
	"context"
	"database/sql"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
	"testing"
	"time"
)

func runEnvironmentDeletionEmpty(t *testing.T, db *Database) {
	r := NewEnvironmentRepository(db)
	e, err := r.Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "empty", Name: "Empty"})
	if err != nil {
		t.Fatal(err)
	}
	review, err := r.ReviewDeletion(t.Context(), e.Id, "")
	if err != nil {
		t.Fatal(err)
	}
	if review.Blocked || review.Services != 0 {
		t.Fatal(review)
	}
	in := EnvironmentDeletionInput{Confirmation: e.Name, Revision: review.Revision}
	if _, err = r.DeleteReviewed(t.Context(), AdminActor{Name: "tester"}, e.Id, in); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Get(t.Context(), e.Id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("environment still active", err)
	}
	var count int
	if err = db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE action='environment.delete' AND resource_id=?", e.Id).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
func runEnvironmentTransferContract(t *testing.T, db *Database) {
	t.Helper()
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	health := NewHealthRepository(db)
	target, err := health.GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	r := NewEnvironmentRepository(db)
	dest, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "transfer-dest", Name: "Destination"})
	if err != nil {
		t.Fatal(err)
	}
	source, err := r.Get(ctx, target.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = health.RecordHealthResult(ctx, target.Check, &v1.HealthResult{Success: true, Timestamp: timestamppb.New(time.Now())}); err != nil {
		t.Fatal(err)
	}
	// Older executions had no environment snapshot, including JSON null metadata.
	if _, err = db.Exec(ctx, "UPDATE health_results SET metadata='null' WHERE instance_id=?", check.InstanceId); err != nil {
		t.Fatal(err)
	}
	before, err := r.ReviewDeletion(ctx, source.Id, "")
	if err != nil || !before.Blocked {
		t.Fatal(before, err)
	}
	review, err := r.ReviewDeletion(ctx, source.Id, dest.Id)
	if err != nil {
		t.Fatal(err)
	}
	if review.Blocked {
		t.Fatal(review.Dependencies)
	}
	release, ok, err := health.ClaimHealthCheck(ctx, target.Check, false)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{Name: "tester"}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); !errors.Is(err, ErrEnvironmentDependencies) {
		t.Fatal("active check transferred", err)
	}
	release()
	review, err = r.ReviewDeletion(ctx, source.Id, dest.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{Name: "tester"}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); err != nil {
		t.Fatal(err)
	}
	moved, err := health.GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	if moved.EnvironmentID != dest.Id || moved.Check.Id != target.Check.Id || moved.Check.InstanceId != target.Check.InstanceId || moved.Port != target.Port || moved.Address != target.Address {
		t.Fatal("identity or endpoint changed", moved)
	}
	if release, ok, err := health.ClaimHealthCheck(ctx, target.Check, false); err != nil || ok {
		if release != nil {
			release()
		}
		t.Fatal("stale queued execution admitted", err)
	}
	if _, err = health.RecordHealthResult(ctx, target.Check, &v1.HealthResult{Success: true}); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale result recorded", err)
	}
	records, _, err := health.QueryHealthResults(ctx, HealthResultsQuery{EnvironmentID: source.Id})
	if err != nil || len(records) != 1 || records[0].EnvironmentID != source.Id {
		t.Fatal("history retargeted", records, err)
	}
	records, _, err = health.QueryHealthResults(ctx, HealthResultsQuery{EnvironmentID: dest.Id})
	if err != nil || len(records) != 0 {
		t.Fatal("destination inherited health history", records, err)
	}
	snapshot, err := health.CurrentHealth(ctx, dest.Id)
	if err != nil || snapshot.Instances[target.Check.InstanceId] != "Unknown" {
		t.Fatal(snapshot, err)
	}
}
func TestEnvironmentTransferSQLite(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runEnvironmentTransferContract(t, db)
}
func TestEnvironmentTransferPostgres(t *testing.T) {
	db := openPostgresContractDB(t, context.Background())
	if err := RunMigrations(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	runEnvironmentTransferContract(t, db)
}
func runEnvironmentTransferConflictAndRollback(t *testing.T, db *Database) {
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	r := NewEnvironmentRepository(db)
	source, err := r.Get(ctx, target.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "dest", Name: "Destination"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewDeploymentRepository(db).Create(ctx, &v1.CreateDeploymentRequest{ServiceId: target.ServiceID, EnvironmentId: dest.Id})
	if err != nil {
		t.Fatal(err)
	}
	review, err := r.ReviewDeletion(ctx, source.Id, dest.Id)
	if err != nil || !review.Blocked {
		t.Fatal("destination conflict missed", review, err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); !errors.Is(err, ErrEnvironmentDependencies) {
		t.Fatal(err)
	}
	dest, err = r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "clear-destination", Name: "Clear destination"})
	if err != nil {
		t.Fatal(err)
	}
	review, err = r.ReviewDeletion(ctx, source.Id, dest.Id)
	if err != nil {
		t.Fatal(err)
	}
	trigger := `CREATE TRIGGER reject_environment_audit BEFORE INSERT ON audit_logs WHEN NEW.action='environment.delete' BEGIN SELECT RAISE(ABORT,'fixture'); END`
	if db.provider == "postgres" {
		trigger = `CREATE FUNCTION fixture_reject_environment_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='environment.delete' THEN RAISE EXCEPTION 'fixture audit failure'; END IF; RETURN NEW; END; $$; CREATE TRIGGER reject_environment_audit BEFORE INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION fixture_reject_environment_audit()`
	}
	if _, err = db.Exec(ctx, trigger); err != nil {
		t.Fatal(err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); err == nil {
		t.Fatal("failed audit committed transfer")
	}
	still, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil || still.EnvironmentID != source.Id {
		t.Fatal("rollback failed", still, err)
	}
	dropTrigger := "DROP TRIGGER reject_environment_audit"
	if db.provider == "postgres" {
		dropTrigger += " ON audit_logs"
	}
	if _, err = db.Exec(ctx, dropTrigger); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE service_instances SET address='changed.example',updated_at=? WHERE id=?", time.Now().Format(time.RFC3339Nano), check.InstanceId); err != nil {
		t.Fatal(err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale review accepted", err)
	}
}

func runEnvironmentDeletionSecurityDependencies(t *testing.T, open func(*testing.T) *Database) {
	for _, kind := range []string{"credentialBinding", "secretProvider", "networkPolicy", "agent", "statusConfiguration", "alertPolicy"} {
		t.Run(kind, func(t *testing.T) {
			db := open(t)
			defer db.Close()
			ctx := t.Context()
			check := createTestHealthCheck(t, ctx, db)
			target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
			if err != nil {
				t.Fatal(err)
			}
			r := NewEnvironmentRepository(db)
			source, err := r.Get(ctx, target.EnvironmentID)
			if err != nil {
				t.Fatal(err)
			}
			dest, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "dest", Name: "Destination"})
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "credentialBinding":
				_, err = db.Exec(ctx, `UPDATE health_checks SET metadata='{"authenticationMode":"ExternalSecretProvider","verificationObjective":"OperationalHealth"}' WHERE id=?`, check.Id)
			case "secretProvider":
				_, err = db.Exec(ctx, `INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES('provider',1,?,'Provider','',1)`, `{"enabled":true,"environmentMappings":[{"environmentId":"`+source.Id+`","providerEnvironment":"dev"}]}`)
			case "networkPolicy":
				_, err = db.Exec(ctx, `INSERT INTO network_policy_rules(id,version,document) VALUES('rule',1,?)`, `{"enabled":true,"environmentId":"`+source.Id+`","action":"Allow"}`)
			case "agent":
				_, err = db.Exec(ctx, `INSERT INTO monitoring_agents(id,name,environment_id,enrollment_expires) VALUES('agent','Agent',?,0)`, source.Id)
			case "statusConfiguration":
				_, err = db.Exec(ctx, `UPDATE application_settings SET document=? WHERE setting_key='public-service-status'`, `{"publishedEnvironments":[{"id":"`+source.Id+`"}]}`)
			case "alertPolicy":
				_, err = db.Exec(ctx, `INSERT INTO alert_policies(id,deployment_id,created_at,updated_at) SELECT 'alert',deployment_id,?,? FROM service_instances WHERE id=?`, time.Now().Format(time.RFC3339Nano), time.Now().Format(time.RFC3339Nano), check.InstanceId)
			}
			if err != nil {
				t.Fatal(err)
			}
			review, err := r.ReviewDeletion(ctx, source.Id, dest.Id)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, d := range review.Dependencies {
				if d.Kind == kind {
					found = true
				}
			}
			if !review.Blocked || !found {
				t.Fatal("security dependency was not identified", review)
			}
			if _, err = r.DeleteReviewed(ctx, AdminActor{Name: "tester"}, source.Id, EnvironmentDeletionInput{dest.Id, source.Name, review.Revision}); !errors.Is(err, ErrEnvironmentDependencies) {
				t.Fatal(err)
			}
			still, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
			if err != nil || still.EnvironmentID != source.Id {
				t.Fatal("security failure partially moved registry", still, err)
			}
		})
	}
}
func runConcurrentEnvironmentDeletion(t *testing.T, db *Database) {
	r := NewEnvironmentRepository(db)
	source, err := r.Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "concurrent", Name: "Concurrent"})
	if err != nil {
		t.Fatal(err)
	}
	review, err := r.ReviewDeletion(t.Context(), source.Id, "")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := r.DeleteReviewed(t.Context(), AdminActor{Name: "tester"}, source.Id, EnvironmentDeletionInput{Confirmation: source.Name, Revision: review.Revision})
			results <- err
		}()
	}
	succeeded := 0
	for range 2 {
		err := <-results
		if err == nil {
			succeeded++
		} else if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
	}
	if succeeded != 1 {
		t.Fatal("concurrent deletion did not have one atomic winner", succeeded)
	}
}

func runEnvironmentDeletionRetainsDisabledCredentials(t *testing.T, db *Database) {
	ctx := t.Context()
	r := NewEnvironmentRepository(db)
	source, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "retired", Name: "Retired"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES('retired-provider',1,?,'Retired provider',?,0)`, `{"enabled":false,"environmentMappings":[{"environmentId":"`+source.Id+`","providerEnvironment":"retired"}]}`, source.Id); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled) VALUES('retired-reference','retired-provider',1,'{"enabled":false}','Retired reference','',?,0)`, source.Id); err != nil {
		t.Fatal(err)
	}
	review, err := r.ReviewDeletion(ctx, source.Id, "")
	if err != nil || review.Blocked {
		t.Fatal(review, err)
	}
	if _, err = r.DeleteReviewed(ctx, AdminActor{Name: "tester"}, source.Id, EnvironmentDeletionInput{Confirmation: source.Name, Revision: review.Revision}); err != nil {
		t.Fatal(err)
	}
	var environment string
	if err = db.QueryRow(ctx, "SELECT environment_id FROM secret_references WHERE id='retired-reference'").Scan(&environment); err != nil || environment != source.Id {
		t.Fatal("retired credential context was rewritten", environment, err)
	}
}

func runEnvironmentTransferWaitsForCancelledAgentDeadline(t *testing.T, db *Database) {
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	r := NewEnvironmentRepository(db)
	dest, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "dest", Name: "Destination"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO monitoring_agents(id,name,environment_id,status,enrollment_expires) VALUES('retired-agent','Retired agent',?,'Deleted',0)`, target.EnvironmentID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state) VALUES('inflight','retired-agent',?,'config','policy','central','ProtocolAvailability',?,?,'Cancelled')`, check.Id, time.Now().UnixMilli(), time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	review, err := r.ReviewDeletion(ctx, target.EnvironmentID, dest.Id)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, dep := range review.Dependencies {
		if dep.Kind == "agentExecution" {
			found = true
		}
	}
	if !review.Blocked || !found {
		t.Fatal("cancelled job deadline did not fence reassignment", review)
	}
	if _, err = db.Exec(ctx, "UPDATE monitoring_agent_jobs SET deadline=0 WHERE id='inflight'"); err != nil {
		t.Fatal(err)
	}
	review, err = r.ReviewDeletion(ctx, target.EnvironmentID, dest.Id)
	if err != nil || review.Blocked {
		t.Fatal(review, err)
	}
}

func TestEnvironmentDeletionEmpty(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runEnvironmentDeletionEmpty(t, db)
}

func TestEnvironmentTransferConflictAndRollback(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runEnvironmentTransferConflictAndRollback(t, db)
}

func TestConcurrentEnvironmentDeletion(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runConcurrentEnvironmentDeletion(t, db)
}

func TestEnvironmentDeletionRetainsDisabledCredentials(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runEnvironmentDeletionRetainsDisabledCredentials(t, db)
}

func TestEnvironmentTransferWaitsForCancelledAgentDeadline(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	runEnvironmentTransferWaitsForCancelledAgentDeadline(t, db)
}

func TestEnvironmentDeletionSecurityDependencies(t *testing.T) {
	runEnvironmentDeletionSecurityDependencies(t, newTestDatabase)
}

func TestEnvironmentLifecyclePostgresMatrix(t *testing.T) {
	open := func(t *testing.T) *Database {
		db := openPostgresContractDB(t, t.Context())
		if err := RunMigrations(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		return db
	}
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *Database)
	}{
		{"empty", runEnvironmentDeletionEmpty}, {"transfer", runEnvironmentTransferContract}, {"rollback", runEnvironmentTransferConflictAndRollback}, {"concurrent", runConcurrentEnvironmentDeletion}, {"disabledCredentials", runEnvironmentDeletionRetainsDisabledCredentials}, {"cancelledAgent", runEnvironmentTransferWaitsForCancelledAgentDeadline},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, open(t)) })
	}
	t.Run("security", func(t *testing.T) { runEnvironmentDeletionSecurityDependencies(t, open) })
}

func TestEnvironmentTransferRejectsIneligibleDestinations(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	r := NewEnvironmentRepository(db)
	disabled, err := r.Create(ctx, &v1.CreateEnvironmentRequest{Key: "disabled", Name: "Disabled"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE environments SET enabled=FALSE WHERE id=?", disabled.Id); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{"", target.EnvironmentID, "missing", disabled.Id} {
		review, err := r.ReviewDeletion(ctx, target.EnvironmentID, destination)
		if err != nil || !review.Blocked {
			t.Fatal(destination, review, err)
		}
		if _, err = r.DeleteReviewed(ctx, AdminActor{Name: "tester"}, target.EnvironmentID, EnvironmentDeletionInput{destination, review.Name, review.Revision}); !errors.Is(err, ErrEnvironmentDependencies) {
			t.Fatal(destination, err)
		}
	}
}
