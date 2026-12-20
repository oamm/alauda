package storage

import (
	"context"
	"testing"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestServiceMonitoringProjection(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	repo := NewHealthRepository(db)
	target, err := repo.GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(state string, monitored bool) {
		t.Helper()
		snapshot, err := repo.MonitoringHealth(ctx, target.EnvironmentID)
		if err != nil {
			t.Fatal(err)
		}
		if got := snapshot.ServiceMonitoring[target.ServiceID]; got != (ServiceMonitoringState{State: state, Monitored: monitored}) {
			t.Fatalf("monitoring = %+v, want %s/%t", got, state, monitored)
		}
	}
	expect("Unknown", true)
	if _, err := db.Exec(ctx, "UPDATE health_checks SET enabled=0 WHERE id=?", check.Id); err != nil {
		t.Fatal(err)
	}
	expect("Disabled", false)
	if _, err := db.Exec(ctx, "UPDATE health_checks SET deleted_at=? WHERE id=?", time.Now().UTC().Format(time.RFC3339Nano), check.Id); err != nil {
		t.Fatal(err)
	}
	expect("Not monitored", false)
}

func TestAggregateHealthMatrix(t *testing.T) {
	for _, test := range []struct {
		healthy, unhealthy, unknown int
		want                        string
	}{
		{0, 0, 0, "Unknown"}, {1, 0, 0, "Healthy"}, {0, 1, 0, "Unhealthy"},
		{0, 0, 1, "Unknown"}, {2, 0, 0, "Healthy"}, {1, 1, 0, "Degraded"},
		{1, 0, 1, "Degraded"}, {0, 1, 1, "Unhealthy"}, {0, 0, 2, "Unknown"},
	} {
		if got := AggregateHealth(test.healthy, test.unhealthy, test.unknown); got != test.want {
			t.Errorf("AggregateHealth(%d,%d,%d)=%s, want %s", test.healthy, test.unhealthy, test.unknown, got, test.want)
		}
	}
}

func TestCurrentHealthLatestResultAndPartialCoverage(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()
	repo := NewHealthRepository(db)
	check := createTestHealthCheck(t, ctx, db)
	var serviceID, deploymentID string
	if err := db.QueryRow(ctx, `SELECT d.service_id,d.id FROM service_instances si JOIN service_deployments d ON d.id=si.deployment_id WHERE si.id=?`, check.InstanceId).Scan(&serviceID, &deploymentID); err != nil {
		t.Fatal(err)
	}
	assert := func(instance, service string) {
		t.Helper()
		snapshot, err := repo.CurrentHealth(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Instances[check.InstanceId] != instance || snapshot.Services[serviceID] != service {
			t.Fatalf("instance=%s service=%s, want %s/%s", snapshot.Instances[check.InstanceId], snapshot.Services[serviceID], instance, service)
		}
	}
	assert("Unknown", "Unknown")
	now := time.Now().UTC()
	if _, err := repo.RecordHealthResult(ctx, check, resultAt(true, now)); err != nil {
		t.Fatal(err)
	}
	assert("Healthy", "Healthy")
	if _, err := repo.RecordHealthResult(ctx, check, resultAt(false, now.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	assert("Unhealthy", "Unhealthy")
	if _, err := repo.RecordHealthResult(ctx, check, resultAt(true, now.Add(2*time.Second))); err != nil {
		t.Fatal(err)
	}
	assert("Healthy", "Healthy")
	second, err := NewInstanceRepository(db).Create(ctx, &registryv1.CreateInstanceRequest{DeploymentId: deploymentID, Name: "unmonitored", Address: "127.0.0.2", Port: 8080, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	assert("Healthy", "Degraded")
	if _, err := repo.RecordHealthResult(ctx, check, resultAt(false, now.Add(3*time.Second))); err != nil {
		t.Fatal(err)
	}
	assert("Unhealthy", "Unhealthy")
	if _, err := db.Exec(ctx, "UPDATE health_results SET timestamp='2000-01-01T00:00:00Z' WHERE health_check_id=?", check.Id); err != nil {
		t.Fatal(err)
	}
	assert("Unknown", "Unknown")
	if _, err := db.Exec(ctx, "UPDATE service_instances SET enabled=0 WHERE id=?", second.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE service_deployments SET health_enabled=0 WHERE id=?", deploymentID); err != nil {
		t.Fatal(err)
	}
	assert("Unknown", "Unknown")
}

func TestCurrentHealthSelectsLatestEligibleEvidence(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "postgres" {
				db = postgresContractDB(t, ctx)
			} else {
				db = newTestDatabase(t)
				defer db.Close()
			}
			check := createTestHealthCheck(t, ctx, db)
			repo := NewHealthRepository(db)
			target, err := repo.GetHealthCheckTarget(ctx, check.Id)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			revision := at.Format(time.RFC3339Nano)
			if _, err := db.Exec(ctx, "UPDATE health_checks SET measurement_started_at=? WHERE id=?", revision, check.Id); err != nil {
				t.Fatal(err)
			}
			insert := func(id string, offset time.Duration, success bool, metadata string) {
				t.Helper()
				if _, err := db.Exec(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
					VALUES(?,?,?,?,?,?)`, id, check.Id, check.InstanceId, at.Add(offset).Format(time.RFC3339Nano), success, metadata); err != nil {
					t.Fatal(err)
				}
			}
			expect := func(want string) {
				t.Helper()
				snapshot, err := repo.CurrentHealthForServices(ctx, target.EnvironmentID, []string{target.ServiceID})
				if err != nil {
					t.Fatal(err)
				}
				if got := snapshot.Instances[check.InstanceId]; got != want {
					t.Fatalf("instance health = %q, want %q", got, want)
				}
			}
			rejected := `{"registryMeasurementStart":"2000-01-01T00:00:00Z"}`
			insert("before-measurement", -time.Second, false, "{}")
			expect("Unknown")
			insert("eligible", time.Second, true, "{}")
			insert("other-measurement", 2*time.Second, false, rejected)
			insert("other-environment", 3*time.Second, false, `{"registryEnvironmentId":"different"}`)
			expect("Healthy")
			insert("newest-eligible", 3*time.Second, false, "{}")
			// At an equal timestamp the higher ID wins, but evidence from the
			// other environment must still be ignored.
			expect("Unhealthy")
			insert("latest", 4*time.Second, true, "{}")
			expect("Healthy")
		})
	}
}
