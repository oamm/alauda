package storage

import (
	"context"
	"fmt"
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

func TestStatusDurationComposition(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			var db *Database
			if provider == "postgres" {
				db = postgresContractDB(t, t.Context())
			} else {
				db = newTestDatabase(t)
				defer db.Close()
			}
			check := createTestHealthCheck(t, t.Context(), db)
			start := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
			record := func(at time.Time, state, outcome string, cadence int) {
				t.Helper()
				metadata := fmt.Sprintf(`{"operationalHealth":%q,"checkOutcome":%q,"monitorIntervalSeconds":"%d"}`, state, outcome, cadence)
				if _, err := db.Exec(t.Context(), `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
				 VALUES(?,?,?,?,?,?)`, uuid.NewString(), check.Id, check.InstanceId, at.Format(time.RFC3339Nano), outcome == "Passed", metadata); err != nil {
					t.Fatal(err)
				}
			}
			record(start.Add(-time.Nanosecond), "Healthy", "Passed", 300)
			record(start.Add(5*time.Minute), "Unknown", "Blocked", 300)
			record(start.Add(10*time.Minute), "Unhealthy", "Failed", 1200)
			record(start.Add(30*time.Minute), "Healthy", "Passed", 1800)
			record(start.Add(time.Hour), "Unknown", "NotExecuted", 60)
			read := func(rangeValue string, now time.Time) InternalStatusItem {
				t.Helper()
				items, _, err := db.ServiceStatus(t.Context(), StatusFilter{AllMonitored: true, Range: rangeValue}, now)
				if err != nil || len(items) != 1 {
					t.Fatalf("status query: %v %v", items, err)
				}
				return items[0]
			}
			end := start.Add(time.Hour)
			coarse := read("24h", end)
			fine := read("1h", end)
			last := coarse.Days[len(coarse.Days)-1]
			if last.Status != StatusDegraded || last.Partial || last.Start != start || last.End != end || last.Recorded != 3 || last.Outcomes.Blocked != 1 || last.Outcomes.NotExecuted != 0 {
				t.Fatalf("coarse bucket or exclusive boundary: %+v", last)
			}
			if coarse.Status != fine.Status || coarse.Status != StatusUnknown || last.Durations == nil || math.Abs(last.Durations.Unavailable-1200) > .001 || math.Abs(last.Durations.Operational-2100) > .001 {
				t.Fatalf("duration or freshness mismatch: %+v", last)
			}
			var duration, count float64
			for _, day := range fine.Days {
				count += float64(day.Recorded)
				if day.Durations != nil {
					duration += day.Durations.Unavailable
				}
			}
			if duration != last.Durations.Unavailable || count != float64(last.Recorded) || coarse.Availability != nil || fine.Availability != nil {
				t.Fatal("composition lost or double-counted evidence, or inferred availability during gaps")
			}
			partial := read("1h", start.Add(11*time.Minute)).Days
			if got := partial[len(partial)-1]; !got.Partial || got.Status != StatusUnavailable || got.Durations.Unavailable != 60 {
				t.Fatalf("partial bucket includes future time: %+v", got)
			}
		})
	}
}

