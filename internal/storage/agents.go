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
	CentralPolicy       *health.AgentDeploymentCeiling `json:"deploymentCeiling,omitempty"`
	Destinations        []health.DeploymentDestination `json:"-"`
	Autonomous          bool                           `json:"autonomous"`
	Synchronization     *agentwire.ScheduleStatus      `json:"synchronization,omitempty"`
	ID                  string                         `json:"id"`
	Name                string                         `json:"name"`
	Environment         string                         `json:"environmentId"`
	Environments        []string                       `json:"environmentIds"`
	Status              string                         `json:"administrativeStatus"`
	Enrollment          string                         `json:"enrollment"`
	Expires             int64                          `json:"enrollmentExpires"`
	Registered          int64                          `json:"registeredAt"`
	Heartbeat           int64                          `json:"lastHeartbeat"`
	Connectivity        string                         `json:"connectivity"`
	InventoryStatus     string                         `json:"inventoryStatus"`
	Readiness           string                         `json:"readiness"`
	ReadinessReason     string                         `json:"readinessReason,omitempty"`
	DNSSupported        bool                           `json:"dnsSupported"`
	Definitions         []health.LocalDefinition       `json:"-"`
	AssignedChecks      []string                       `json:"assignedChecks,omitempty"`
	HTTPSupported       bool                           `json:"httpSupported"`
	Host                string                         `json:"hostname"`
	Arch                string                         `json:"architecture"`
	Version             string                         `json:"version"`
	Policy              string                         `json:"policyRevision"`
	Revision            string                         `json:"configurationRevision"`
	Executor            string                         `json:"executorId"`
	LocalCheck          string                         `json:"localCheck"`
	Check               string                         `json:"assignedCheck"`
	IdentityMode        string                         `json:"identityMode"`
	CertificateStatus   string                         `json:"certificateStatus"`
	Certificate         *agentwire.CertificateMetadata `json:"certificate,omitempty"`
	RenewedAt           int64                          `json:"renewedAt,omitempty"`
	RenewalOutcome      string                         `json:"renewalOutcome,omitempty"`
	DesiredRequestPoll  int                            `json:"desiredRequestPollSeconds"`
	AppliedRequestPoll  int                            `json:"appliedRequestPollSeconds,omitempty"`
	RequestPollOverride bool                           `json:"requestPollOverride"`
}

const agentHeartbeatWindow = 60

const agentColumns = "id,COALESCE(display_name,name),environment_id,status,enrollment_expires,registered,heartbeat,readiness,http_supported,hostname,architecture,version,policy_rev,config_rev,executor_id,local_check,COALESCE((SELECT string_agg(hc.id,',') FROM health_checks hc WHERE hc.execution_agent_id=monitoring_agents.id AND hc.deleted_at IS NULL),''),dns_supported,local_definitions,local_destinations,autonomous,sync_status,identity_mode,certificate_pem,certificate_expires,renewed_at,invitation_result,renewal_outcome,COALESCE((SELECT string_agg(m.environment_id,',') FROM monitoring_agent_environments m WHERE m.agent_id=monitoring_agents.id),''),applied_schedule_revision,applied_schedule_at,applied_schedule_until,schedule_error,request_poll_seconds,applied_request_poll_seconds,deployment_ceiling,COALESCE((SELECT network_revision FROM monitoring_agent_schedule_snapshots WHERE agent_id=monitoring_agents.id AND revision=applied_schedule_revision),'')"

