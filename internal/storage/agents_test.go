package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

func TestAgentLeaseSQLite(t *testing.T) {
	for _, name := range []string{"registered", "direct"} {
		t.Run(name, func(t *testing.T) {
			db := newTestDatabase(t)
			defer db.Close()
			agentLeaseContract(t, db, name == "direct")
		})
	}
}
func TestAgentLeasePostgres(t *testing.T) {
	t.Run("registered", func(t *testing.T) { agentLeaseContract(t, postgresContractDB(t, t.Context()), false) })
	t.Run("direct", func(t *testing.T) { agentLeaseContract(t, postgresContractDB(t, t.Context()), true) })
}

func TestAgentDisplayNameUpgrade(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var d *Database
			if provider == "postgres" {
				d = openPostgresContractDB(t, ctx)
			} else {
				var err error
				d, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "agents.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { d.Close() })
			}
			if err := runMigrationsBefore(ctx, d, "040_agent_display_name.sql"); err != nil {
				t.Fatal(err)
			}
			env, err := NewEnvironmentRepository(d).Create(ctx, &v1.CreateEnvironmentRequest{Key: "test", Name: "Test"})
			if err != nil {
				t.Fatal(err)
			}
			id, verifier := uuid.NewString(), uuid.NewString()
			if _, err := d.Exec(ctx, "INSERT INTO monitoring_agents(id,name,environment_id,registered,identity_hash,enrollment_expires) VALUES(?,?,?,?,?,0)", id, "Original name", env.Id, 100, verifier); err != nil {
				t.Fatal(err)
			}
			if err := d.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			if a, err := d.Agent(ctx, id); err != nil || a.Name != "Original name" || len(a.Environments) != 1 || a.Environments[0] != env.Id {
				t.Fatal("migration changed existing name", err)
			}
			if err := d.RenameAgent(ctx, AdminActor{Name: "fixture"}, id, "New display name"); err != nil {
				t.Fatal(err)
			}
			if a, err := d.Agent(ctx, id); err != nil || a.Name != "New display name" {
				t.Fatal("updated display name missing", err)
			}
			if err := d.AgentToken(ctx, verifier, uuid.NewString(), time.Now().Add(time.Minute).Unix()); err != nil {
				t.Fatal("upgrade failed to preserve existing credential", err)
			}
		})
	}
}

