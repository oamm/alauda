package storage

import (
	"context"
	"testing"
	"time"
)

func TestScheduledCleanupDeadlinesAndShutdown(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	if err := db.InitializeRetention(ctx, 720); err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "operator"}
	p, err := db.Retention(ctx, "health-executions")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SaveRetention(ctx, actor, p.Key, RetentionChange{Hours: p.Hours, Enabled: true, Version: p.Version, Reason: "Reviewed execution data", Confirmed: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.CleanupSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Enabled = true
	_, err = db.SaveCleanupSchedule(ctx, actor, ScheduleChange{CleanupSchedule: s, Reason: "Approved schedule", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE cleanup_schedule SET next_run_us=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	more, x, err := db.cleanupStep(ctx)
	if err != nil || !more || x.Trigger != "Scheduled" || x.Dataset != p.Key {
		t.Fatalf("scheduler: %+v %v", x, err)
	}
	if _, err = db.Exec(ctx, "UPDATE cleanup_executions SET started_us=? WHERE id=?", time.Now().Add(-24*time.Hour).UnixMicro(), x.ID); err != nil {
		t.Fatal(err)
	}
	workerCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); db.RunRetention(workerCtx) }()
	defer func() { cancel(); <-done }()
	for {
		result, err := db.CleanupExecution(ctx, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == "Partially completed" {
			if result.Deleted != 0 || result.Batches != 0 || result.Finished == 0 {
				t.Fatal("deadline permitted destructive work")
			}
			break
		}
		select {
		case <-workerCtx.Done():
			t.Fatalf("deadline state was %s", result.Status)
		case <-time.After(10 * time.Millisecond):
		}
	}
	jobs, err := db.CleanupHistory(ctx, 25, 0)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("duplicate scheduled execution: %v %v", jobs, err)
	}
	schedule, err := db.CleanupSchedule(ctx)
	if err != nil || schedule.NextRun <= time.Now().UnixMicro() {
		t.Fatalf("next schedule: %+v %v", schedule, err)
	}
}
