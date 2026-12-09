package storage

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

func TestStatusHistorySQLite(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	statusHistoryContract(t, db)
}

func TestStatusHistoryPostgres(t *testing.T) {
	statusHistoryContract(t, postgresContractDB(t, context.Background()))
}

func TestStatusIntervalClassifiesRecordedEvidence(t *testing.T) {
	for _, test := range []struct {
		name   string
		day    StatusDay
		status string
	}{
		{"successful", StatusDay{Passed: 2, Successful: 2}, StatusOperational},
		{"unavailable", StatusDay{Failed: 2}, StatusUnavailable},
		{"mixed", StatusDay{Passed: 1, Successful: 1, Failed: 1}, StatusDegraded},
		{"degraded", StatusDay{Degraded: 1}, StatusDegraded},
		{"partially unknown", StatusDay{Passed: 1, Successful: 1, Unknown: 2}, StatusUnknown},
		{"unknown", StatusDay{Unknown: 1}, StatusUnknown},
		{"empty", StatusDay{}, StatusNoData},
	} {
		t.Run(test.name, func(t *testing.T) {
			item := StatusItem{Days: []StatusDay{test.day}}
			summarizeStatusHistory(&item)
			if item.Days[0].Status != test.status || (item.CheckSuccessRate == nil) != (item.ConclusiveResults == 0) {
				t.Fatalf("unexpected interval evidence: %+v", item)
			}
		})
	}
}