func agentLeaseContract(t *testing.T, d *Database, direct bool) {
	ctx := context.Background()
	owner := AdminActor{Name: "fixture"}
	repo := NewHealthRepository(d)
	var check *v1.HealthCheck
	if direct {
		env, err := NewEnvironmentRepository(d).Create(ctx, &v1.CreateEnvironmentRequest{Key: "test", Name: "Test"})
		if err != nil {
			t.Fatal(err)
		}
		check, err = repo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
			DirectTarget: &v1.DirectHealthTarget{EnvironmentId: env.Id, Address: "10.19.0.19", Port: 443},
			Name:         "direct TLS", Enabled: true, Type: health.ParseProviderType("tls"), TimeoutSeconds: 5, IntervalSeconds: 60,
			Metadata: map[string]string{"operation": "check-certificate"},
		})
		if err != nil {
			t.Fatal(err)
		}
	} else {
		check = createTestHealthCheck(t, ctx, d)
		if _, err := d.Exec(ctx, "UPDATE service_instances SET address=?,port=? WHERE id=?", "10.19.0.19", 443, check.InstanceId); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, "UPDATE health_checks SET type=?,metadata=?,timeout_seconds=5,interval_seconds=60 WHERE id=?", health.ParseProviderType("tls").String(), `{"operation":"check-certificate"}`, check.Id); err != nil {
			t.Fatal(err)
		}
	}
	tgt, e := repo.GetHealthCheckTarget(ctx, check.Id)
	if e != nil {
		t.Fatal(e)
	}
	c := AgentCheck{Definition: health.LocalDefinition{ID: check.Id, Environment: tgt.EnvironmentID, Service: tgt.ServiceID, Host: "10.19.0.19", Port: 443, Protocol: "tls", Objective: health.LocalTLSVerification}, Timeout: 5, Interval: 60, Central: "1"}
	b := agentwire.Beat{LocalRevisions: health.LocalRevisions{Configuration: c.Definition.Revision(), Policy: strings.Repeat("a", 64)}, Executor: uuid.NewString(), Check: check.Id, Version: agentwire.Version, Readiness: "Ready", Timeout: 5}
	newAgent := func() (AgentView, string) {
		id := uuid.NewString()
		hash := uuid.NewString()
		identity := uuid.NewString()
		access := uuid.NewString()
		if e := d.InviteAgent(ctx, owner, id, "Fixture", tgt.EnvironmentID, hash, time.Now().Unix()+900); e != nil {
			t.Fatal(e)
		}
		if _, e := d.EnrollAgent(ctx, hash, identity, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}); e != nil {
			t.Fatal(e)
		}
		if e := d.AgentToken(ctx, identity, access, time.Now().Unix()-1); e != nil {
			t.Fatal(e)
		}
		if _, e := d.AgentSession(ctx, access, 1); !errors.Is(e, sql.ErrNoRows) {
			t.Fatal("expired credential accepted", e)
		}
		if e := d.AgentToken(ctx, identity, access, time.Now().Unix()+120); e != nil {
			t.Fatal(e)
		}
		if e := d.AgentHeartbeat(ctx, id, access, b); e != nil {
			t.Fatal(e)
		}
		a, e := d.Agent(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		return a, access
	}
	a, key := newAgent()
	other, otherKey := newAgent()
	otherEnv, err := NewEnvironmentRepository(d).Create(ctx, &v1.CreateEnvironmentRequest{Key: "another", Name: "Another"})
	if err != nil {
		t.Fatal(err)
	}
	shared := []string{tgt.EnvironmentID, otherEnv.Id}
	if err = d.EditAgent(ctx, owner, a.ID, "Shared fixture", shared, []string{tgt.EnvironmentID}); err != nil {
		t.Fatal(err)
	}
	for _, env := range shared {
		rows, err := d.Agents(ctx, "", "Shared fixture", env, 10, 0)
		if err != nil || len(rows) != 1 || rows[0].ID != a.ID || len(rows[0].Environments) != 2 {
			t.Fatal("shared inventory", err)
		}
		if _, err = d.Agent(WithEnvironmentAccess(ctx, []string{env}), a.ID); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("partial grant disclosed shared agent", err)
		}
	}
	if err = d.EditAgent(ctx, owner, a.ID, "Shared fixture", []string{otherEnv.Id}, []string{tgt.EnvironmentID}); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale edit", err)
	}
	if err = d.EditAgent(ctx, owner, a.ID, "Shared fixture", []string{otherEnv.Id}, shared); err != nil {
		t.Fatal(err)
	}
	if err = d.AgentHeartbeat(ctx, a.ID, key, b); err != nil {
		t.Fatal(err)
	}
	if v, e := d.Agent(ctx, a.ID); e != nil || v.LocalCheck != "" || v.Readiness != "Restricted" {
		t.Fatal("heartbeat exposed a removed environment", e)
	}
	if err = d.SetAssignment(ctx, owner, a.ID, check.Id, b.Configuration, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("removed environment authorized", err)
	}
	if err = d.EditAgent(ctx, owner, a.ID, "Shared fixture", shared, []string{otherEnv.Id}); err != nil {
		t.Fatal(err)
	}
	if err = d.AgentHeartbeat(ctx, a.ID, key, b); err != nil {
		t.Fatal(err)
	}
	if e = d.SetAssignment(ctx, owner, a.ID, check.Id, b.Configuration, ""); e != nil {
		t.Fatal(e)
	}
	if err = d.EditAgent(ctx, owner, a.ID, "Shared fixture", []string{otherEnv.Id}, shared); !errors.Is(err, ErrAgentAssigned) {
		t.Fatal("removed assigned environment", err)
	}
	a.Check = check.Id
	wrong := WithEnvironmentAccess(ctx, []string{uuid.NewString()})
	if _, e = d.Agent(wrong, a.ID); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross-environment detail visible")
	}
	if e = d.SetAssignment(ctx, owner, a.ID, "", "", "stale"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("stale assignment accepted")
	}
	jobs := make(chan *agentwire.Job, 2)
	c.grantExpiresAt = time.Now().Add(-time.Second)
	if job, err := d.LeaseAgent(ctx, a, key, c); !errors.Is(err, ErrAgentPolicy) || job != nil {
		t.Fatal("issued expired authorization", err)
	}
	c.grantExpiresAt = time.Now().Add(4 * time.Second)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			j, e := d.LeaseAgent(ctx, a, key, c)
			if e != nil {
				t.Error(e)
			}
			if j != nil {
				jobs <- j
			}
		})
	}
	wg.Wait()
	close(jobs)
	if len(jobs) != 1 {
		t.Fatalf("lease winners: %d", len(jobs))
	}
	job := <-jobs
	if !job.Request.Deadline.Equal(c.grantExpiresAt) {
		t.Fatal("agent lease outlasted the central grant")
	}
	c.grantExpiresAt = time.Time{}
	report := agentwire.Report{ID: job.Request.ID, Outcome: "Passed", Reachability: "Reachable", Level: "TLS", Code: "Verified", Capabilities: []string{"TCP", "TLS"}, TLS: "Passed", Operational: "Unknown", Protocol: "Unknown"}
	if e = d.CompleteAgent(ctx, other, otherKey, c, report); e == nil {
		t.Fatal("cross-agent result accepted")
	}
	changed := c
	changed.Definition.Port++
	if e = d.CompleteAgent(ctx, a, key, changed, report); e == nil {
		t.Fatal("changed target accepted")
	}
	changed = c
	changed.Central = "2"
	if e = d.CompleteAgent(ctx, a, key, changed, report); e == nil {
		t.Fatal("changed policy accepted")
	}
	if _, e = d.Exec(ctx, "UPDATE monitoring_agent_jobs SET deadline=0 WHERE id=?", job.Request.ID); e != nil {
		t.Fatal(e)
	}
	if e = d.CompleteAgent(ctx, a, key, c, report); e == nil {
		t.Fatal("expired lease accepted")
	}
	history, e := d.AgentResults(ctx, a.ID)
	if e != nil || len(history) != 1 || history[0].State != "Expired" {
		t.Fatal("expired history", e)
	}
	requestExecutionContract(t, d, owner, a, key, other, otherKey, c)
	if e = d.SetAgentStatus(ctx, owner, a.ID, "Disabled"); e != nil {
		t.Fatal(e)
	}
	if _, e = d.AgentSession(ctx, key, 2); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("disabled identity accepted")
	}
	active, e := repo.ListDueHealthCheckTargets(ctx, 50)
	if e != nil {
		t.Fatal(e)
	}
	for _, tgt := range active {
		if tgt.Check.Id == check.Id {
			t.Fatal("disabled agent check fell back to Core")
		}
	}
	if e = d.SetAssignment(ctx, owner, a.ID, "", "", check.Id); e != nil {
		t.Fatal(e)
	}
	if id, e := d.CheckAgent(ctx, check.Id); e != nil || id != "" {
		t.Fatal("explicit unassignment failed")
	}
	replacement, replacementKey := newAgent()
	if e := d.SetAssignment(ctx, owner, replacement.ID, check.Id, b.Configuration, ""); e != nil {
		t.Fatal(e)
	}
	replacement.Check = check.Id
	job, e = d.LeaseAgent(ctx, replacement, replacementKey, c)
	if e != nil || job == nil {
		t.Fatal("missing lease for deletion fixture", e)
	}
	if err := d.DeleteAgent(wrong, owner, replacement.ID, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("out-of-scope deletion disclosed the assignment", err)
	}
	for _, observed := range []string{"", check.Id} {
		if err := d.DeleteAgent(ctx, owner, replacement.ID, observed); !errors.Is(err, ErrAgentAssigned) {
			t.Fatal("assigned deletion did not conflict", err)
		}
	}
	if _, claimed, err := repo.ClaimHealthCheck(ctx, tgt.Check, false); err != nil || claimed {
		t.Fatal("blocked deletion changed execution ownership", err)
	}
	report.ID = job.Request.ID
	if err := d.CompleteAgent(ctx, replacement, replacementKey, c, report); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAssignment(ctx, owner, replacement.ID, "", "", check.Id); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteAgent(ctx, owner, replacement.ID, check.Id); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale deletion precondition", err)
	}
	if err := d.DeleteAgent(ctx, owner, replacement.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAssignment(ctx, owner, replacement.ID, check.Id, b.Configuration, ""); err == nil {
		t.Fatal("assigned a deleted agent")
	}
	if _, err := d.QueueAgentExecution(ctx, owner, replacement, c, "obsolete", ""); err == nil {
		t.Fatal("queued work for a deleted agent")
	}
	if _, e := d.AgentSession(ctx, replacementKey, 1); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("deleted session accepted", e)
	}
	if j, e := d.LeaseAgent(ctx, replacement, replacementKey, c); j != nil {
		t.Fatal("deleted agent received new work", e)
	}
	report.ID = job.Request.ID
	if e := d.CompleteAgent(ctx, replacement, replacementKey, c, report); e == nil {
		t.Fatal("deleted agent submitted an execution result")
	}
	if runs, e := d.AgentResults(ctx, replacement.ID); e != nil || len(runs) != 1 || runs[0].State != "Completed" || runs[0].Report == nil || runs[0].Report.ID != job.Request.ID {
		t.Fatal("deletion lost execution history", e)
	}
	var auditCount int
	if e := d.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action='AgentDeleted' AND resource_id=?", replacement.ID).Scan(&auditCount); e != nil || auditCount != 1 {
		t.Fatal("missing deletion audit", e)
	}
	if err := d.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action='AgentJobCompleted' AND resource_id=?", job.Request.ID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatal("deletion lost the existing execution audit", err)
	}
	// Upgrades must also preserve reservations written by older versions.
	if _, err := d.Exec(ctx, "UPDATE monitoring_agents SET status='Deleted' WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "UPDATE health_checks SET execution_agent_id=? WHERE id=?", a.ID, check.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled',finished=NULL,deadline=? WHERE agent_id=?", time.Now().Add(time.Minute).UnixMilli(), a.ID); err != nil {
		t.Fatal(err)
	}
	if missing, e := d.CheckRequiresAgentReassignment(ctx, check.Id); e != nil || !missing {
		t.Fatal("missing reassignment requirement", e)
	}
	if _, claimed, e := repo.ClaimHealthCheck(ctx, tgt.Check, false); e != nil || claimed {
		t.Fatal("deletion allowed Core fallback", e)
	}
	if e := d.SetAssignment(ctx, owner, other.ID, check.Id, b.Configuration, ""); !errors.Is(e, ErrAdminConflict) {
		t.Fatalf("assignment must wait for cancelled lease: %v", e)
	}
	if _, e := d.Exec(ctx, "UPDATE monitoring_agent_jobs SET deadline=0 WHERE agent_id=?", a.ID); e != nil {
		t.Fatal(e)
	}
	if e := d.SetAssignment(ctx, owner, other.ID, check.Id, b.Configuration, ""); e != nil {
		t.Fatal("replacement assignment failed", e)
	}
	if missing, e := d.CheckRequiresAgentReassignment(ctx, check.Id); e != nil || missing {
		t.Fatal("replacement did not clear reassignment requirement", e)
	}
	if _, err := d.SaveNetworkRule(ctx, owner, "", health.NetworkRule{Name: "Scheduled fixture", Enabled: true,
		Action: "Allow", Source: "Agent", Protocol: "tls", Ports: "443", DestinationType: "IP", Destination: "10.19.0.19",
		EnvironmentID: tgt.EnvironmentID, ServiceID: "*"}, false); err != nil {
		t.Fatal(err)
	}
	executor := health.NewPolicyExecutor(health.TargetPolicy{Provider: d, Networks: []string{"10.19.0.19/32"}, Ports: []int{443}})
	grant, err := d.SynchronizeAgentSchedule(ctx, executor, other, otherKey, agentwire.ScheduleRequest{}, time.Minute)
	if err != nil || len(grant.Checks) != 1 || grant.Checks[0].ID != check.Id {
		t.Fatalf("assigned check was unavailable to the autonomous scheduler: %+v %v", grant, err)
	}
	report.ID = uuid.NewString()
	evidence := agentwire.ScheduledResult{Grant: grant.Grant, Check: check.Id, Revision: grant.Checks[0].Revision,
		Started: grant.Issued, Finished: grant.Issued + 1, Report: report}
	foreign, foreignKey := newAgent()
	if ack, err := d.IngestScheduledResult(ctx, foreign, foreignKey, evidence); err != nil || ack.Disposition != "Rejected" {
		t.Fatalf("different identity used the schedule grant: %+v %v", ack, err)
	}
	for range 2 {
		if ack, err := d.IngestScheduledResult(ctx, other, otherKey, evidence); err != nil || ack.Disposition != "Stored" {
			t.Fatalf("scheduled evidence was not durably acknowledged: %+v %v", ack, err)
		}
	}
	var imported int
	if err := d.QueryRow(ctx, "SELECT COUNT(*) FROM health_results WHERE health_check_id=? AND id=?", check.Id, report.ID).Scan(&imported); err != nil || imported != 1 {
		t.Fatalf("scheduled result was not written exactly once: %d %v", imported, err)
	}
}

