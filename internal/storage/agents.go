package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

type AgentView struct {
	ID                string                         `json:"id"`
	Name              string                         `json:"name"`
	Environment       string                         `json:"environmentId"`
	Status            string                         `json:"administrativeStatus"`
	Enrollment        string                         `json:"enrollment"`
	Expires           int64                          `json:"enrollmentExpires"`
	Registered        int64                          `json:"registeredAt"`
	Heartbeat         int64                          `json:"lastHeartbeat"`
	Connectivity      string                         `json:"connectivity"`
	InventoryStatus   string                         `json:"inventoryStatus"`
	Readiness         string                         `json:"readiness"`
	Host              string                         `json:"hostname"`
	Arch              string                         `json:"architecture"`
	Version           string                         `json:"version"`
	Policy            string                         `json:"policyRevision"`
	Revision          string                         `json:"configurationRevision"`
	Executor          string                         `json:"executorId"`
	LocalCheck        string                         `json:"localCheck"`
	Check             string                         `json:"assignedCheck"`
	IdentityMode      string                         `json:"identityMode"`
	CertificateStatus string                         `json:"certificateStatus"`
	Certificate       *agentwire.CertificateMetadata `json:"certificate,omitempty"`
	RenewedAt         int64                          `json:"renewedAt,omitempty"`
	RenewalOutcome    string                         `json:"renewalOutcome,omitempty"`
}

const agentColumns = "id,COALESCE(display_name,name),environment_id,status,enrollment_expires,registered,heartbeat,readiness,hostname,architecture,version,policy_rev,config_rev,executor_id,local_check,COALESCE(assigned_check,''),identity_mode,certificate_pem,certificate_expires,renewed_at,invitation_result,renewal_outcome"

func scanAgent(s interface{ Scan(...any) error }) (AgentView, error) {
	var a AgentView
	var pem, invitationResult string
	var expires int64
	err := s.Scan(&a.ID, &a.Name, &a.Environment, &a.Status, &a.Expires, &a.Registered, &a.Heartbeat, &a.Readiness, &a.Host, &a.Arch, &a.Version, &a.Policy, &a.Revision, &a.Executor, &a.LocalCheck, &a.Check, &a.IdentityMode, &pem, &expires, &a.RenewedAt, &invitationResult, &a.RenewalOutcome)
	now := time.Now().Unix()
	a.classify(invitationResult, expires, now)
	a.CertificateStatus = "Unknown"
	if certs, e := agentwire.Certificates(pem, 1); e == nil {
		metadata := agentwire.Metadata(certs[0])
		a.Certificate = &metadata
	}
	switch {
	case a.IdentityMode == agentwire.Legacy:
		break
	case a.Status == "Revoked":
		a.CertificateStatus = "Revoked"
	case a.Certificate != nil && expires <= now:
		a.CertificateStatus = "Expired"
	case a.Certificate != nil && expires <= now+7*86400:
		a.CertificateStatus = "Expiring soon"
	case a.Certificate != nil:
		a.CertificateStatus = "Valid"
	case a.Enrollment == "Pending":
		a.CertificateStatus = "Pending enrollment"
	}
	return a, err
}

// Inventory buckets are exclusive. A heartbeat and execution readiness remain
// separate attributes even when they share one inventory bucket.
func (a *AgentView) classify(invitationResult string, expires, now int64) {
	a.Enrollment = "Pending"
	switch {
	case invitationResult == "EnrollmentTokenRevoked":
		a.Enrollment = "Revoked"
	case a.Registered != 0:
		a.Enrollment = "Consumed"
	case a.Status == "Revoked":
		a.Enrollment = "Revoked"
	case a.Expires <= now:
		a.Enrollment = "Expired"
	}
	a.Connectivity = "Never connected"
	if a.Heartbeat != 0 {
		a.Connectivity = "Offline"
		if a.Heartbeat > now-60 && a.Status == "Enabled" && (a.IdentityMode == agentwire.Legacy || expires > now) {
			a.Connectivity = "Online"
		}
	}
	if a.Status != "Enabled" {
		a.Readiness = "Disabled"
	} else if a.Enrollment == "Pending" {
		a.Readiness = "Pending enrollment"
	} else if a.Connectivity != "Online" {
		a.Readiness = "Restricted"
	}
	switch {
	case a.Status == "Revoked":
		a.InventoryStatus = "Revoked"
	case a.Status == "Disabled":
		a.InventoryStatus = "Disabled"
	case a.Enrollment == "Pending":
		a.InventoryStatus = "Pending"
	case a.Connectivity == "Offline":
		a.InventoryStatus = "Offline"
	case a.Readiness == "Ready":
		a.InventoryStatus = "Online"
	default:
		a.InventoryStatus = "Restricted"
	}
}