func TestStatusIntervalClassifiesRecordedEvidence(t *testing.T) {
	for _, test := range []struct {
		name   string
		day    StatusDay
		status string
	}{
		{"successful", StatusDay{Passed: 2, Successful: 2, Outcomes: OutcomeCounts{Passed: 2}}, StatusOperational},
		{"unavailable", StatusDay{Failed: 2, Unsuccessful: 2, Outcomes: OutcomeCounts{Failed: 2}}, StatusUnavailable},
		{"mixed", StatusDay{Passed: 1, Successful: 1, Failed: 1, Unsuccessful: 1, Outcomes: OutcomeCounts{Passed: 1, Failed: 1}}, StatusDegraded},
		{"degraded", StatusDay{Degraded: 1, Successful: 1, Outcomes: OutcomeCounts{Passed: 1}}, StatusDegraded},
		{"postgres", StatusDay{Passed: 1098, Successful: 1098, Unknown: 4, Outcomes: OutcomeCounts{Passed: 1098, Unknown: 4}}, StatusOperational},
		{"redis broad range", StatusDay{Passed: 212, Successful: 212, Unknown: 788, Outcomes: OutcomeCounts{Passed: 212, Unknown: 788}}, StatusUnknown},
		{"redis recent range", StatusDay{Passed: 998, Successful: 998, Unknown: 2, Outcomes: OutcomeCounts{Passed: 998, Unknown: 2}}, StatusOperational},
		{"partially unknown", StatusDay{Passed: 1, Successful: 1, Unknown: 2, Outcomes: OutcomeCounts{Passed: 1, Unknown: 2}}, StatusUnknown},
		{"unknown", StatusDay{Unknown: 1, Outcomes: OutcomeCounts{Unknown: 1}}, StatusUnknown},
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

func TestStatusComponentRetainsRequiredMonitorEvidence(t *testing.T) {
	for _, test := range []struct {
		name    string
		warning bool
		want    string
	}{
		{"required monitor unavailable", false, StatusUnavailable},
		{"warning monitor impaired", true, StatusDegraded},
	} {
		t.Run(test.name, func(t *testing.T) {
			failed := InternalStatusItem{CheckID: "required", warning: test.warning, StatusItem: StatusItem{Status: StatusUnavailable,
				Days: []StatusDay{{Failed: 1, Unsuccessful: 1, Outcomes: OutcomeCounts{Failed: 1}}}}}
			optional := InternalStatusItem{CheckID: "optional", informational: true, StatusItem: StatusItem{Status: StatusOperational,
				Days: []StatusDay{{Passed: 1000, Successful: 1000, Outcomes: OutcomeCounts{Passed: 1000}}}}}
			for _, row := range []*InternalStatusItem{&failed, &optional} {
				summarizeStatusHistory(&row.StatusItem)
			}
			component := InternalStatusItem{StatusItem: StatusItem{Status: StatusOperational, Days: []StatusDay{{}}}}
			mergeStatusEvidence(&component, failed)
			mergeStatusEvidence(&component, optional)
			finishStatusComponent(&component)
			if component.Status != test.want || component.Days[0].Status != test.want || component.RecordedResults != 1001 ||
				component.CheckSuccessRate == nil || *component.CheckSuccessRate != (100.0*1000/1001) {
				t.Fatalf("component discarded required evidence or averaged metrics: %+v %+v", component, component.Days[0])
			}
		})
	}
}

func TestStatusReproducesPostgreSQLAndRedisEvidenceRatios(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	postgres := createTestHealthCheck(t, ctx, db)
	redis, err := NewHealthRepository(db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		InstanceId: postgres.InstanceId, Name: "redis-readiness", Enabled: true, IntervalSeconds: 60, TimeoutSeconds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	tx, err := db.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	add := func(check *v1.HealthCheck, at time.Time, passed, unknown int) {
		t.Helper()
		for i := 0; i < passed+unknown; i++ {
			metadata := `{"operationalHealth":"Unknown","checkOutcome":"Unknown"}`
			if i < passed {
				metadata = `{"operationalHealth":"Healthy","checkOutcome":"Passed"}`
			}
			stamp := at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
			if _, err := tx.ExecContext(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata) VALUES(?,?,?,?,?,?)`,
				uuid.NewString(), check.Id, check.InstanceId, stamp, i < passed, metadata); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(postgres, now.Add(-1102*time.Second), 1098, 4)
	add(redis, now.Add(-48*time.Hour), 31, 1969)
	add(redis, now.Add(-500*time.Second), 499, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	read := func(check *v1.HealthCheck, rangeValue string) InternalStatusItem {
		t.Helper()
		rows, _, err := db.ServiceStatus(ctx, StatusFilter{AllMonitored: true, CheckIDs: []string{check.Id}, Range: rangeValue}, now)
		if err != nil || len(rows) != 1 {
			t.Fatalf("status: %v %v", rows, err)
		}
		return rows[0]
	}
	pg := read(postgres, "30d")
	if last := pg.Days[len(pg.Days)-1]; last.Status != StatusOperational || pg.Status != StatusOperational || last.Recorded != 1102 ||
		pg.CheckSuccessRate == nil || *pg.CheckSuccessRate != 100 || pg.ConclusiveRate == nil || math.Abs(*pg.ConclusiveRate-99.637) > .001 {
		t.Fatalf("occasional inconclusive attempts erased PostgreSQL evidence: %+v", last)
	}
	wide, recent := read(redis, "30d"), read(redis, "24h")
	if *wide.ConclusiveRate != 21.2 || *recent.ConclusiveRate != 99.8 || *wide.CheckSuccessRate != 100 ||
		wide.Status != StatusOperational || wide.Status != recent.Status || wide.Days[len(wide.Days)-3].Status != StatusUnknown || recent.Days[len(recent.Days)-1].Status != StatusOperational {
		t.Fatal("Redis evidence ratios or classification changed with granularity")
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
	add(at.Add(time.Minute+4*time.Second), `{"checkOutcome":"Failed","operationalHealth":"Unhealthy","reasonCode":"CredentialRejected"}`, "authentication_failed")
	add(at.Add(time.Minute+5*time.Second), `[{"checkOutcome":"Passed","operationalHealth":"Healthy"}]`, "")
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
	if bucket.Start != at || bucket.End != at.Add(5*time.Minute) || bucket.Status != StatusOperational ||
		bucket.Passed != 22 || bucket.Unknown != 6 || private.ConclusiveResults != 22 || private.RecordedResults != 28 ||
		private.CheckSuccessRate == nil || *private.CheckSuccessRate != 100 ||
		private.ConclusiveRate == nil || math.Abs(*private.ConclusiveRate-78.57143) > .001 {
		t.Fatalf("incorrect metrics: bucket=%+v success=%v conclusive=%v", bucket, private.CheckSuccessRate, private.ConclusiveRate)
	}
	if private.Days[len(private.Days)-1].Status != StatusNoData || private.Status != StatusUnknown || private.CurrentReason != "StaleObservations" {
		t.Fatal("a pending or cancelled result counted as completed")
	}
	add(now.Add(-100*time.Millisecond), healthy, "")
	add(now.Add(-75*time.Millisecond), `{"checkOutcome":"Blocked","reasonCode":"SecretProviderTimeout"}`, "credential_resolution_failed")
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