func requestExecutionContract(t *testing.T, d *Database, actor AdminActor, a AgentView, access string, other AgentView, otherAccess string, c AgentCheck) {
	t.Helper()
	ctx := t.Context()
	var revision string
	if err := d.QueryRow(ctx, "SELECT updated_at FROM health_checks WHERE id=?", c.savedID()).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	grant := agentwire.Schedule{Schema: agentwire.ScheduleSchema, Agent: a.ID, Grant: uuid.NewString(), LocalPolicy: a.Policy, Issued: now.UnixMilli(),
		Until: now.Add(time.Minute).UnixMilli(), Runtime: &agentwire.RuntimeSettings{RequestPollSeconds: 15},
		Checks: []agentwire.ScheduledCheck{{ID: c.savedID(), Revision: revision, Policy: c.Central, Definition: c.Definition,
			Interval: c.Interval, Timeout: c.Timeout}}}
	grant.Revision = grant.Digest()
	checks, err := json.Marshal(grant.Checks)
	if err != nil {
		t.Fatal(err)
	}
	status, err := json.Marshal(agentwire.ScheduleStatus{ScheduleRequest: agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema}, Desired: grant.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "UPDATE monitoring_agents SET autonomous=TRUE,sync_status=? WHERE id=?", string(status), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "INSERT INTO monitoring_agent_schedule_snapshots(agent_id,revision,local_policy,checks_json,request_poll_seconds) VALUES(?,?,?,?,?)",
		a.ID, grant.Revision, a.Policy, string(checks), grant.Runtime.RequestPollSeconds); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "INSERT INTO monitoring_agent_schedule_grants(id,agent_id,revision,issued,expires) VALUES(?,?,?,?,?)",
		grant.Grant, a.ID, grant.Revision, grant.Issued, grant.Until); err != nil {
		t.Fatal(err)
	}
	ack := agentwire.ScheduleAcknowledgement{Grant: grant.Grant, Revision: grant.Revision}
	if err := d.AcknowledgeAgentSchedule(ctx, other.ID, otherAccess, ack); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("cross-Agent acknowledgment accepted", err)
	}
	rejected := ack
	rejected.Error = "AgentConfigurationOutsideDeploymentPolicy"
	if err := d.AcknowledgeAgentSchedule(ctx, a.ID, access, rejected); err != nil {
		t.Fatal(err)
	}
	if view, err := d.Agent(ctx, a.ID); err != nil || view.Synchronization == nil ||
		view.Synchronization.State != "Failed" || view.Synchronization.Applied != "" {
		t.Fatalf("failed configuration was recorded as applied: %+v %v", view.Synchronization, err)
	}
	if _, err := d.QueueAgentExecution(ctx, actor, a, c, revision, ""); !errors.Is(err, ErrMonitorNotSynchronized) {
		t.Fatal("request queued before acknowledgment", err)
	}
	if err := d.AcknowledgeAgentSchedule(ctx, a.ID, access, ack); err != nil {
		t.Fatal(err)
	}
	if err := d.AcknowledgeAgentSchedule(ctx, a.ID, access, ack); err != nil {
		t.Fatal("duplicate acknowledgment did not return success", err)
	}
	if monitors, err := d.AgentMonitorSynchronization(ctx, a.ID); err != nil || len(monitors) != 1 || monitors[0].Status != "Synchronized" {
		t.Fatalf("the monitor did not reflect the acknowledgment: %+v %v", monitors, err)
	}
	if catalog, err := NewHealthRepository(d).QueryHealthChecks(ctx, HealthChecksQuery{CheckID: c.savedID()}); err != nil ||
		len(catalog.Items) != 1 || catalog.Items[0].Synchronization != "Synchronized" {
		t.Fatalf("the health catalog did not reflect the acknowledgment: %+v %v", catalog, err)
	}
	if _, err := d.QueueAgentExecution(ctx, actor, a, c, "obsolete", ""); !errors.Is(err, ErrMonitorNotSynchronized) {
		t.Fatal("obsolete monitor revision accepted", err)
	}
	id, err := d.QueueAgentExecution(ctx, actor, a, c, revision, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	wrong := WithEnvironmentAccess(ctx, []string{uuid.NewString()})
	if rows, err := d.ExecutionRequests(wrong, ExecutionRequestFilter{ID: id, Limit: 1}); err != nil || len(rows) != 0 {
		t.Fatal("cross-environment request visible", err)
	}
	if err := d.AcquireAgentPoll(ctx, a.ID, access, false); err != nil {
		t.Fatal(err)
	}
	if err := d.AcquireAgentPoll(ctx, a.ID, access, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("per-agent polling floor was bypassed", err)
	}
	leases := make(chan *agentwire.Job, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			job, err := d.LeaseAgent(ctx, a, access, c)
			if err != nil {
				t.Error(err)
			}
			if job != nil {
				leases <- job
			}
		})
	}
	wg.Wait()
	close(leases)
	if len(leases) != 1 {
		t.Fatalf("expected exactly one claim, got %d", len(leases))
	}
	job := <-leases
	if job.Request.ID != id || job.MonitorRevision != revision {
		t.Fatalf("claim lost the saved revision: %+v", job)
	}
	if err := d.CancelExecutionRequest(ctx, actor, id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("claimed request reported as cancelled", err)
	}
	if err := d.StartExecutionRequest(ctx, other.ID, otherAccess, id); !errors.Is(err, ErrMonitorNotSynchronized) {
		t.Fatal("wrong Agent started the request", err)
	}
	if err := d.DeclineExecutionRequest(ctx, a.ID, access, id, "AgentResultStorageUnavailable"); err != nil {
		t.Fatal(err)
	}
	if rows, err := d.ExecutionRequests(ctx, ExecutionRequestFilter{ID: id, Limit: 1}); err != nil || len(rows) != 1 || rows[0].Status != "Failed" || rows[0].Result != nil {
		t.Fatalf("unexpected storage rejection result: %+v %v", rows, err)
	}
	if counts, err := d.ExecutionRequestCounts(ctx, ExecutionRequestFilter{Agent: a.ID}); err != nil || counts["Failed"] != 1 {
		t.Fatalf("queue counts do not match the stored request: %+v %v", counts, err)
	}
}

