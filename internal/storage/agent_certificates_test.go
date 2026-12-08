package storage

import (
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/google/uuid"
)

func TestAgentCertificateStorageSQLite(t *testing.T) {
	db, err := NewDatabase(t.Context(), t.TempDir()+"/upgrade.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agentCertificateStorageContract(t, db)
}

func TestAgentCertificateStoragePostgres(t *testing.T) {
	agentCertificateStorageContract(t, openPostgresContractDB(t, t.Context()))
}

func agentCertificateStorageContract(t *testing.T, db *Database) {
	t.Helper()
	ctx := t.Context()
	if err := runMigrationsBefore(ctx, db, "037_agent_certificates.sql"); err != nil {
		t.Fatal(err)
	}
	env, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "agent-lab", Name: "Agent lab"})
	if err != nil {
		t.Fatal(err)
	}
	actor := AdminActor{Name: "fixture"}
	old := uuid.NewString()
	if _, err = db.Exec(ctx, "INSERT INTO monitoring_agents(id,name,environment_id,enrollment_expires,registered,identity_hash) VALUES(?,?,?,0,?,?)", old, "Previous agent", env.Id, time.Now().Unix(), "previous-machine-verifier"); err != nil {
		t.Fatal(err)
	}
	if err = RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.Agent(ctx, old)
	if err != nil || legacy.IdentityMode != agentwire.Legacy || legacy.Enrollment != "Consumed" {
		t.Fatal("upgrade changed legacy identity", err)
	}
	now := time.Now().Unix()
	if err = db.AgentToken(ctx, "previous-machine-verifier", "legacy-access-verifier", now+90); err != nil {
		t.Fatal(err)
	}
	if _, err = db.AgentSession(ctx, "legacy-access-verifier", 1); err != nil {
		t.Fatal(err)
	}
	if err = db.CreateAgentCA(ctx, actor, "public material", "encrypted fixture"); err != nil {
		t.Fatal(err)
	}
	if err = db.CreateAgentCA(ctx, actor, "would replace", "alternate"); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("CA replacement accepted", err)
	}
	id := uuid.NewString()
	if err = db.InviteAgentMode(ctx, actor, id, "Managed agent", env.Id, "fixture-verifier", now+90, agentwire.Managed); err != nil {
		t.Fatal(err)
	}
	metadata := agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}
	cert := AgentCertificate{PEM: "public fixture", Fingerprint: "first", Expires: now + 1800, RenewalAt: now - 1}
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, e := db.EnrollManagedAgent(ctx, actor, id, "fixture-verifier", metadata, cert, now)
			outcomes <- e
		})
	}
	wg.Wait()
	close(outcomes)
	applied := 0
	for e := range outcomes {
		if e == nil {
			applied++
		} else if !errors.Is(e, sql.ErrNoRows) {
			t.Fatal(e)
		}
	}
	if applied != 1 {
		t.Fatalf("got %d enrollment winners", applied)
	}
	if err = db.AgentCertificateToken(ctx, id, cert.Fingerprint, "original-access", now+90, now); err != nil {
		t.Fatal(err)
	}
	candidate := AgentCertificate{PEM: "other fixture", Fingerprint: "replacement", Expires: now + 3600, RenewalAt: now + 2000}
	if err = db.StageAgentCertificate(ctx, actor, id, cert.Fingerprint, candidate, now+300, now); err != nil {
		t.Fatal(err)
	}
	if err = db.AgentCertificateToken(ctx, id, candidate.Fingerprint, "candidate-access", now+90, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("staged key accessed runtime", err)
	}
	if err = db.ActivateAgentCertificate(ctx, actor, id, candidate.Fingerprint, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.AgentSessionForCertificate(ctx, "original-access", 1, cert.Fingerprint); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("old session survived activation", err)
	}
	if err = db.AgentCertificateToken(ctx, id, candidate.Fingerprint, "candidate-access", now+90, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.AgentSession(ctx, "candidate-access", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("certificate session accepted without certificate", err)
	}
	if err = db.SetAgentStatus(ctx, actor, id, "Revoked"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.AgentSessionForCertificate(ctx, "candidate-access", 1, candidate.Fingerprint); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("revoked session accepted", err)
	}

	external := uuid.NewString()
	if err = db.RegisterExternalAgent(ctx, actor, external, "External agent", env.Id, AgentCertificate{PEM: "first external", Fingerprint: "first-external", Expires: now + 90}, now); err != nil {
		t.Fatal(err)
	}
	if err = db.ReplaceExternalAgentCertificate(ctx, actor, external, AgentCertificate{PEM: "second external", Fingerprint: "second-external", Expires: now + 100}, now, false); err != nil {
		t.Fatal(err)
	}
	if err = db.RegisterExternalAgent(ctx, actor, uuid.NewString(), "Retired cert", env.Id, AgentCertificate{PEM: "first external", Fingerprint: "first-external", Expires: now + 90}, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("retired external certificate accepted", err)
	}
	if err = db.DeleteAgent(ctx, actor, external, ""); err != nil {
		t.Fatal(err)
	}
	if err = db.AgentCertificateToken(ctx, external, "second-external", "denied", now+90, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("deleted certificate authenticated", err)
	}
	if err = db.ReplaceExternalAgentCertificate(ctx, actor, external, AgentCertificate{PEM: "new certificate", Fingerprint: "third-external", Expires: now + 90}, now, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("certificate replacement revived a deleted agent", err)
	}
	if err = db.RegisterExternalAgent(ctx, actor, uuid.NewString(), "Reuse deleted credential", env.Id, AgentCertificate{PEM: "second external", Fingerprint: "second-external", Expires: now + 100}, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("deleted certificate registered a new agent", err)
	}
}
