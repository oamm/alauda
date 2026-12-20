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
		metadata := map[string]string{"status": sample.result, "operationalHealth": sample.result}
		if sample.result == "Unknown" {
			metadata["reasonCode"] = "PolicyDenied"
		}
		view, err := repo.RecordHealthResult(ctx, check, &v1.HealthResult{
			Timestamp: timestamppb.New(observed), Success: sample.result == "Healthy", Metadata: metadata,
		})
		if err != nil || view.CurrentState.String() != sample.state {
			t.Fatalf("sample %d: %v %v, want %s", i, view, err, sample.state)
		}
	}
	items, _, err := repo.QueryHealthResults(ctx, HealthResultsQuery{CheckID: check.Id, Status: "unknown"})
	if err != nil || len(items) != 1 || items[0].Metadata["reasonCode"] != "PolicyDenied" {
		t.Fatalf("blocked history filter: %v %v", items, err)
	}
	catalog, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{InstanceID: check.InstanceId, LatestStatus: "unknown"})
	if err != nil || len(catalog.Items) != 1 || catalog.Items[0].LatestReasonCode != "PolicyDenied" {
		t.Fatalf("blocked catalogue filter: %v %v", catalog, err)
	}
	overview, err := repo.ServiceMonitoringOverview(ctx, target.ServiceID, "")
	if err != nil || overview.Checks["unknown"] != 1 || overview.LastCheckedAt == "" || len(overview.Timeline) != 48 || len(overview.Durations) != 0 {
		t.Fatalf("compact monitoring observations: %+v, %v", overview, err)
	}
	lastBucket := overview.Timeline[len(overview.Timeline)-1]
	if lastBucket.HealthySeconds != 2 || lastBucket.UnhealthySeconds != 2 || lastBucket.DegradedSeconds != 0 {
		t.Fatalf("timeline lost known or unknown periods: %+v", lastBucket)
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

	endpoints := NewEndpointRepository(db)
	create := func(name string) string {
		t.Helper()
		item, err := endpoints.Create(ctx, &v1.CreateEndpointRequest{
			InstanceId: legacy.InstanceId, Name: name, Kind: v1.EndpointKind_ENDPOINT_KIND_REDIS, Port: 6380, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return item.Id
	}
	id := create("public")
	other := create("private")
	policy := HealthPolicy{Name: "proxy", EndpointName: "public", Type: "HEALTH_CHECK_TYPE_REDIS", Enabled: true,
		IntervalSeconds: 30, TimeoutSeconds: 5, FailuresBeforeUnhealthy: 2, SuccessesBeforeHealthy: 2}
	if _, err := repo.SaveHealthPolicy(ctx, target.ServiceID, policy); err != nil {
		t.Fatal(err)
	}
	checkTarget := func(want string, enabled bool) *v1.HealthCheck {
		t.Helper()
		item, err := repo.MaterializedHealthCheck(ctx, legacy.InstanceId, policy.Name)
		if err != nil || item.GetEndpointId() != want || item.GetEnabled() != enabled {
			t.Fatalf("materialized target: %v (%v), want %s enabled=%v", item, err, want, enabled)
		}
		return item
	}
	original := checkTarget(id, true)
	if _, err := endpoints.Update(ctx, &v1.UpdateEndpointRequest{Id: id, Name: new("renamed"), Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	create("public")
	if err := repo.ReconcileHealthPolicies(ctx); err != nil {
		t.Fatal(err)
	}
	checkTarget(id, false)
	if _, err := endpoints.Update(ctx, &v1.UpdateEndpointRequest{Id: id, Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReconcileHealthPolicies(ctx); err != nil {
		t.Fatal(err)
	}
	checkTarget(id, true)
	policy.EndpointName = "private"
	if _, err := repo.SaveHealthPolicy(ctx, target.ServiceID, policy); err != nil {
		t.Fatal(err)
	}
	if item := checkTarget(other, true); item.Id != original.Id {
		t.Fatal("explicit retarget replaced the materialized check")
	}
	if _, err := endpoints.Update(ctx, &v1.UpdateEndpointRequest{Id: id, Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	policy.Name, policy.EndpointName = "new-proxy", "renamed"
	if _, err := repo.SaveHealthPolicy(ctx, target.ServiceID, policy); err != nil {
		t.Fatal(err)
	}
	checkTarget("", false)
}