func TestAgentMonitorDispatchMigration(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var d *Database
			if provider == "postgres" {
				d = openPostgresContractDB(t, ctx)
			} else {
				var err error
				d, err = NewDatabase(ctx, filepath.Join(t.TempDir(), "dispatch.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { d.Close() })
			}
			if err := runMigrationsBefore(ctx, d, "056_agent_monitor_dispatch.sql"); err != nil {
				t.Fatal(err)
			}
			env, err := NewEnvironmentRepository(d).Create(ctx, &v1.CreateEnvironmentRequest{Key: "agent-fixture", Name: "Agent Fixture"})
			if err != nil {
				t.Fatal(err)
			}
			monitor := uuid.NewString()
			now := time.Now().Format(time.RFC3339Nano)
			if _, err := d.Exec(ctx, `INSERT INTO health_checks(id,name,type,enabled,interval_seconds,timeout_seconds,
				failures_before_unhealthy,successes_before_healthy,created_at,updated_at,direct_environment_id,direct_address,direct_port,direct_path)
				VALUES(?,?,'HEALTH_CHECK_TYPE_TCP',TRUE,60,5,1,1,?,?,?,?,443,'')`, monitor, "fixture", now, now, env.Id, "10.21.22.23"); err != nil {
				t.Fatal(err)
			}
			id := uuid.NewString()
			if _, err := d.Exec(ctx, `INSERT INTO monitoring_agents(id,name,environment_id,registered,identity_hash,enrollment_expires,assigned_check,next_due)
				VALUES(?,?,?,100,?,0,?,456)`, id, "retained", env.Id, uuid.NewString(), monitor); err != nil {
				t.Fatal(err)
			}
			if err := d.RunMigrations(ctx); err != nil {
				t.Fatal(err)
			}
			var agent string
			var due int64
			if err := d.QueryRow(ctx, "SELECT execution_agent_id,agent_next_due FROM health_checks WHERE id=?", monitor).Scan(&agent, &due); err != nil || agent != id || due != 456 {
				t.Fatalf("migration lost the assignment or schedule: %v, %d, %v", agent, due, err)
			}
		})
	}
}