var ErrAgentPolicy = errors.New("The current network policy denies this agent destination.")

type AgentCounts struct {
	Total      int `json:"total"`
	Online     int `json:"online"`
	Offline    int `json:"offline"`
	Restricted int `json:"restricted"`
	Disabled   int `json:"disabled"`
	Pending    int `json:"pending"`
	Revoked    int `json:"revoked"`
}

func (d *Database) AgentCounts(ctx context.Context) (AgentCounts, error) {
	q, args := appendEnvironmentAccess(ctx, "SELECT status,enrollment_expires,registered,heartbeat,readiness,identity_mode,certificate_expires,invitation_result FROM monitoring_agents WHERE status<>'Deleted'", "environment_id", nil)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return AgentCounts{}, err
	}
	defer rows.Close()
	now := time.Now().Unix()
	buckets := map[string]int{}
	total := 0
	for rows.Next() {
		var a AgentView
		var expires int64
		var invitationResult string
		if err := rows.Scan(&a.Status, &a.Expires, &a.Registered, &a.Heartbeat, &a.Readiness, &a.IdentityMode, &expires, &invitationResult); err != nil {
			return AgentCounts{}, err
		}
		a.classify(invitationResult, expires, now)
		buckets[a.InventoryStatus]++
		total++
	}
	return AgentCounts{Total: total, Online: buckets["Online"], Offline: buckets["Offline"], Restricted: buckets["Restricted"],
		Disabled: buckets["Disabled"], Pending: buckets["Pending"], Revoked: buckets["Revoked"]}, rows.Err()
}
func (d *Database) Agents(ctx context.Context, check, search, env string, limit, offset int) ([]AgentView, error) {
	q, args := appendEnvironmentAccess(ctx, "SELECT "+agentColumns+" FROM monitoring_agents WHERE status<>'Deleted'", "environment_id", nil)
	if check != "" {
		q += " AND (local_check=? OR assigned_check=?)"
		args = append(args, check, check)
	}
	if search != "" {
		q += " AND LOWER(COALESCE(display_name,name)) LIKE LOWER(?)"
		args = append(args, "%"+search+"%")
	}
	if env != "" {
		q += " AND environment_id=?"
		args = append(args, env)
	}
	q += " ORDER BY CASE WHEN assigned_check IS NULL THEN 1 ELSE 0 END,COALESCE(display_name,name),id LIMIT ? OFFSET ?"
	rows, e := d.Query(ctx, q, append(args, limit, offset)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AgentView{}
	for rows.Next() {
		a, e := scanAgent(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (d *Database) Agent(ctx context.Context, id string) (AgentView, error) {
	q, args := appendEnvironmentAccess(ctx, "SELECT "+agentColumns+" FROM monitoring_agents WHERE id=? AND status<>'Deleted'", "environment_id", []any{id})
	return scanAgent(d.QueryRow(ctx, q, args...))
}

func (d *Database) CheckRequiresAgentReassignment(ctx context.Context, check string) (bool, error) {
	var required bool
	q, args := appendEnvironmentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE assigned_check=? AND status='Deleted'", "environment_id", []any{check})
	err := d.QueryRow(ctx, "SELECT EXISTS("+q+")", args...).Scan(&required)
	return required, err
}
func (d *Database) HasAssignedAgent(ctx context.Context) (bool, error) {
	q, args := appendEnvironmentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE assigned_check IS NOT NULL", "environment_id", nil)
	var found bool
	err := d.QueryRow(ctx, "SELECT EXISTS("+q+")", args...).Scan(&found)
	return found, err
}
func (d *Database) CheckAgent(ctx context.Context, check string) (string, error) {
	var id string
	e := d.QueryRow(ctx, "SELECT id FROM monitoring_agents WHERE assigned_check=?", check).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	return id, e
}
func agentChange(ctx context.Context, d *Database, actor AdminActor, action, id string, fn func(*Tx) error) error {
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	if e = adminAudit(ctx, tx, actor, action, "Agent", id, "Agent lifecycle", "Success", nil, nil); e != nil {
		return e
	}
	return tx.Commit()
}
func exactlyOne(res sql.Result, e error) error {
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n != 1 {
		return sql.ErrNoRows
	}
	return e
}
func (d *Database) InviteAgent(ctx context.Context, actor AdminActor, id, name, env, hash string, expires int64) error {
	return d.InviteAgentMode(ctx, actor, id, name, env, hash, expires, agentwire.Legacy)
}
func (d *Database) InviteAgentMode(ctx context.Context, actor AdminActor, id, name, env, hash string, expires int64, mode string) error {
	return agentChange(ctx, d, actor, "AgentEnrollmentCreated", id, func(tx *Tx) error {
		return exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agents(id,name,environment_id,enrollment_hash,enrollment_expires,identity_mode) SELECT ?,?,id,?,?,? FROM environments WHERE id=? AND enabled=TRUE AND deleted_at IS NULL", id, name, hash, expires, mode, env))
	})
}
func (d *Database) EnrollAgent(ctx context.Context, invite, identity string, in agentwire.Enrollment) (out agentwire.Identity, e error) {
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return
	}
	defer tx.Rollback()
	e = tx.QueryRowContext(ctx, "UPDATE monitoring_agents SET enrollment_receipt=enrollment_hash,invitation_result='EnrollmentTokenConsumed',enrollment_hash=NULL,registered=?,identity_hash=?,hostname=?,architecture=?,version=? WHERE enrollment_hash=? AND enrollment_expires>? AND status='Enabled' AND registered=0 AND identity_mode='Legacy'"+activeAgentEnvironment+" RETURNING id,name,environment_id", time.Now().Unix(), identity, in.Host, in.Architecture, in.Version, invite, time.Now().Unix()).Scan(&out.ID, &out.Name, &out.Environment)
	if e != nil {
		return
	}
	e = adminAudit(ctx, tx, AdminActor{Name: "agent", ID: out.ID}, "AgentEnrolled", "Agent", out.ID, "Single-use enrollment", "Success", nil, nil)
	if e == nil {
		e = tx.Commit()
	}
	return
}
func (d *Database) AgentToken(ctx context.Context, identity, access string, expires int64) error {
	return exactlyOne(d.Exec(ctx, "UPDATE monitoring_agents SET access_hash=?,access_expires=?,sequence_no=0 WHERE identity_hash=? AND identity_mode='Legacy' AND status='Enabled' AND EXISTS(SELECT 1 FROM environments WHERE id=monitoring_agents.environment_id AND enabled=TRUE AND deleted_at IS NULL)", access, expires, identity))
}
func (d *Database) AgentSession(ctx context.Context, hash string, seq int64) (AgentView, error) {
	return d.AgentSessionForCertificate(ctx, hash, seq, "")
}

func (d *Database) AgentSessionForCertificate(ctx context.Context, hash string, seq int64, fingerprint string) (AgentView, error) {
	now := time.Now().Unix()
	return scanAgent(d.QueryRow(ctx, "UPDATE monitoring_agents SET sequence_no=? WHERE access_hash=? AND sequence_no<? AND access_expires>? AND status='Enabled'"+activeAgentCertificate+activeAgentEnvironment+" RETURNING "+agentColumns, seq, hash, seq, now, fingerprint, fingerprint, now))
}
func (d *Database) AgentHeartbeat(ctx context.Context, id, access string, b agentwire.Beat) error {
	return exactlyOne(d.Exec(ctx, "UPDATE monitoring_agents SET heartbeat=?,version=?,readiness=?,policy_rev=?,config_rev=?,executor_id=?,local_check=?,local_timeout=? WHERE id=? AND access_hash=? AND status='Enabled'"+activeAgentEnvironment, time.Now().Unix(), b.Version, b.Readiness, b.Policy, b.Configuration, b.Executor, b.Check, b.Timeout, id, access))
}
func (d *Database) SetAgentStatus(ctx context.Context, actor AdminActor, id, status string) error {
	if status != "Enabled" && status != "Disabled" && status != "Revoked" {
		return ErrAdminInvalid
	}
	return agentChange(ctx, d, actor, "Agent"+status, id, func(tx *Tx) error {
		q := "UPDATE monitoring_agents SET status=?,access_hash=NULL,readiness='Restricted'"
		if status == "Revoked" {
			q += ", enrollment_receipt=COALESCE(enrollment_hash,enrollment_receipt),invitation_result=CASE WHEN enrollment_hash IS NOT NULL THEN 'EnrollmentTokenRevoked' ELSE invitation_result END, enrollment_hash=NULL,staged_fingerprint=NULL,staged_key_fingerprint=NULL,staged_pem='',staged_until=0,revoked=" + strconv.FormatInt(time.Now().Unix(), 10)
		}
		if e := exactlyOne(tx.ExecContext(ctx, q+" WHERE id=? AND status IN ('Enabled','Disabled')", status, id)); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return e
	})
}
func (d *Database) SetAssignment(ctx context.Context, actor AdminActor, id, check, rev, expected string) error {
	return agentChange(ctx, d, actor, "AgentAssignmentChanged", id, func(tx *Tx) error {
		if check != "" {
			if e := lockCheckSource(ctx, tx, check); e != nil {
				return e
			}
			// A deleted owner's reservation blocks Core until a replacement
			// assignment commits. A cancelled lease may still run until expiry.
			if _, err := tx.ExecContext(ctx, `UPDATE monitoring_agents SET assigned_check=NULL WHERE status='Deleted' AND assigned_check=?
 AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs j WHERE j.agent_id=monitoring_agents.id AND j.state='Cancelled' AND j.deadline>?)`, check, time.Now().UnixMilli()); err != nil {
				return err
			}
			var reserved bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM monitoring_agents WHERE assigned_check=? AND status='Deleted')", check).Scan(&reserved); err != nil {
				return err
			}
			if reserved {
				return ErrAdminConflict
			}
		}
		q := "UPDATE monitoring_agents SET assigned_check=?,next_due=0 WHERE id=? AND status<>'Deleted' AND COALESCE(assigned_check,'')=?"
		args := []any{nullIfEmptyAudit(check), id, expected}
		if check != "" {
			q += " AND status='Enabled' AND readiness='Ready' AND heartbeat>? AND assigned_check IS NULL AND local_check=? AND config_rev=? AND NOT EXISTS(SELECT 1 FROM health_check_leases WHERE check_id=? AND expires_at_us>?)"
			args = append(args, time.Now().Unix()-60, check, rev, check, time.Now().UnixMicro())
		}
		if check == "" {
			q += " AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state IN ('Leased','Cancelled') AND deadline>?)"
			args = append(args, id, time.Now().UnixMilli())
		}
		if e := exactlyOne(tx.ExecContext(ctx, q, args...)); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return e
	})
}

type AgentCheck struct {
	Definition        health.LocalDefinition
	Timeout, Interval int
	Central           string
}

func (d *Database) AgentCheck(ctx context.Context, e *health.Executor, env, check string) (out AgentCheck, err error) {
	t, err := readCheckTarget(ctx, d.QueryRow, check, true, true)
	if err != nil {
		return out, err
	}
	out, err = definitionForAgent(t, env, check)
	if err != nil {
		return out, err
	}
	def := out.Definition
	decision, err := e.EvaluatePolicy(ctx, health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: def.Host, Port: int32(def.Port), Protocol: def.Protocol}, EnvironmentID: env, ServiceID: t.ServiceID, Source: "Agent"})
	if err != nil || decision.Decision != "Allowed" {
		return out, ErrAgentPolicy
	}
	out.Central = decision.Version
	return out, nil
}
func definitionForAgent(t HealthCheckTarget, env, check string) (out AgentCheck, err error) {
	m := t.Check.Metadata
	if !health.AgentAddress(t.Address) || env != t.EnvironmentID || m["authenticationMode"] != "" && m["authenticationMode"] != "None" {
		return out, ErrAdminInvalid
	}
	protocol := "tcp"
	objective := health.NetworkObjective
	if t.Check.Type == health.ParseProviderType("tls") {
		protocol = "tls"
		objective = health.SecureObjective
	}
	if t.Check.TimeoutSeconds <= 0 || m["warningDays"] != "" && m["warningDays"] != "30" || m["criticalDays"] != "" && m["criticalDays"] != "7" {
		return out, ErrAdminInvalid
	}
	if t.Check.Type != health.ParseProviderType(protocol) || m[health.ObjectiveKey] != objective {
		return out, ErrAdminInvalid
	}
	port := int(t.Port)
	if raw := m["portOverride"]; raw != "" {
		port, err = strconv.Atoi(raw)
		if err != nil {
			return out, ErrAdminInvalid
		}
	}
	out.Definition = health.LocalDefinition{ID: check, Environment: env, Service: t.ServiceID, Host: t.Address, Port: port, Protocol: protocol, Objective: objective}
	out.Timeout = int(t.Check.TimeoutSeconds)
	out.Interval = max(5, int(t.Check.IntervalSeconds))
	return out, nil
}
func validateAgentGrant(ctx context.Context, tx *Tx, c AgentCheck) error {
	t, e := readCheckTarget(ctx, tx.QueryRowContext, c.Definition.ID, true, true)
	if e != nil {
		return e
	}
	fresh, e := definitionForAgent(t, c.Definition.Environment, c.Definition.ID)
	if e != nil {
		return e
	}
	var rev string
	if e = tx.QueryRowContext(ctx, "SELECT CAST(version AS TEXT) FROM network_policy_revision WHERE id=1").Scan(&rev); e != nil {
		return e
	}
	fresh.Central = rev
	if fresh != c {
		return ErrAdminConflict
	}
	return nil
}

