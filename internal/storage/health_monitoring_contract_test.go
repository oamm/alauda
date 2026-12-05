package storage

import (
	"context"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func runMonitoringStorageContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	legacy := createTestHealthCheck(t, ctx, db)
	repo := NewHealthRepository(db)
	target, err := repo.GetHealthCheckTarget(ctx, legacy.Id)
	if err != nil || target.ServiceID == "" {
		t.Fatalf("legacy target: %+v %v", target, err)
	}
	if err := repo.DeleteHealthCheck(ctx, legacy.Id); err != nil {
		t.Fatal(err)
	}
	_, err = repo.SaveHealthPolicy(ctx, target.ServiceID, HealthPolicy{Name: "protocol", Type: "HEALTH_CHECK_TYPE_REDIS", Enabled: true,
		IntervalSeconds: 30, TimeoutSeconds: 5, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 2, Metadata: map[string]string{"impact": "critical"}})
	if err != nil {
		t.Fatal(err)
	}
	check, err := repo.MaterializedHealthCheck(ctx, legacy.InstanceId, "protocol")
	if err != nil || check.Metadata["policyScope"] != "Service" {
		t.Fatalf("materialized policy: %v %v", check, err)
	}
	release, claimed, err := repo.ClaimHealthCheck(ctx, check, true)
	if err != nil || !claimed {
		t.Fatalf("first lease: %v %v", claimed, err)
	}
	otherCore := NewHealthRepository(db)
	if _, claimed, err := otherCore.ClaimHealthCheck(ctx, check, false); err != nil || claimed {
		t.Fatalf("overlapping lease: %v %v", claimed, err)
	}
	release()
	if releaseNext, claimed, err := otherCore.ClaimHealthCheck(ctx, check, false); err != nil || !claimed {
		t.Fatalf("release did not allow another replica: %v %v", claimed, err)
	} else {
		releaseNext()
	}
	now := time.Now().UTC().Add(-time.Minute)
	for i, sample := range []struct{ result, state string }{
		{"Unhealthy", "HEALTH_STATE_UNKNOWN"}, {"Unhealthy", "HEALTH_STATE_UNHEALTHY"},
		{"Healthy", "HEALTH_STATE_UNHEALTHY"}, {"Healthy", "HEALTH_STATE_HEALTHY"},
		{"Unknown", "HEALTH_STATE_UNKNOWN"},
	} {
		observed := now.Add(time.Duration(i) * time.Second)
		view, err := repo.RecordHealthResult(ctx, check, &v1.HealthResult{
			Timestamp: timestamppb.New(observed), Success: sample.result == "Healthy", Metadata: map[string]string{"status": sample.result},
		})
		if err != nil || view.CurrentState.String() != sample.state {
			t.Fatalf("sample %d: %v %v, want %s", i, view, err, sample.state)
		}
	}
	if _, claimed, err := repo.ClaimHealthCheck(ctx, check, true); err != nil || !claimed {
		t.Fatalf("scheduled lease with last observation older than interval: %v %v", claimed, err)
	}
	availability, err := NewAvailabilityRepository(db).GetAvailability(ctx, &v1.GetAvailabilityRequest{ServiceId: target.ServiceID})
	if err != nil {
		t.Fatal(err)
	}
	day := availability.GetAvailability_24H()
	if day.ObservedAvailabilityPercent == nil || day.GetObservedAvailabilityPercent() != 50 ||
		day.GetMonitoringCoveragePercent() <= 0 || day.GetMonitoringCoveragePercent() >= 1 {
		t.Fatalf("unknown interval inflated coverage or availability: %v", day)
	}
}
