package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

type AgentView struct {
	ID                string                         `json:"id"`
	Name              string                         `json:"name"`
	Environment       string                         `json:"environmentId"`
	Environments      []string                       `json:"environmentIds"`
	Status            string                         `json:"administrativeStatus"`
	Enrollment        string                         `json:"enrollment"`
	Expires           int64                          `json:"enrollmentExpires"`
	Registered        int64                          `json:"registeredAt"`
	Heartbeat         int64                          `json:"lastHeartbeat"`
	Connectivity      string                         `json:"connectivity"`
	InventoryStatus   string                         `json:"inventoryStatus"`
	Readiness         string                         `json:"readiness"`
	ReadinessReason   string                         `json:"readinessReason,omitempty"`
	HTTPSupported     bool                           `json:"httpSupported"`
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

const agentHeartbeatWindow = 60

const agentColumns = "id,COALESCE(display_name,name),environment_id,status,enrollment_expires,registered,heartbeat,readiness,http_supported,hostname,architecture,version,policy_rev,config_rev,executor_id,local_check,COALESCE(assigned_check,''),identity_mode,certificate_pem,certificate_expires,renewed_at,invitation_result,renewal_outcome,COALESCE((SELECT string_agg(m.environment_id,',') FROM monitoring_agent_environments m WHERE m.agent_id=monitoring_agents.id),'')"

func scanAgent(s interface{ Scan(...any) error }) (AgentView, error) {
	var a AgentView
	var pem, invitationResult, grants string
	var expires int64
	err := s.Scan(&a.ID, &a.Name, &a.Environment, &a.Status, &a.Expires, &a.Registered, &a.Heartbeat, &a.Readiness, &a.HTTPSupported, &a.Host, &a.Arch, &a.Version, &a.Policy, &a.Revision, &a.Executor, &a.LocalCheck, &a.Check, &a.IdentityMode, &pem, &expires, &a.RenewedAt, &invitationResult, &a.RenewalOutcome, &grants)
	if grants != "" {
		a.Environments = strings.Split(grants, ",")
		slices.Sort(a.Environments)
		// The protocol's original environment remains stable for old identities and renewals.
		if !slices.Contains(a.Environments, a.Environment) {
			a.Environment = a.Environments[0]
		}
	}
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
		if a.Heartbeat > now-agentHeartbeatWindow && a.Status == "Enabled" && (a.IdentityMode == agentwire.Legacy || expires > now) {
			a.Connectivity = "Online"
		}
	}
	switch {
	case a.Status != "Enabled":
		a.Readiness = "Disabled"
		a.ReadinessReason = agentwire.AgentDisabled
		if a.Status == "Revoked" || a.Status == "Deleted" {
			a.ReadinessReason = agentwire.AgentRevoked
		}
	case a.Enrollment != "Consumed":
		a.Readiness = "Pending enrollment"
		a.ReadinessReason = agentwire.EnrollmentRequired
	case a.IdentityMode != agentwire.Legacy && expires > 0 && expires <= now:
		a.Readiness = "Restricted"
		a.ReadinessReason = agentwire.CredentialExpired
	case a.Connectivity != "Online":
		a.Readiness = "Restricted"
		a.ReadinessReason = agentwire.HeartbeatStale
	case a.Readiness == agentwire.ExecutionPolicyScopeMismatch || a.Readiness == agentwire.ExecutionPolicyUnavailable:
		a.ReadinessReason = a.Readiness
		a.Readiness = "Restricted"
	default:
		a.ReadinessReason = agentwire.LocalReadinessReason(a.Readiness)
		if a.ReadinessReason != "" {
			a.Readiness = "Restricted"
		}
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

func (d *Database) AgentCounts(ctx context.Context, environment string) (AgentCounts, error) {
	q, args := appendAgentAccess(ctx, "SELECT status,enrollment_expires,registered,heartbeat,readiness,identity_mode,certificate_expires,invitation_result FROM monitoring_agents WHERE status<>'Deleted'", nil)
	if environment != "" {
		q += agentEnvironmentFilter
		args = append(args, environment)
	}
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
	q, args := appendAgentAccess(ctx, "SELECT "+agentColumns+" FROM monitoring_agents WHERE status<>'Deleted'", nil)
	if check != "" {
		q += " AND (local_check=? OR assigned_check=?)"
		args = append(args, check, check)
	}
	if search != "" {
		q += " AND LOWER(COALESCE(display_name,name)) LIKE LOWER(?)"
		args = append(args, "%"+search+"%")
	}
	if env != "" {
		q += agentEnvironmentFilter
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
	q, args := appendAgentAccess(ctx, "SELECT "+agentColumns+" FROM monitoring_agents WHERE id=? AND status<>'Deleted'", []any{id})
	return scanAgent(d.QueryRow(ctx, q, args...))
}

func (d *Database) CheckRequiresAgentReassignment(ctx context.Context, check string) (bool, error) {
	var required bool
	q, args := appendAgentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE assigned_check=? AND status='Deleted'", []any{check})
	err := d.QueryRow(ctx, "SELECT EXISTS("+q+")", args...).Scan(&required)
	return required, err
}
func (d *Database) HasAssignedAgent(ctx context.Context) (bool, error) {
	q, args := appendAgentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE assigned_check IS NOT NULL", nil)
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
func (d *Database) InviteAgentMode(ctx context.Context, actor AdminActor, id, name, env, hash string, expires int64, mode string, additional ...string) error {
	return agentChange(ctx, d, actor, "AgentEnrollmentCreated", id, func(tx *Tx) error {
		if err := exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agents(id,name,environment_id,enrollment_hash,enrollment_expires,identity_mode) SELECT ?,?,id,?,?,? FROM environments WHERE id=? AND enabled=TRUE AND deleted_at IS NULL", id, name, hash, expires, mode, env)); err != nil {
			return err
		}
		return writeAgentEnvironments(ctx, tx, id, append([]string{env}, additional...))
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
	return exactlyOne(d.Exec(ctx, "UPDATE monitoring_agents SET access_hash=?,access_expires=?,sequence_no=0 WHERE identity_hash=? AND identity_mode='Legacy' AND status='Enabled' "+activeAgentEnvironment, access, expires, identity))
}
func (d *Database) AgentSession(ctx context.Context, hash string, seq int64) (AgentView, error) {
	return d.AgentSessionForCertificate(ctx, hash, seq, "")
}

func (d *Database) AgentSessionForCertificate(ctx context.Context, hash string, seq int64, fingerprint string) (AgentView, error) {
	now := time.Now().Unix()
	return scanAgent(d.QueryRow(ctx, "UPDATE monitoring_agents SET sequence_no=? WHERE access_hash=? AND sequence_no<? AND access_expires>? AND status='Enabled'"+activeAgentCertificate+activeAgentEnvironment+" RETURNING "+agentColumns, seq, hash, seq, now, fingerprint, fingerprint, now))
}
func (d *Database) AgentHeartbeat(ctx context.Context, id, access string, b agentwire.Beat) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET heartbeat=?,version=?,hostname=COALESCE(NULLIF(?,''),hostname) WHERE id=? AND access_hash=? AND status='Enabled'"+activeAgentEnvironment, time.Now().Unix(), b.Version, b.Hostname, id, access)); err != nil {
		return err
	}
	if b.Readiness == "Ready" && b.Check != "" {
		// An old local policy can outlive a removed grant. Keep connectivity but suppress its check metadata.
		if b.Environment == "" {
			err = checkAgentAssignmentEnvironment(ctx, tx, id, b.Check)
		} else {
			err = checkAgentEnvironment(ctx, tx.QueryRowContext, id, b.Environment)
		}
		if errors.Is(err, sql.ErrNoRows) {
			b = agentwire.Beat{Readiness: agentwire.ExecutionPolicyScopeMismatch, HTTP: b.HTTP}
		} else if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE monitoring_agents SET readiness=?,policy_rev=?,config_rev=?,executor_id=?,local_check=?,local_timeout=?,local_host_pin=?,local_dns_name=?,local_environment=?,http_supported=? WHERE id=?", b.Readiness, b.Policy, b.Configuration, b.Executor, b.Check, b.Timeout, b.HostPin, b.DNSName, b.Environment, b.HTTP, id); err != nil {
		return err
	}
	return tx.Commit()
}
func (d *Database) SetAgentStatus(ctx context.Context, actor AdminActor, id, status string) error {
	if status != "Enabled" && status != "Disabled" && status != "Revoked" {
		return ErrAdminInvalid
	}
	return agentMutation(ctx, d, actor, "Agent"+status, id, func(tx *Tx) error {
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
	return agentMutation(ctx, d, actor, "AgentAssignmentChanged", id, func(tx *Tx) error {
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
			args = append(args, time.Now().Unix()-agentHeartbeatWindow, check, rev, check, time.Now().UnixMicro())
		}
		if check == "" {
			q += " AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state IN ('Leased','Cancelled') AND deadline>?)"
			args = append(args, id, time.Now().UnixMilli())
		}
		if e := exactlyOne(tx.ExecContext(ctx, q, args...)); e != nil {
			return e
		}
		if check != "" {
			if e := checkAgentAssignmentEnvironment(ctx, tx, id, check); e != nil {
				return e
			}
		}
		_, e := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return e
	})
}

type AgentCheck struct {
	DraftID           string
	Definition        health.LocalDefinition
	Timeout, Interval int
	Central           string
	grantExpiresAt    time.Time
}

func (d *Database) AgentCheck(ctx context.Context, e *health.Executor, agentID, check string) (out AgentCheck, err error) {
	t, err := readCheckTarget(ctx, d.QueryRow, check, true, true)
	if err != nil {
		return out, err
	}
	env := t.EnvironmentID
	if err = checkAgentEnvironment(ctx, d.QueryRow, agentID, env); err != nil {
		return out, err
	}
	var pin, dnsName string
	if !health.AgentAddress(t.Address) {
		if err = d.QueryRow(ctx, "SELECT local_host_pin,local_dns_name FROM monitoring_agents WHERE id=? AND local_check=?", agentID, check).Scan(&pin, &dnsName); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return out, ErrAdminInvalid
			}
			return out, err
		}
	}
	out, err = definitionForAgent(t, env, check, pin, dnsName)
	if err != nil {
		return out, err
	}
	if err = e.ValidateTransport(t.Check.GetType(), t.Check.GetMetadata()); err != nil {
		return out, ErrAgentPolicy
	}
	err = d.agentDestinationGrant(ctx, e, &out)
	return out, err
}
func definitionForAgent(t HealthCheckTarget, env, check, pin, dnsName string) (out AgentCheck, err error) {
	if env != t.EnvironmentID || t.Check.TimeoutSeconds <= 0 {
		return out, ErrAdminInvalid
	}
	d, err := health.AgentDefinition(health.Target{Check: t.Check, Address: t.Address, Port: t.Port, Path: t.Path,
		EnvironmentID: t.EnvironmentID, ServiceID: t.ServiceID, Source: "Agent"}, check, pin, dnsName)
	if err != nil || pin == "" && !health.AgentAddress(d.Host) || pin != "" && (!health.AgentHostname(d.Host) || !health.AgentAddress(pin)) {
		return out, ErrAdminInvalid
	}
	out.Definition = d
	out.Timeout = int(t.Check.TimeoutSeconds)
	out.Interval = max(5, int(t.Check.IntervalSeconds))
	return out, nil
}

func validateAgentGrant(ctx context.Context, tx *Tx, agentID string, c AgentCheck) error {
	fresh := c
	var e error
	if c.DraftID == "" {
		t, err := readCheckTarget(ctx, tx.QueryRowContext, c.Definition.ID, true, true)
		if err != nil {
			return err
		}
		fresh, e = definitionForAgent(t, c.Definition.Environment, c.Definition.ID, c.Definition.HostPin, c.Definition.DNSName)
		if e != nil {
			return e
		}
	}
	if e = checkAgentEnvironment(ctx, tx.QueryRowContext, agentID, fresh.Definition.Environment); e != nil {
		return e
	}
	var rev string
	query := "SELECT CAST(version AS TEXT) FROM network_policy_revision WHERE id=1"
	if tx.provider == "postgres" {
		query += " FOR SHARE"
	}
	if e = tx.QueryRowContext(ctx, query).Scan(&rev); e != nil {
		return e
	}
	if !c.grantExpiresAt.IsZero() && !time.Now().Before(c.grantExpiresAt) {
		return ErrAgentPolicy
	}
	fresh.Central = rev
	fresh.grantExpiresAt = c.grantExpiresAt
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
		if err := authorizeAgentMutation(ctx, tx, a.ID); err != nil {
			return err
		}
		if e := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET next_due=0 WHERE id=? AND assigned_check=? AND config_rev=? AND policy_rev=? AND local_host_pin=? AND local_dns_name=? AND status='Enabled' AND readiness='Ready' AND heartbeat>?", a.ID, c.Definition.ID, c.Definition.Revision(), a.Policy, c.Definition.HostPin, c.Definition.DNSName, now.Unix()-agentHeartbeatWindow)); e != nil {
			return e
		}
		if err := validateAgentGrant(ctx, tx, a.ID, c); err != nil {
			return err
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
	query := "UPDATE monitoring_agents SET next_due=?"
	args := []any{now.Unix() + int64(c.Interval)}
	if c.DraftID != "" {
		query, args = "UPDATE monitoring_agents SET next_due=next_due", nil
	}
	query += " WHERE id=? AND status='Enabled' AND access_hash=? AND readiness='Ready' AND heartbeat>? AND local_check=? AND config_rev=? AND policy_rev=? AND local_host_pin=? AND local_dns_name=?"
	args = append(args, a.ID, access, now.Unix()-agentHeartbeatWindow, def.ID, rev, a.Policy, def.HostPin, def.DNSName)
	if c.DraftID == "" {
		query += " AND assigned_check=? AND next_due<=?"
		args = append(args, def.ID, now.Unix())
	}
	query += " AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state='Leased' AND deadline>?)" + activeAgentEnvironment + " RETURNING local_timeout"
	args = append(args, a.ID, now.UnixMilli())
	e = tx.QueryRowContext(ctx, query, args...).Scan(&timeout)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if e = validateAgentGrant(ctx, tx, a.ID, c); e != nil {
		return nil, e
	}
	_, e = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Leased','Pending') AND deadline<=?", a.ID, now.UnixMilli())
	if e != nil {
		return nil, e
	}
	// Bound per-agent run history. Administrative audit follows its independent retention policy.
	_, e = tx.ExecContext(ctx, "DELETE FROM monitoring_agent_jobs WHERE id IN (SELECT id FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NULL ORDER BY issued DESC LIMIT 100 OFFSET 99)", a.ID)
	if e != nil {
		return nil, e
	}
	deadline := now.Add(time.Duration(min(30, timeout, c.Timeout)) * time.Second)
	if !c.grantExpiresAt.IsZero() && c.grantExpiresAt.Before(deadline) {
		deadline = c.grantExpiresAt
	}
	j := agentwire.Job{Agent: a.ID, Environment: def.Environment, Issued: now, Request: health.LocalRequest{ID: uuid.NewString(), ExecutorID: a.Executor, ConfigurationID: def.ID, LocalRevisions: health.LocalRevisions{Configuration: rev, Policy: a.Policy}, Deadline: deadline}}
	var pending string
	filter, target := "check_id=?", def.ID
	if c.DraftID != "" {
		filter, target = "check_id IS NULL AND id=?", c.DraftID
	}
	e = tx.QueryRowContext(ctx, "UPDATE monitoring_agent_jobs SET state='Leased',issued=?,deadline=? WHERE agent_id=? AND state='Pending' AND deadline>? AND "+filter+" AND config_rev=? AND policy_rev=? AND central_rev=? RETURNING id", now.UnixMilli(), deadline.Add(5*time.Second).UnixMilli(), a.ID, now.UnixMilli(), target, rev, a.Policy, c.Central).Scan(&pending)
	if e == nil {
		j.Request.ID = pending
	} else if errors.Is(e, sql.ErrNoRows) && c.DraftID == "" {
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
	if !r.Valid(c.Definition.Objective) || c.Definition.Protocol == "https" && r.Outcome == "Passed" && r.TLS != "Passed" {
		return ErrAdminInvalid
	}
	if c.Definition.HostPin == "" && (r.DNS != "" || r.Addresses != "") ||
		c.Definition.HostPin != "" && r.Outcome == "Passed" && (r.DNS != "Passed" || r.Addresses != "Passed") {
		return ErrAdminInvalid
	}
	data, _ := json.Marshal(r)
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Serialize with revocation and assignment changes before accepting evidence.
	q := "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND access_hash=? AND local_check=? AND config_rev=? AND policy_rev=? AND local_host_pin=? AND local_dns_name=?"
	args := []any{a.ID, access, c.Definition.ID, c.Definition.Revision(), a.Policy, c.Definition.HostPin, c.Definition.DNSName}
	filter := "check_id IS NULL"
	jobArgs := []any{r.ID, a.ID}
	if c.DraftID == "" {
		q += " AND assigned_check=?"
		args = append(args, c.Definition.ID)
		filter = "check_id=?"
		jobArgs = append(jobArgs, c.Definition.ID)
	} else if c.DraftID != r.ID {
		return ErrAdminInvalid
	}
	if e = exactlyOne(tx.ExecContext(ctx, q+activeAgentEnvironment, args...)); e != nil {
		return e
	}

	if e = validateAgentGrant(ctx, tx, a.ID, c); e != nil {
		return e
	}
	var state, old string
	e = tx.QueryRowContext(ctx, "SELECT state,COALESCE(report,'') FROM monitoring_agent_jobs WHERE id=? AND agent_id=? AND "+filter, jobArgs...).Scan(&state, &old)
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
	Source          string            `json:"evidenceSource"`
	Agent           string            `json:"agentId"`
	Freshness       string            `json:"freshness"`
	Objective       string            `json:"objective"`
	ID              string            `json:"id"`
	Check           string            `json:"configurationId"`
	State           string            `json:"state"`
	CentralRevision string            `json:"centralPolicyRevision"`
	LocalRevision   string            `json:"localPolicyRevision"`
	Issued          int64             `json:"issued"`
	Finished        int64             `json:"finished"`
	Report          *agentwire.Report `json:"evidence,omitempty"`
}

func (d *Database) AgentResults(ctx context.Context, id string) ([]AgentObservation, error) {
	query, args := appendEnvironmentAccess(ctx, "SELECT id,check_id,objective,CASE WHEN state IN ('Leased','Pending') AND deadline<=? THEN 'Expired' ELSE state END,central_rev,policy_rev,issued,COALESCE(finished,0),COALESCE(report,'') FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NULL", "("+checkEnvironmentSQL+" WHERE hc.check_id=monitoring_agent_jobs.check_id)", []any{time.Now().UnixMilli(), id})
	rows, e := d.Query(ctx, query+" ORDER BY issued DESC LIMIT 100", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AgentObservation{}
	for rows.Next() {
		var o AgentObservation
		var raw string
		if e = rows.Scan(&o.ID, &o.Check, &o.Objective, &o.State, &o.CentralRevision, &o.LocalRevision, &o.Issued, &o.Finished, &raw); e != nil {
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