// A single agent slot is leased at poll time. The row update serializes competing Core instances.
func (d *Database) QueueAgentTest(ctx context.Context, actor AdminActor, a AgentView, c AgentCheck) (string, error) {
	id := uuid.NewString()
	now := time.Now()
	e := agentChange(ctx, d, actor, "AgentTestRequested", id, func(tx *Tx) error {
		if e := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET next_due=0 WHERE id=? AND assigned_check=? AND config_rev=? AND status='Enabled' AND heartbeat>?", a.ID, c.Definition.ID, c.Definition.Revision(), now.Unix()-60)); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Pending','Leased') AND deadline<=?", a.ID, now.UnixMilli()); e != nil {
			return e
		}
		return exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state) VALUES(?,?,?,?,?,?,?,?,?,'Pending') ON CONFLICT DO NOTHING", id, a.ID, c.Definition.ID, c.Definition.Revision(), a.Policy, c.Central, c.Definition.Objective, now.UnixMilli(), now.Add(25*time.Second).UnixMilli()))
	})
	return id, e
}
func (d *Database) LeaseAgent(ctx context.Context, a AgentView, access string, c AgentCheck) (*agentwire.Job, error) {
	now := time.Now().UTC()
	def := c.Definition
	rev := def.Revision()
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	var timeout int
	e = tx.QueryRowContext(ctx, "UPDATE monitoring_agents SET next_due=? WHERE id=? AND status='Enabled' AND access_hash=? AND readiness='Ready' AND heartbeat>? AND local_check=? AND assigned_check=? AND config_rev=? AND policy_rev=? AND next_due<=? AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state='Leased' AND deadline>?)"+activeAgentEnvironment+" RETURNING local_timeout", now.Unix()+int64(c.Interval), a.ID, access, now.Unix()-60, def.ID, def.ID, rev, a.Policy, now.Unix(), a.ID, now.UnixMilli()).Scan(&timeout)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if e = validateAgentGrant(ctx, tx, c); e != nil {
		return nil, e
	}
	_, e = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Leased','Pending') AND deadline<=?", a.ID, now.UnixMilli())
	if e != nil {
		return nil, e
	}
	// Bound per-agent run history. Administrative audit follows its independent retention policy.
	_, e = tx.ExecContext(ctx, "DELETE FROM monitoring_agent_jobs WHERE id IN (SELECT id FROM monitoring_agent_jobs WHERE agent_id=? ORDER BY issued DESC LIMIT 100 OFFSET 99)", a.ID)
	if e != nil {
		return nil, e
	}
	deadline := now.Add(time.Duration(min(30, timeout, c.Timeout)) * time.Second)
	j := agentwire.Job{Agent: a.ID, Environment: a.Environment, Issued: now, Request: health.LocalRequest{ID: uuid.NewString(), ExecutorID: a.Executor, ConfigurationID: def.ID, LocalRevisions: health.LocalRevisions{Configuration: rev, Policy: a.Policy}, Deadline: deadline}}
	var pending string
	e = tx.QueryRowContext(ctx, "UPDATE monitoring_agent_jobs SET state='Leased',issued=?,deadline=? WHERE agent_id=? AND state='Pending' AND check_id=? AND config_rev=? AND policy_rev=? AND central_rev=? RETURNING id", now.UnixMilli(), deadline.Add(5*time.Second).UnixMilli(), a.ID, def.ID, rev, a.Policy, c.Central).Scan(&pending)
	if e == nil {
		j.Request.ID = pending
	} else if errors.Is(e, sql.ErrNoRows) {
		_, e = tx.ExecContext(ctx, "INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state) VALUES(?,?,?,?,?,?,?,?,?,'Leased')", j.Request.ID, a.ID, def.ID, rev, a.Policy, c.Central, def.Objective, now.UnixMilli(), deadline.Add(5*time.Second).UnixMilli())
	}
	if e != nil {
		return nil, e
	}
	e = adminAudit(ctx, tx, AdminActor{Name: "agent", ID: a.ID}, "AgentJobLeased", "AgentJob", j.Request.ID, "Credentialless execution", "Success", nil, nil)
	if e != nil {
		return nil, e
	}
	return &j, tx.Commit()
}
func (d *Database) CompleteAgent(ctx context.Context, a AgentView, access string, c AgentCheck, r agentwire.Report) error {
	if !r.Valid(c.Definition.Objective) {
		return ErrAdminInvalid
	}
	data, _ := json.Marshal(r)
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Serialize with revocation and assignment changes before accepting evidence.
	if e = exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND access_hash=? AND assigned_check=? AND config_rev=? AND policy_rev=?"+activeAgentEnvironment, a.ID, access, c.Definition.ID, c.Definition.Revision(), a.Policy)); e != nil {
		return e
	}
	if e = validateAgentGrant(ctx, tx, c); e != nil {
		return e
	}
	var state, old string
	e = tx.QueryRowContext(ctx, "SELECT state,COALESCE(report,'') FROM monitoring_agent_jobs WHERE id=? AND agent_id=? AND check_id=?", r.ID, a.ID, c.Definition.ID).Scan(&state, &old)
	if e != nil {
		return e
	}
	if old != "" {
		if old == string(data) {
			return nil
		}
		return ErrAdminConflict
	}
	state = "Completed"
	if r.Outcome == "Blocked" {
		state = "Rejected"
	} else if r.Outcome != "Passed" {
		state = "Failed"
	}
	if e = exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state=?,report=?,finished=? WHERE id=? AND agent_id=? AND state='Leased' AND config_rev=? AND central_rev=? AND policy_rev=? AND deadline>?", state, string(data), time.Now().UnixMilli(), r.ID, a.ID, c.Definition.Revision(), c.Central, a.Policy, time.Now().UnixMilli())); e != nil {
		return e
	}
	e = adminAudit(ctx, tx, AdminActor{Name: "agent", ID: a.ID}, "AgentJob"+state, "AgentJob", r.ID, r.Code, "Success", nil, nil)
	if e != nil {
		return e
	}
	return tx.Commit()
}

