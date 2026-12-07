package storage

import (
	"context"
	"database/sql"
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
	d := newTestDatabase(t)
	defer d.Close()
	agentLeaseContract(t, d)
}
func TestAgentLeasePostgres(t *testing.T) {
	agentLeaseContract(t, postgresContractDB(t, context.Background()))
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
			if a, err := d.Agent(ctx, id); err != nil || a.Name != "Original name" {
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

func agentLeaseContract(t *testing.T, d *Database) {
	ctx := context.Background()
	owner := AdminActor{Name: "fixture"}
	check := createTestHealthCheck(t, ctx, d)
	if _, err := d.Exec(ctx, "UPDATE service_instances SET address=?,port=? WHERE id=?", "10.19.0.19", 443, check.InstanceId); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, "UPDATE health_checks SET type=?,metadata=?,timeout_seconds=5,interval_seconds=60 WHERE id=?", health.ParseProviderType("tls").String(), `{"verificationObjective":"SecureConnectivity"}`, check.Id); err != nil {
		t.Fatal(err)
	}
	repo := NewHealthRepository(d)
	tgt, e := repo.GetHealthCheckTarget(ctx, check.Id)
	if e != nil {
		t.Fatal(e)
	}
	c := AgentCheck{Definition: health.LocalDefinition{ID: check.Id, Environment: tgt.EnvironmentID, Service: tgt.ServiceID, Host: "10.19.0.19", Port: 443, Protocol: "tls", Objective: health.SecureObjective}, Timeout: 5, Interval: 60, Central: "1"}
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
	if e = d.SetAssignment(ctx, owner, a.ID, check.Id, b.Configuration, ""); e != nil {
		t.Fatal(e)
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
	if e := d.DeleteAgent(ctx, owner, replacement.ID, "", false); !errors.Is(e, ErrAdminConflict) {
		t.Fatalf("stale deletion should conflict: %v", e)
	}
	if e := d.DeleteAgent(ctx, owner, replacement.ID, check.Id, false); !errors.Is(e, ErrAdminInvalid) {
		t.Fatalf("deletion should require assignment acknowledgement: %v", e)
	}
	if e := d.DeleteAgent(ctx, owner, replacement.ID, check.Id, true); e != nil {
		t.Fatal(e)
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
	if runs, e := d.AgentResults(ctx, replacement.ID); e != nil || len(runs) != 1 || runs[0].State != "Cancelled" {
		t.Fatal("deletion lost execution history", e)
	}
	var auditCount int
	if e := d.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action='AgentDeleted' AND resource_id=?", replacement.ID).Scan(&auditCount); e != nil || auditCount != 1 {
		t.Fatal("missing deletion audit", e)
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
	if _, e := d.Exec(ctx, "UPDATE monitoring_agent_jobs SET deadline=0 WHERE id=?", job.Request.ID); e != nil {
		t.Fatal(e)
	}
	if e := d.SetAssignment(ctx, owner, other.ID, check.Id, b.Configuration, ""); e != nil {
		t.Fatal("replacement assignment failed", e)
	}
	if missing, e := d.CheckRequiresAgentReassignment(ctx, check.Id); e != nil || missing {
		t.Fatal("replacement did not clear reassignment requirement", e)
	}
}