func statusHistoryContract(t *testing.T, db *Database) {
	t.Helper()
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "fixture"}
	v, err := db.StatusVisibility(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	v.Visibility, v.DisplayName = "public", "Redis"
	if _, err = db.SetStatusVisibility(ctx, actor, check.Id, v); err != nil {
		t.Fatal(err)
	}
	// Fixed UTC evidence across the US daylight-saving fall-back boundary.
	now := time.Date(2026, 11, 1, 8, 11, 0, 0, time.UTC)
	approvedAt := now.Add(-2 * time.Hour)
	if _, err = db.Exec(ctx, "UPDATE health_checks SET status_published_at=? WHERE id=?", approvedAt.Format(time.RFC3339Nano), check.Id); err != nil {
		t.Fatal(err)
	}
	s, err := db.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Groups = []StatusPresentationGroup{{ID: "fixture", Name: "Core", Components: []StatusComponent{{
		ID: "redis", ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Name: "Redis", CheckIDs: []string{check.Id}, Visibility: "public",
	}}}}
	s.Environments = []StatusPublishedEnvironment{{ID: target.EnvironmentID, Label: "dev"}}
	s, err = db.SetPublicStatusSettings(ctx, actor, s)
	if err != nil {
		t.Fatal(err)
	}
	record := func(id string, at time.Time, metadata, errorType string) error {
		_, err := db.Exec(ctx, "INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata,error_type) VALUES(?,?,?,?,?,?,?)",
			id, check.Id, check.InstanceId, at.Format(time.RFC3339Nano), true, metadata, errorType)
		return err
	}
	add := func(at time.Time, metadata, errorType string) {
		t.Helper()
		if err := record(uuid.NewString(), at, metadata, errorType); err != nil {
			t.Fatal(err)
		}
	}
	healthy := "{\"operationalHealth\":\"Healthy\",\"checkOutcome\":\"Passed\"}"
	unhealthy := "{\"operationalHealth\":\"Unhealthy\",\"checkOutcome\":\"Failed\"}"
	add(approvedAt.Add(-time.Minute), unhealthy, "")
	at := now.Truncate(5 * time.Minute).Add(-5 * time.Minute)
	sameID := uuid.NewString()
	if err := record(sameID, at, healthy, ""); err != nil {
		t.Fatal(err)
	}
	if err := record(sameID, at, healthy, ""); err == nil {
		t.Fatal("duplicate result ID was stored")
	}
	for i := 1; i < 22; i++ {
		add(at.Add(time.Duration(i)*time.Second), healthy, "")
	}
	add(at.Add(time.Minute), "{\"operationalHealth\":\"Unhealthy\",\"checkOutcome\":\"Blocked\"}", "policy_denied")
	add(at.Add(time.Minute+time.Second), "{\"checkOutcome\":\"Blocked\",\"reasonCode\":\"SecretResolutionFailed\"}", "credential_resolution_failed")
	add(at.Add(time.Minute+2*time.Second), "{\"checkOutcome\":\"NotExecuted\",\"reasonCode\":\"AgentUnavailable\"}", "agent_unavailable")
	add(at.Add(time.Minute+3*time.Second), "{\"checkOutcome\":\"Unknown\"}", "")
	add(at.Add(time.Minute+4*time.Second), "{\"checkOutcome\":\"Failed\"}", "execution_unavailable")
	add(now.Add(-500*time.Millisecond), "{\"checkOutcome\":\"Running\"}", "")
	add(now.Add(-250*time.Millisecond), "{\"checkOutcome\":\"NotExecuted\",\"reasonCode\":\"ExecutionCancelled\"}", "canceled")

	composed := func(public bool, rangeValue string) InternalStatusItem {
		t.Helper()
		items, limited, err := db.ComposedStatus(ctx, s, StatusFilter{Public: public, Range: rangeValue, Tolerance: 5 * time.Minute}, now)
		if err != nil || limited || len(items) != 1 {
			t.Fatalf("snapshot %v %v %v", items, limited, err)
		}
		return items[0]
	}
	private, public := composed(false, "1h"), composed(true, "1h")
	if !reflect.DeepEqual(private.Days, public.Days) || private.Status != public.Status ||
		!reflect.DeepEqual(private.LastCompletedCheck, public.LastCompletedCheck) ||
		!reflect.DeepEqual(private.CheckSuccessRate, public.CheckSuccessRate) ||
		!reflect.DeepEqual(private.ConclusiveRate, public.ConclusiveRate) {
		t.Fatal("internal and public evidence differ at the same evaluation time")
	}
	bucket := private.Days[len(private.Days)-2]
	if bucket.Start != at || bucket.End != at.Add(5*time.Minute) || bucket.Status != StatusUnknown ||
		bucket.Passed != 22 || bucket.Unknown != 5 || private.ConclusiveResults != 22 || private.RecordedResults != 27 ||
		private.CheckSuccessRate == nil || *private.CheckSuccessRate != 100 ||
		private.ConclusiveRate == nil || math.Abs(*private.ConclusiveRate-81.48148) > .001 {
		t.Fatalf("incorrect metrics: bucket=%+v success=%v conclusive=%v", bucket, private.CheckSuccessRate, private.ConclusiveRate)
	}
	if private.Days[len(private.Days)-1].Status != StatusNoData || private.Status != StatusUnknown {
		t.Fatal("a pending or cancelled result counted as completed")
	}
	add(now.Add(-100*time.Millisecond), healthy, "")
	for _, tc := range []struct {
		value string
		count int
		width time.Duration
	}{
		{"1h", 12, 5 * time.Minute}, {"6h", 24, 15 * time.Minute}, {"24h", 24, time.Hour},
		{"7d", 28, 6 * time.Hour}, {"30d", 30, 24 * time.Hour}, {"90d", 90, 24 * time.Hour},
	} {
		row := composed(true, tc.value)
		if row.Status != StatusOperational || len(row.Days) != tc.count ||
			row.Days[0].End.Sub(row.Days[0].Start) != tc.width || row.Days[len(row.Days)-1].End != now {
			t.Fatalf("incorrect %s bounds or current status", tc.value)
		}
	}
	add(now.Add(-50*time.Millisecond), unhealthy, "")
	row := composed(true, "1h")
	if row.Status != StatusUnavailable || row.Days[len(row.Days)-1].Status != StatusDegraded {
		t.Fatal("mixed interval erased the interruption")
	}
	second, err := NewHealthRepository(db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		InstanceId: check.InstanceId, Name: "Required second check", Enabled: true, IntervalSeconds: 60, TimeoutSeconds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.Groups[0].Components[0].CheckIDs = append(s.Groups[0].Components[0].CheckIDs, second.Id)
	s.Groups[0].Components[0].Visibility = "internal"
	add(now.Add(-10*time.Millisecond), healthy, "")
	if got := composed(false, "1h"); got.Status != StatusUnknown {
		t.Fatal("missing required evidence produced a definite health state")
	}
}