func scanAgent(s interface{ Scan(...any) error }) (AgentView, error) {
	var a AgentView
	var pem, invitationResult, grants, assigned, localDefinitions, destinations, syncStatus string
	var applied, syncError, ceiling, networkRevision string
	var expires, appliedAt, appliedUntil int64
	err := s.Scan(&a.ID, &a.Name, &a.Environment, &a.Status, &a.Expires, &a.Registered, &a.Heartbeat, &a.Readiness, &a.HTTPSupported, &a.Host, &a.Arch, &a.Version, &a.Policy, &a.Revision, &a.Executor, &a.LocalCheck, &assigned, &a.DNSSupported, &localDefinitions, &destinations, &a.Autonomous, &syncStatus, &a.IdentityMode, &pem, &expires, &a.RenewedAt, &invitationResult, &a.RenewalOutcome, &grants,
		&applied, &appliedAt, &appliedUntil, &syncError, &a.DesiredRequestPoll, &a.AppliedRequestPoll, &ceiling, &networkRevision)
	if err != nil {
		return a, err
	}
	if syncStatus != "" {
		if err := json.Unmarshal([]byte(syncStatus), &a.Synchronization); err != nil {
			return a, err
		}
		if a.Synchronization != nil && a.Synchronization.Schema == agentwire.ScheduleSchema {
			a.Synchronization.Applied, a.Synchronization.AcknowledgedAt, a.Synchronization.Error = applied, appliedAt, syncError
			a.Synchronization.Until = appliedUntil
			a.Synchronization.AppliedNetworkRevision = networkRevision
		}
	}
	if ceiling != "" {
		if err := json.Unmarshal([]byte(ceiling), &a.CentralPolicy); err != nil {
			return a, err
		}
	}
	a.RequestPollOverride = a.DesiredRequestPoll != 0
	if !a.RequestPollOverride {
		a.DesiredRequestPoll = agentwire.DefaultRequestPoll
	}
	if assigned != "" {
		a.AssignedChecks = strings.Split(assigned, ",")
		slices.Sort(a.AssignedChecks)
		a.Check = a.AssignedChecks[0]
	}
	if destinations != "" {
		if err := json.Unmarshal([]byte(destinations), &a.Destinations); err != nil {
			return a, err
		}
	}
	if localDefinitions != "" {
		if err := json.Unmarshal([]byte(localDefinitions), &a.Definitions); err != nil {
			return a, err
		}
	}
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
	if s := a.Synchronization; s != nil {
		if s.Schema == agentwire.ScheduleSchema {
			switch {
			case s.Error != "":
				s.State = "Failed"
			case s.Applied == "":
				s.State = "Pending"
			case s.Applied != s.Desired || s.Until <= now*1000:
				s.State = "Outdated"
			default:
				s.State = "Synchronized"
			}
			return
		}
		switch {
		case a.Connectivity != "Online" || s.At <= (now-agentHeartbeatWindow)*1000:
			s.State = "Stale"
		case s.Until <= now*1000:
			s.State = "Expired"
		case s.Applied != s.Desired:
			s.State = "Pending"
		default:
			s.State = "Applied"
		}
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
		q += " AND (local_check=? OR EXISTS (SELECT 1 FROM health_checks hc WHERE hc.execution_agent_id=monitoring_agents.id AND hc.id=? AND hc.deleted_at IS NULL))"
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
	q += " ORDER BY COALESCE(display_name,name),id LIMIT ? OFFSET ?"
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
	q, args := appendAgentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE status='Deleted' AND id=(SELECT execution_agent_id FROM health_checks WHERE id=? AND deleted_at IS NULL)", []any{check})
	err := d.QueryRow(ctx, "SELECT EXISTS("+q+")", args...).Scan(&required)
	return required, err
}
func (d *Database) HasAssignedAgent(ctx context.Context) (bool, error) {
	q, args := appendAgentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE EXISTS(SELECT 1 FROM health_checks hc WHERE hc.execution_agent_id=monitoring_agents.id AND hc.deleted_at IS NULL)", nil)
	var found bool
	err := d.QueryRow(ctx, "SELECT EXISTS("+q+")", args...).Scan(&found)
	return found, err
}
func (d *Database) CheckAgent(ctx context.Context, check string) (string, error) {
	var id string
	e := d.QueryRow(ctx, "SELECT COALESCE(execution_agent_id,'') FROM health_checks WHERE id=? AND deleted_at IS NULL", check).Scan(&id)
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
	type runtimeMetadata struct {
		readiness, policy, config, executor, check, pin, dns, environment, definitions, destinations, ceiling string
		timeout                                                                                               int
		http, dnsSupported                                                                                    bool
	}
	var before runtimeMetadata
	if err = tx.QueryRowContext(ctx, "UPDATE monitoring_agents SET heartbeat=?,version=?,hostname=COALESCE(NULLIF(?,''),hostname) WHERE id=? AND access_hash=? AND status='Enabled'"+activeAgentEnvironment+`
		RETURNING readiness,policy_rev,config_rev,executor_id,local_check,local_host_pin,local_dns_name,local_environment,
		          local_definitions,local_destinations,deployment_ceiling,local_timeout,http_supported,dns_supported`,
		time.Now().Unix(), b.Version, b.Hostname, id, access).Scan(
		&before.readiness, &before.policy, &before.config, &before.executor, &before.check, &before.pin, &before.dns, &before.environment,
		&before.definitions, &before.destinations, &before.ceiling, &before.timeout, &before.http, &before.dnsSupported); err != nil {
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
			b = agentwire.Beat{Readiness: agentwire.ExecutionPolicyScopeMismatch, HTTP: b.HTTP, DNS: b.DNS}
		} else if err != nil {
			return err
		}
	}
	definitions, err := json.Marshal(b.Definitions)
	if err != nil {
		return err
	}
	destinations, err := json.Marshal(b.Destinations)
	if err != nil {
		return err
	}
	ceiling, err := json.Marshal(b.CentralPolicy)
	if err != nil {
		return err
	}
	after := runtimeMetadata{
		readiness: b.Readiness, policy: b.Policy, config: b.Configuration, executor: b.Executor, check: b.Check, pin: b.HostPin,
		dns: b.DNSName, environment: b.Environment, definitions: string(definitions), destinations: string(destinations), ceiling: string(ceiling),
		timeout: b.Timeout, http: b.HTTP, dnsSupported: b.DNS,
	}
	if before == after {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE monitoring_agents SET readiness=?,policy_rev=?,config_rev=?,executor_id=?,local_check=?,local_timeout=?,local_host_pin=?,local_dns_name=?,local_environment=?,http_supported=?,dns_supported=?,local_definitions=?,local_destinations=?,deployment_ceiling=? WHERE id=?",
		b.Readiness, b.Policy, b.Configuration, b.Executor, b.Check, b.Timeout, b.HostPin, b.DNSName, b.Environment, b.HTTP, b.DNS, string(definitions), string(destinations), string(ceiling), id); err != nil {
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

// SetAssignment supports the Agents inventory's single-check action. The Health
// Check API is the primary way to assign or change individual scheduled monitors.
func (d *Database) SetAssignment(ctx context.Context, actor AdminActor, id, check, revision, expected string) error {
	return agentChange(ctx, d, actor, "AgentAssignment", id, func(tx *Tx) error {
		ids := []string{check, expected}
		slices.Sort(ids)
		for _, check := range slices.Compact(ids) {
			if check != "" {
				if err := lockCheckSource(ctx, tx, check); err != nil {
					return err
				}
			}
		}
		if err := authorizeAgentMutation(ctx, tx, id); err != nil {
			return err
		}
		if len(revision) == 0 && check != "" {
			return ErrAdminInvalid
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if expected != "" {
			if occupied, err := agentCheckBusy(ctx, tx, expected); err != nil {
				return err
			} else if occupied {
				return ErrAdminConflict
			}
			if err := exactlyOne(tx.ExecContext(ctx, `UPDATE health_checks SET execution_agent_id=NULL,agent_next_due=0,
				measurement_started_at=?,updated_at=? WHERE id=? AND execution_agent_id=?`, now, now, expected, id)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM health_check_evaluations WHERE check_id=?", expected); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled',finished=? WHERE check_id=? AND state='Pending'", time.Now().UnixMilli(), expected); err != nil {
				return err
			}
		}
		if check == "" {
			return nil
		}
		if err := checkAgentAssignmentEnvironment(ctx, tx, id, check); err != nil {
			return err
		}
		if occupied, err := agentCheckBusy(ctx, tx, check); err != nil {
			return err
		} else if occupied {
			return ErrAdminConflict
		}
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND readiness='Ready' AND heartbeat>?", id, time.Now().Unix()-agentHeartbeatWindow)); err != nil {
			return err
		}
		if err := exactlyOne(tx.ExecContext(ctx, `
			UPDATE health_checks SET execution_agent_id=?,agent_next_due=0,measurement_started_at=?,updated_at=? WHERE id=?
			AND (execution_agent_id IS NULL OR EXISTS(SELECT 1 FROM monitoring_agents a WHERE a.id=health_checks.execution_agent_id AND a.status='Deleted'))
		`, id, now, now, check)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM health_check_evaluations WHERE check_id=?", check)
		return err
	})
}

type AgentCheck struct {
	CentralPolicy     bool
	Managed           bool
	CheckID           string
	DraftID           string
	Definition        health.LocalDefinition
	Timeout, Interval int
	Central           string
	grantExpiresAt    time.Time
}

func (c AgentCheck) savedID() string {
	if c.CheckID != "" {
		return c.CheckID
	}
	return c.Definition.ID
}

func (d *Database) AgentCheck(ctx context.Context, e *health.Executor, agentID, check string) (AgentCheck, error) {
	t, err := readCheckTarget(ctx, d.QueryRow, check, true, true)
	if err != nil {
		return AgentCheck{}, err
	}
	a, err := d.Agent(ctx, agentID)
	if err != nil {
		return AgentCheck{}, err
	}
	c, err := d.installedAgentCheck(ctx, e, a, t, check)
	if err != nil {
		return AgentCheck{}, err
	}
	c.CheckID = check
	return c, nil
}

// DueAgentChecks resolves each monitor's own schedule. Pending manual jobs take
// priority without moving an unrelated check's deadline.
func (d *Database) DueAgentChecks(ctx context.Context, id string) ([]string, error) {
	now := time.Now()
	rows, err := d.Query(ctx, `
		SELECT hc.id FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id
		WHERE hc.execution_agent_id=? AND hc.enabled=TRUE
		  AND (hc.agent_owner_id=hc.execution_agent_id OR hc.agent_authorized_until<=?)
		  AND ((hc.agent_next_due<=? AND NOT EXISTS(SELECT 1 FROM monitoring_agents a WHERE a.id=hc.execution_agent_id AND a.autonomous=TRUE))
		       OR EXISTS(SELECT 1 FROM monitoring_agent_jobs j WHERE j.check_id=hc.id AND j.agent_id=hc.execution_agent_id AND j.state='Pending' AND j.deadline>?))
		  AND EXISTS(SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=hc.execution_agent_id AND m.environment_id=scope.environment_id)
		ORDER BY CASE WHEN EXISTS(SELECT 1 FROM monitoring_agent_jobs j WHERE j.check_id=hc.id
		  AND j.agent_id=hc.execution_agent_id AND j.state='Pending' AND j.deadline>?) THEN 0 ELSE 1 END,
		  hc.agent_next_due,hc.id LIMIT 32
	`, id, now.UnixMilli(), now.Unix(), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var checks []string
	for rows.Next() {
		var check string
		if err := rows.Scan(&check); err != nil {
			return nil, err
		}
		checks = append(checks, check)
	}
	return checks, rows.Err()
}

func (d *Database) DeferAgentCheck(ctx context.Context, agent, check, reason string) error {
	now := time.Now()
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Rejected',rejection=?,finished=? WHERE check_id=? AND agent_id=? AND request_kind<>'' AND state='Pending' AND deadline>?",
		reason, now.UnixMilli(), check, agent, now.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE health_checks SET agent_next_due=? WHERE id=? AND execution_agent_id=? AND agent_next_due<=?
		AND EXISTS(SELECT 1 FROM monitoring_agents WHERE id=? AND autonomous=FALSE)`, now.Unix()+15, check, agent, now.Unix(), agent); err != nil {
		return err
	}
	return tx.Commit()
}

func definitionForAgent(t HealthCheckTarget, env, check, pin, dnsName string, central bool) (out AgentCheck, err error) {
	if env != t.EnvironmentID || t.Check.TimeoutSeconds <= 0 {
		return out, ErrAdminInvalid
	}
	d, err := health.AgentDefinition(health.Target{Check: t.Check, Address: t.Address, Port: t.Port, Path: t.Path,
		EnvironmentID: t.EnvironmentID, ServiceID: t.ServiceID, Source: "Agent"}, check, pin, dnsName)
	if err != nil || pin == "" && d.Protocol != "dns" && !health.AgentAddress(d.Host) && !(central && health.AgentHostname(d.Host)) || pin != "" && (!health.AgentHostname(d.Host) || !health.AgentAddress(pin)) {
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
		t, err := readCheckTarget(ctx, tx.QueryRowContext, c.savedID(), true, true)
		if err != nil {
			return err
		}
		fresh, e = definitionForAgent(t, c.Definition.Environment, c.Definition.ID, c.Definition.HostPin, c.Definition.DNSName, c.CentralPolicy)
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
	fresh.CheckID, fresh.Managed, fresh.CentralPolicy = c.CheckID, c.Managed, c.CentralPolicy
	fresh.Central = rev
	fresh.grantExpiresAt = c.grantExpiresAt
	if fresh != c {
		return ErrAdminConflict
	}
	return nil
}

func (a AgentView) hasInstalledDefinition(def health.LocalDefinition) bool {
	if slices.ContainsFunc(a.Destinations, func(d health.DeploymentDestination) bool { return d.Authorizes(def) }) {
		return true
	}
	if len(a.Definitions) != 0 {
		return slices.Contains(a.Definitions, def)
	}
	return def.ID == a.LocalCheck && def.Revision() == a.Revision
}

func lockAgentExecution(ctx context.Context, tx *Tx, a AgentView, c AgentCheck, access string, now time.Time, ready bool) (int, error) {
	query := "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND policy_rev=?"
	args := []any{a.ID, a.Policy}
	if access != "" {
		query += " AND access_hash=?"
		args = append(args, access)
	}
	if ready {
		query += " AND readiness='Ready' AND heartbeat>?"
		args = append(args, now.Unix()-agentHeartbeatWindow)
	}
	if c.CentralPolicy {
		data, err := json.Marshal(a.CentralPolicy)
		if err != nil {
			return 0, err
		}
		query += " AND deployment_ceiling=?"
		args = append(args, string(data))
	} else if c.Managed {
		data, err := json.Marshal(a.Destinations)
		if err != nil {
			return 0, err
		}
		query += " AND local_destinations=?"
		args = append(args, string(data))
	} else if len(a.Definitions) > 0 {
		data, err := json.Marshal(a.Definitions)
		if err != nil {
			return 0, err
		}
		query += " AND local_definitions=?"
		args = append(args, string(data))
	} else {
		query += " AND local_check=? AND config_rev=? AND local_host_pin=? AND local_dns_name=?"
		def := c.Definition
		args = append(args, def.ID, def.Revision(), def.HostPin, def.DNSName)
	}
	var timeout int
	err := tx.QueryRowContext(ctx, query+activeAgentEnvironment+" RETURNING local_timeout", args...).Scan(&timeout)
	return timeout, err
}

// A single agent slot is leased at poll time. The row update serializes competing Core instances.
func (d *Database) LeaseAgent(ctx context.Context, a AgentView, access string, c AgentCheck) (*agentwire.Job, error) {
	now := time.Now().UTC()
	def := c.Definition
	rev := def.Revision()
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if c.DraftID == "" {
		if e := exactlyOne(tx.ExecContext(ctx, `UPDATE health_checks SET agent_next_due=CASE WHEN EXISTS
			(SELECT 1 FROM monitoring_agents WHERE id=health_checks.execution_agent_id AND autonomous=TRUE) THEN agent_next_due ELSE ? END
			WHERE id=? AND execution_agent_id=? AND enabled=TRUE AND deleted_at IS NULL AND (agent_owner_id=? OR agent_authorized_until<=?)
			AND (agent_next_due<=? OR EXISTS(SELECT 1 FROM monitoring_agents WHERE id=health_checks.execution_agent_id AND autonomous=TRUE))`,
			now.Unix()+int64(c.Interval), c.savedID(), a.ID, a.ID, now.UnixMilli(), now.Unix())); e != nil {
			if errors.Is(e, ErrAdminConflict) || errors.Is(e, sql.ErrNoRows) {
				return nil, nil
			}
			return nil, e
		}
	}
	timeout, e := lockAgentExecution(ctx, tx, a, c, access, now, true)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var autonomous bool
	if e = tx.QueryRowContext(ctx, "SELECT autonomous FROM monitoring_agents WHERE id=?", a.ID).Scan(&autonomous); e != nil {
		return nil, e
	}
	if c.CentralPolicy && !autonomous {
		return nil, nil
	}
	var busy bool
	e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state IN ('Leased','Running') AND deadline>?)", a.ID, now.UnixMilli()).Scan(&busy)
	if e != nil || busy {
		return nil, e
	}
	if e = validateAgentGrant(ctx, tx, a.ID, c); e != nil {
		return nil, e
	}
	_, e = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Leased','Running','Pending') AND deadline<=?", a.ID, now.UnixMilli())
	if e != nil {
		return nil, e
	}
	// Bound per-agent run history. Administrative audit follows its independent retention policy.
	_, e = tx.ExecContext(ctx, "DELETE FROM monitoring_agent_jobs WHERE id IN (SELECT id FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NULL AND request_kind='' AND schedule_grant='' AND lease_execution_until<? ORDER BY issued DESC LIMIT 100 OFFSET 99)", a.ID, now.Add(-agentwire.ResultRetention).UnixMilli())
	if e != nil {
		return nil, e
	}
	deadline := now.Add(time.Duration(min(30, timeout, c.Timeout)) * time.Second)
	if !c.grantExpiresAt.IsZero() && c.grantExpiresAt.Before(deadline) {
		deadline = c.grantExpiresAt
	}
	j := agentwire.Job{CentralPolicy: c.CentralPolicy, Agent: a.ID, Environment: def.Environment, Issued: now, Request: health.LocalRequest{ID: uuid.NewString(), ExecutorID: a.Executor, ConfigurationID: def.ID, LocalRevisions: health.LocalRevisions{Configuration: rev, Policy: a.Policy}, Deadline: deadline}}
	if c.Managed {
		j.Request.Managed = &def
	}
	var pending, kind, required string
	e = tx.QueryRowContext(ctx, `UPDATE monitoring_agent_jobs SET state='Leased',issued=?,deadline=? WHERE state='Pending' AND id=(
		SELECT id FROM monitoring_agent_jobs WHERE agent_id=? AND state='Pending' AND deadline>? AND check_id=? AND config_rev=? AND policy_rev=? AND central_rev=?
		AND (request_kind='' OR EXISTS(SELECT 1 FROM health_checks h JOIN monitoring_agent_applied_checks p ON p.check_id=h.id AND p.agent_id=h.execution_agent_id
		JOIN monitoring_agents a ON a.id=h.execution_agent_id WHERE h.id=monitoring_agent_jobs.check_id AND a.id=monitoring_agent_jobs.agent_id
		AND h.updated_at=monitoring_agent_jobs.required_revision AND h.updated_at=p.revision AND p.policy_revision=monitoring_agent_jobs.central_rev
		AND a.applied_schedule_until>? AND a.schedule_error=''
		AND EXISTS(SELECT 1 FROM monitoring_agent_schedule_snapshots s WHERE s.agent_id=a.id
			AND s.revision=a.applied_schedule_revision AND s.local_policy=a.policy_rev))) ORDER BY issued,id LIMIT 1) RETURNING id,request_kind,required_revision`,
		now.UnixMilli(), deadline.Add(5*time.Second).UnixMilli(), a.ID, now.UnixMilli(), c.savedID(), rev, a.Policy, c.Central, now.UnixMilli()).Scan(&pending, &kind, &required)
	if e == nil {
		j.Request.ID = pending
		if kind != "" {
			var until, expires int64
			if e = tx.QueryRowContext(ctx, `SELECT a.applied_schedule_until,j.request_expires FROM monitoring_agents a JOIN monitoring_agent_jobs j ON j.agent_id=a.id WHERE j.id=?`, pending).Scan(&until, &expires); e != nil {
				return nil, e
			}
			deadline = time.UnixMilli(min(deadline.UnixMilli(), until, expires))
			j.Request.Deadline = deadline
			j.Monitor, j.MonitorRevision, j.PolicyRevision = c.savedID(), required, c.Central
			if _, e = tx.ExecContext(ctx, `UPDATE monitoring_agent_jobs SET deadline=? WHERE id=?`, deadline.Add(5*time.Second).UnixMilli(), pending); e != nil {
				return nil, e
			}
		}
	} else if errors.Is(e, sql.ErrNoRows) && !autonomous {
		var pendingOther bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE agent_id=? AND state='Pending' AND deadline>?)", a.ID, now.UnixMilli()).Scan(&pendingOther); err != nil || pendingOther {
			return nil, err
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state) VALUES(?,?,?,?,?,?,?,?,?,'Leased')", j.Request.ID, a.ID, c.savedID(), rev, a.Policy, c.Central, def.Objective, now.UnixMilli(), deadline.Add(5*time.Second).UnixMilli())
	}

	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if autonomous {
		definition, err := json.Marshal(def)
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET leased_definition=?,lease_execution_until=? WHERE id=? AND agent_id=?", string(definition), deadline.UnixMilli(), j.Request.ID, a.ID); err != nil {
			return nil, err
		}
	}
	e = adminAudit(ctx, tx, AdminActor{Name: "agent", ID: a.ID}, "AgentJobLeased", "AgentJob", j.Request.ID, "Credentialless execution", "Success", nil, nil)
	if e != nil {
		return nil, e
	}
	return &j, tx.Commit()
}
func (d *Database) CompleteAgent(ctx context.Context, a AgentView, access string, c AgentCheck, r agentwire.Report) error {
	if !r.ValidFor(c.Definition) {
		return ErrAdminInvalid
	}
	data, _ := json.Marshal(r)
	tx, e := d.BeginTx(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Serialize with revocation and assignment changes before accepting evidence.
	filter := "check_id IS NULL"
	jobArgs := []any{r.ID, a.ID}
	if c.DraftID == "" {
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE health_checks SET agent_next_due=agent_next_due WHERE id=? AND execution_agent_id=?", c.savedID(), a.ID)); err != nil {
			return err
		}
		filter = "check_id=?"
		jobArgs = append(jobArgs, c.savedID())
	} else if c.DraftID != r.ID {
		return ErrAdminInvalid
	}
	if _, e = lockAgentExecution(ctx, tx, a, c, access, time.Now(), false); e != nil {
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
	Source                string            `json:"evidenceSource"`
	Agent                 string            `json:"agentId"`
	Freshness             string            `json:"freshness"`
	Objective             string            `json:"objective"`
	ID                    string            `json:"id"`
	Check                 string            `json:"configurationId"`
	State                 string            `json:"state"`
	ConfigurationRevision string            `json:"configurationRevision"`
	CentralRevision       string            `json:"centralPolicyRevision"`
	LocalRevision         string            `json:"localPolicyRevision"`
	Issued                int64             `json:"issued"`
	Finished              int64             `json:"finished"`
	Report                *agentwire.Report `json:"evidence,omitempty"`
}

func (d *Database) AgentResults(ctx context.Context, id string) ([]AgentObservation, error) {
	query, args := appendEnvironmentAccess(ctx, "SELECT id,check_id,objective,CASE WHEN state IN ('Leased','Pending') AND deadline<=? THEN 'Expired' ELSE state END,config_rev,central_rev,policy_rev,issued,COALESCE(finished,0),COALESCE(report,'') FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NULL", "("+checkEnvironmentSQL+" WHERE hc.check_id=monitoring_agent_jobs.check_id)", []any{time.Now().UnixMilli(), id})
	rows, e := d.Query(ctx, query+" ORDER BY issued DESC LIMIT 100", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AgentObservation{}
	for rows.Next() {
		var o AgentObservation
		var raw string
		if e = rows.Scan(&o.ID, &o.Check, &o.Objective, &o.State, &o.ConfigurationRevision, &o.CentralRevision, &o.LocalRevision, &o.Issued, &o.Finished, &raw); e != nil {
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
