package agentstate

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

func fixture(now time.Time) agentwire.Schedule {
	check := agentwire.ScheduledCheck{
		ID: uuid.NewString(), Revision: "first revision", Policy: "1", Interval: 5, Timeout: 3,
		Definition: health.LocalDefinition{ID: uuid.NewString(), Environment: uuid.NewString(),
			Host: "10.1.2.3", Port: 443, Protocol: "tcp", Objective: health.LocalTCPVerification},
	}
	grant := agentwire.Schedule{Agent: uuid.NewString(), Grant: uuid.NewString(), LocalPolicy: strings.Repeat("a", 64),
		Issued: now.UnixMilli(), Until: now.Add(time.Minute).UnixMilli(), Checks: []agentwire.ScheduledCheck{check}}
	grant.Revision = grant.Digest()
	return grant
}

func verified(id string) agentwire.Report {
	return agentwire.Report{ID: id, Outcome: "Passed", Level: "TCP", Code: "Verified", Reachability: "Reachable",
		Capabilities: []string{"TCP"}, Protocol: "NotApplicable", Operational: "NotApplicable", TLS: "NotApplicable"}
}

func TestRequestedExecutionReceiptSurvivesRestartAndAcknowledgment(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	job := agentwire.Job{Agent: uuid.NewString(), Monitor: uuid.NewString(), Issued: now,
		Request: health.LocalRequest{ID: uuid.NewString(), Deadline: now.Add(time.Minute)}}
	path := filepath.Join(t.TempDir(), "agent.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReserveLease(ctx, job, now); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishLease(ctx, job, now, now, verified(job.Request.ID)); err != nil {
		t.Fatal(err)
	}
	if err := store.Acknowledge(ctx, job.Agent, agentwire.ResultAcknowledgement{ID: job.Request.ID, Disposition: "Stored"}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.ReserveLease(ctx, job, now); err == nil {
		t.Fatal("a delivered request could be executed again after restart")
	}
	if pending, err := store.Pending(ctx, job.Agent, 8); err != nil || len(pending) != 0 {
		t.Fatalf("replay left a reservation: %+v %v", pending, err)
	}
}

func TestOfflineSchedulerAndOutboxRecovery(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	grant := fixture(now)
	path := filepath.Join(t.TempDir(), "state.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, grant, now); err != nil {
		t.Fatal(err)
	}
	work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now)
	if err != nil || work == nil {
		t.Fatalf("no local schedule: %v", err)
	}
	if err := store.Finish(ctx, *work, verified(work.ID), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now.Add(time.Second)); err != nil || work != nil {
		t.Fatalf("duplicate dispatch: %v", err)
	}
	renewal := grant
	renewal.Grant, renewal.Issued, renewal.Until = uuid.NewString(), now.Add(2*time.Second).UnixMilli(), now.Add(62*time.Second).UnixMilli()
	renewal.Unchanged, renewal.Checks = true, nil
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, renewal, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, grant, now.Add(3*time.Second)); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("replayed configuration accepted: %v", err)
	}
	store.Close()
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.Pending(ctx, grant.Agent, 8)
	if err != nil || len(pending) != 1 || pending[0].Report.ID != work.ID || pending[0].Grant != grant.Grant || pending[0].Started != now.UnixMilli() {
		t.Fatalf("outbox did not preserve the initial observation: %+v %v", pending, err)
	}
	other, err := store.Pending(ctx, uuid.NewString(), 8)
	if err != nil || len(other) != 0 {
		t.Fatal("outbox crossed the Agent identity boundary")
	}
	if _, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now.Add(10*time.Second)); err != nil {
		t.Fatalf("renewed lease unavailable offline: %v", err)
	}
	if expired, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now.Add(63*time.Second)); err != nil || expired != nil {
		t.Fatalf("expired authorization allowed execution: %v", err)
	}
	if err := store.Acknowledge(ctx, grant.Agent, agentwire.ResultAcknowledgement{ID: work.ID, Disposition: "Stored"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	status, err := store.Status(ctx, grant.Agent)
	if err != nil || status.Pending != 0 || status.DataGaps != 1 || status.LastDelivery == 0 {
		t.Fatalf("acknowledgement or interrupted execution was lost: %+v %v", status, err)
	}
}

func TestConfigurationReplacementAndScopeAreAtomic(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	grant := fixture(now)
	store, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, grant, now); err != nil {
		t.Fatal(err)
	}
	corrupt := grant
	corrupt.Grant, corrupt.Issued = uuid.NewString(), now.Add(time.Second).UnixMilli()
	corrupt.Checks = nil
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, corrupt, now.Add(time.Second)); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("corrupt schedule accepted: %v", err)
	}
	empty := corrupt
	empty.Checks = []agentwire.ScheduledCheck{}
	empty.Revision = empty.Digest()
	if err := store.Apply(ctx, grant.Agent, strings.Repeat("b", 64), empty, now.Add(time.Second)); !errors.Is(err, ErrInvalidSchedule) {
		t.Fatalf("wrong local ceiling accepted: %v", err)
	}
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, empty, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now.Add(2*time.Second)); err != nil || work != nil {
		t.Fatalf("removed monitor remained scheduled: %v", err)
	}
}

func TestScheduleHonorsPreviousDueTimeAndStopsWhenOutboxIsFull(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	grant := fixture(now)
	due := now.Add(30 * time.Second)
	grant.Checks[0].FirstDue = due.UnixMilli()
	grant.Revision = grant.Digest()
	store, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Apply(ctx, grant.Agent, grant.LocalPolicy, grant, now); err != nil {
		t.Fatal(err)
	}
	if work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, now); err != nil || work != nil {
		t.Fatalf("schedule ignored the due time retained from Core: %+v %v", work, err)
	}
	job := agentwire.Job{Agent: grant.Agent, Issued: now, Request: health.LocalRequest{Deadline: due}}
	for range maxPending {
		job.Request.ID = uuid.NewString()
		if err := store.ReserveLease(ctx, job, now); err != nil {
			t.Fatal(err)
		}
	}
	if work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, due); !errors.Is(err, ErrOutboxFull) || work != nil {
		t.Fatalf("execution proceeded without a result reservation: %+v %v", work, err)
	}
	status, err := store.Status(ctx, grant.Agent)
	if err != nil || !status.StorageError || status.Pending != maxPending || status.Oldest != now.UnixMilli() {
		t.Fatalf("outbox pressure was not surfaced: %+v %v", status, err)
	}
	if err := store.Acknowledge(ctx, grant.Agent, agentwire.ResultAcknowledgement{ID: job.Request.ID, Disposition: "Rejected"}, due); err != nil {
		t.Fatal(err)
	}
	if work, err := store.Claim(ctx, grant.Agent, grant.LocalPolicy, due); err != nil || work == nil {
		t.Fatalf("scheduler did not recover after storage became available: %+v %v", work, err)
	}
}
