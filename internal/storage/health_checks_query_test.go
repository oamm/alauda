package storage

import (
	"context"
	"testing"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestQueryHealthChecksCatalogFiltersAndPaginates(t *testing.T) {
	ctx := context.Background()
	db := newTestDatabase(t)
	defer db.Close()
	seed := createTestHealthCheck(t, ctx, db)
	repo := NewHealthRepository(db)
	for i := 0; i < 26; i++ {
		_, err := repo.CreateHealthCheck(ctx, &registryv1.CreateHealthCheckRequest{
			InstanceId: seed.GetInstanceId(), Name: "check-" + string(rune('a'+i)),
			Type: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP, Enabled: i%2 == 0,
			IntervalSeconds: 10, TimeoutSeconds: 3,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	first, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 27 || len(first.Items) != 25 || first.PageSize != 25 {
		t.Fatalf("default catalog page = total %d, items %d, size %d; want 27, 25, 25", first.Total, len(first.Items), first.PageSize)
	}
	second, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{Page: 2, PageSize: 25})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 2 || second.Items[0].Name == first.Items[len(first.Items)-1].Name {
		t.Fatalf("second catalog page = %+v; want remaining deterministic rows", second.Items)
	}

	search, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{Search: "inst-1", PageSize: 25})
	if err != nil || search.Total != 27 {
		t.Fatalf("human-readable instance search = total %d, error %v; want 27", search.Total, err)
	}
	enabled := false
	disabled, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{Enabled: &enabled, PageSize: 25})
	if err != nil || disabled.Total != 13 {
		t.Fatalf("disabled filter = total %d, error %v; want 13", disabled.Total, err)
	}

	if _, err := repo.RecordHealthResult(ctx, seed, &registryv1.HealthResult{
		Timestamp: timestamppb.New(time.Now().UTC()), Success: true,
	}); err != nil {
		t.Fatal(err)
	}
	healthy, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{LatestStatus: "healthy", PageSize: 25})
	if err != nil || healthy.Total != 1 || healthy.Items[0].LatestStatus != "healthy" {
		t.Fatalf("healthy latest-result filter = %+v, error %v; want seed only", healthy, err)
	}
}

func TestMonitorProjectionAndHistory(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "postgres" {
				db = postgresContractDB(t, ctx)
			} else {
				db = newTestDatabase(t)
				t.Cleanup(func() { db.Close() })
			}
			repo := NewHealthRepository(db)
			registered := createTestHealthCheck(t, ctx, db)
			target, err := repo.GetHealthCheckTarget(ctx, registered.Id)
			if err != nil {
				t.Fatal(err)
			}
			create := func(name string, enabled bool) *registryv1.HealthCheck {
				t.Helper()
				check, err := repo.CreateHealthCheck(ctx, &registryv1.CreateHealthCheckRequest{
					Name: name, Enabled: enabled, Type: registered.Type, IntervalSeconds: 60, TimeoutSeconds: 3,
					DirectTarget: &registryv1.DirectHealthTarget{EnvironmentId: target.EnvironmentID, Address: "gateway.example.test", Port: 443},
				})
				if err != nil {
					t.Fatal(err)
				}
				return check
			}
			pending, disabled, blocked := create("pending", true), create("disabled", false), create("blocked", true)
			for _, sample := range []struct {
				check                  *registryv1.HealthCheck
				source, outcome, state string
			}{{registered, "Core", "Passed", "Healthy"}, {blocked, "Agent", "Blocked", "Unknown"}} {
				result := resultAt(sample.outcome == "Passed", time.Now().UTC().Add(-time.Second))
				result.Metadata = map[string]string{"checkOutcome": sample.outcome, "operationalHealth": sample.state, "executionSource": sample.source}
				if _, err := repo.RecordHealthResult(ctx, sample.check, result); err != nil {
					t.Fatal(err)
				}
			}
			want := map[string]string{registered.Id: "healthy", pending.Id: "pending", disabled.Id: "disabled", blocked.Id: "unknown"}
			catalog, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{EnvironmentID: target.EnvironmentID, Summarize: true})
			if err != nil || catalog.Total != len(want) {
				t.Fatalf("scoped monitor catalog: %+v %v", catalog, err)
			}
			for _, row := range catalog.Items {
				if state := want[row.ID]; row.MonitorStatus != state || catalog.Summary[state] != 1 {
					t.Errorf("monitor state for %s is %s, want %s", row.Name, row.MonitorStatus, state)
				}
			}
			filtered, err := repo.QueryHealthChecks(ctx, HealthChecksQuery{CheckID: pending.Id, TargetSource: "direct", MonitorStatus: "pending", Type: pending.Type.String(), ExecutionSource: "Core", Summarize: true})
			if err != nil || filtered.Total != 1 || filtered.Items[0].ID != pending.Id {
				t.Fatalf("combined filters: %+v %v", filtered, err)
			}
			restricted := WithEnvironmentAccess(ctx, []string{"denied"})
			catalog, err = repo.QueryHealthChecks(restricted, HealthChecksQuery{CheckID: pending.Id, AllowedEnvironmentIDs: []string{"denied"}, Summarize: true})
			if err != nil || catalog.Total != 0 || catalog.Summary["pending"] != 0 {
				t.Fatalf("out-of-scope count: %+v %v", catalog, err)
			}
			snapshot, err := repo.CurrentHealth(ctx, target.EnvironmentID)
			if err != nil || snapshot.ConfiguredChecks[registered.InstanceId] != 1 || snapshot.ActiveChecks[registered.InstanceId] != 1 || len(snapshot.ConfiguredChecks) != 1 {
				t.Fatalf("standalone checks affected instance coverage: %+v %v", snapshot, err)
			}
			results, _, err := repo.QueryHealthResults(ctx, HealthResultsQuery{CheckID: blocked.Id, ExecutionSource: "Agent"})
			if err != nil || len(results) != 1 || results[0].ExecutionSource != "Agent" || results[0].InstanceID != "" {
				t.Fatalf("Agent history did not retain standalone association: %+v %v", results, err)
			}
			availability, err := NewAvailabilityRepository(db).GetAvailability(ctx, &registryv1.GetAvailabilityRequest{HealthCheckId: registered.Id, EnvironmentId: target.EnvironmentID})
			if err != nil || availability.GetAvailability_24H().ObservedAvailabilityPercent == nil {
				t.Fatalf("associated monitor did not have scoped availability: %v %v", availability, err)
			}
			if _, err := NewAvailabilityRepository(db).GetAvailability(restricted, &registryv1.GetAvailabilityRequest{HealthCheckId: registered.Id}); err == nil {
				t.Fatal("out-of-scope monitor availability was readable")
			}
			projection, _, err := db.ServiceStatus(ctx, StatusFilter{AllMonitored: true, CheckIDs: []string{blocked.Id}, Range: "24h"}, time.Now())
			if err != nil || len(projection) != 1 || projection[0].RecordedResults != 1 || projection[0].Status != StatusUnknown {
				t.Fatalf("blocked execution must remain unknown in the scoped timeline: %+v %v", projection, err)
			}
		})
	}
}