type AgentObservation struct {
	Source    string            `json:"evidenceSource"`
	Agent     string            `json:"agentId"`
	Freshness string            `json:"freshness"`
	Objective string            `json:"objective"`
	ID        string            `json:"id"`
	Check     string            `json:"configurationId"`
	State     string            `json:"state"`
	Issued    int64             `json:"issued"`
	Finished  int64             `json:"finished"`
	Report    *agentwire.Report `json:"evidence,omitempty"`
}

func (d *Database) AgentResults(ctx context.Context, id string) ([]AgentObservation, error) {
	rows, e := d.Query(ctx, "SELECT id,check_id,objective,CASE WHEN state IN ('Leased','Pending') AND deadline<=? THEN 'Expired' ELSE state END,issued,COALESCE(finished,0),COALESCE(report,'') FROM monitoring_agent_jobs WHERE agent_id=? ORDER BY issued DESC LIMIT 100", time.Now().UnixMilli(), id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AgentObservation{}
	for rows.Next() {
		var o AgentObservation
		var raw string
		if e = rows.Scan(&o.ID, &o.Check, &o.Objective, &o.State, &o.Issued, &o.Finished, &raw); e != nil {
			return nil, e
		}
		if raw != "" {
			if e = json.Unmarshal([]byte(raw), &o.Report); e != nil {
				return nil, e
			}
		}
		o.Source = "Agent"
		o.Agent = id
		o.Freshness = "Unknown"
		if o.Finished > 0 {
			o.Freshness = "Stale"
			if o.Finished >= time.Now().Add(-time.Minute).UnixMilli() {
				o.Freshness = "Recent"
			}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
