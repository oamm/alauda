package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/company/service-registry/internal/agentwire"
)

type AgentCertificate struct {
	PEM            string
	Fingerprint    string
	KeyFingerprint string
	Expires        int64
	RenewalAt      int64
}

type AgentCertificatePeer struct {
	agentwire.CertificateIdentity
	Mode   string
	Status string
	Active bool
	Staged bool
}

// The certificate proof and per-request session predicates use the same row as
// disablement, environment authorization, leasing and reporting.
const activeAgentEnvironment = " AND EXISTS(SELECT 1 FROM monitoring_agent_environments m JOIN environments e ON e.id=m.environment_id WHERE m.agent_id=monitoring_agents.id AND e.enabled=TRUE AND e.deleted_at IS NULL)"
const activeAgentCertificate = " AND ((identity_mode='Legacy' AND ?='') OR (certificate_fingerprint=? AND certificate_expires>? AND identity_mode IN ('Managed','External')))"

func (d *Database) AgentCA(ctx context.Context) (pem, envelope string, err error) {
	err = d.QueryRow(ctx, "SELECT certificate_pem,key_envelope FROM monitoring_agent_ca WHERE id=1").Scan(&pem, &envelope)
	return
}

func (d *Database) CreateAgentCA(ctx context.Context, actor AdminActor, pem, envelope string) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agent_ca(id,certificate_pem,key_envelope) VALUES(1,?,?) ON CONFLICT DO NOTHING", pem, envelope))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAdminConflict
	}
	if err != nil {
		return err
	}
	if err = adminAudit(ctx, tx, actor, "AgentCAInitialized", "AgentCertificateAuthority", "managed", "Agent-only trust domain", "Success", nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Database) ManagedInvitation(ctx context.Context, hash string, now int64) (id, result string, err error) {
	return d.AgentInvitation(ctx, hash, agentwire.Managed, now)
}

func (d *Database) AgentInvitation(ctx context.Context, hash, mode string, now int64) (id, result string, err error) {
	var storedHash, status string
	var expiry int64
	err = d.QueryRow(ctx, "SELECT id,COALESCE(enrollment_hash,''),enrollment_expires,status,invitation_result FROM monitoring_agents WHERE identity_mode=? AND status<>'Deleted' AND (enrollment_hash=? OR enrollment_receipt=?)", mode, hash, hash).Scan(&id, &storedHash, &expiry, &status, &result)
	if err != nil {
		return "", "", err
	}
	if result != "" {
		return
	}
	if status != "Enabled" {
		return id, "AgentDisabled", nil
	}
	if storedHash != hash {
		return id, "EnrollmentTokenRevoked", nil
	}
	if expiry <= now {
		return id, "EnrollmentTokenExpired", nil
	}
	return id, "", nil
}

func (d *Database) EnrollManagedAgent(ctx context.Context, actor AdminActor, id, invite string, in agentwire.Enrollment, c AgentCertificate, now int64) (out agentwire.CertificateIdentity, err error) {
	err = agentChange(ctx, d, actor, "AgentCertificateIssued", id, func(tx *Tx) error {
		return tx.QueryRowContext(ctx, "UPDATE monitoring_agents SET enrollment_receipt=enrollment_hash,enrollment_hash=NULL,invitation_result='EnrollmentTokenConsumed',registered=?,certificate_fingerprint=?,certificate_key_fingerprint=?,certificate_pem=?,certificate_expires=?,renewal_at=?,hostname=?,architecture=?,version=? WHERE id=? AND enrollment_hash=? AND enrollment_expires>? AND identity_mode='Managed' AND status='Enabled' AND certificate_fingerprint IS NULL"+activeAgentEnvironment+" RETURNING id,name,environment_id",
			now, c.Fingerprint, nullIfEmptyAudit(c.KeyFingerprint), c.PEM, c.Expires, c.RenewalAt, in.Host, in.Architecture, in.Version, id, invite, now).Scan(&out.ID, &out.Name, &out.Environment)
	})
	return
}

func (d *Database) ChangeManagedInvitation(ctx context.Context, actor AdminActor, id, hash string, expires, now int64) error {
	if hash == "" {
		return agentMutation(ctx, d, actor, "AgentEnrollmentRevoked", id, func(tx *Tx) error {
			return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET enrollment_receipt=enrollment_hash,enrollment_hash=NULL,invitation_result='EnrollmentTokenRevoked' WHERE id=? AND identity_mode='Managed' AND enrollment_hash IS NOT NULL", id))
		})
	}
	return agentMutation(ctx, d, actor, "AgentEnrollmentReplaced", id, func(tx *Tx) error {
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET status='Enabled',registered=0,heartbeat=0,revoked=0,readiness='Restricted',enrollment_receipt=enrollment_hash,enrollment_hash=?,enrollment_expires=?,invitation_result='',certificate_fingerprint=NULL,certificate_key_fingerprint=NULL,certificate_pem='',certificate_expires=0,renewal_at=0,renewed_at=0,renewal_outcome='',staged_fingerprint=NULL,staged_key_fingerprint=NULL,staged_pem='',staged_until=0,access_hash=NULL WHERE id=? AND identity_mode='Managed' AND (status='Revoked' OR status='Enabled' AND (certificate_fingerprint IS NULL OR certificate_expires<=?))"+activeAgentEnvironment, hash, expires, id, now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return err
	})
}

const externalCertificateNotRetired = " AND NOT EXISTS (SELECT 1 FROM monitoring_agent_retired_certificates WHERE fingerprint=?)"

func (d *Database) RegisterExternalAgent(ctx context.Context, actor AdminActor, id, name, env string, c AgentCertificate, now int64, additional ...string) error {
	return agentChange(ctx, d, actor, "AgentExternalCertificateRegistered", id, func(tx *Tx) error {
		if err := exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agents(id,name,environment_id,enrollment_expires,registered,identity_mode,certificate_fingerprint,certificate_key_fingerprint,certificate_pem,certificate_expires) SELECT ?,?,id,0,?,'External',?,?,?,? FROM environments WHERE id=? AND enabled=TRUE AND deleted_at IS NULL"+externalCertificateNotRetired+" ON CONFLICT DO NOTHING", id, name, now, c.Fingerprint, nullIfEmptyAudit(c.KeyFingerprint), c.PEM, c.Expires, env, c.Fingerprint)); err != nil {
			return err
		}
		return writeAgentEnvironments(ctx, tx, id, append([]string{env}, additional...))
	})
}

func (d *Database) ReplaceExternalAgentCertificate(ctx context.Context, actor AdminActor, id string, c AgentCertificate, now int64, recoverRevoked bool) error {
	return agentMutation(ctx, d, actor, "AgentExternalCertificateReplaced", id, func(tx *Tx) error {
		var previous string
		var expires int64
		// Lock the current identity before retiring it and registering the replacement.
		err := tx.QueryRowContext(ctx, "UPDATE monitoring_agents SET readiness=readiness WHERE id=? AND identity_mode='External' AND (status IN ('Enabled','Disabled') OR (status='Revoked' AND ?)) AND certificate_fingerprint<>?"+activeAgentEnvironment+" RETURNING certificate_fingerprint,certificate_expires", id, recoverRevoked, c.Fingerprint).Scan(&previous, &expires)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO monitoring_agent_retired_certificates(fingerprint,expires) VALUES(?,?) ON CONFLICT DO NOTHING", previous, expires); err != nil {
			return err
		}
		if err = exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET certificate_fingerprint=?,certificate_key_fingerprint=?,certificate_pem=?,certificate_expires=?,registered=?,access_hash=NULL,heartbeat=0,readiness='Restricted',status=CASE WHEN status='Revoked' THEN 'Enabled' ELSE status END,revoked=0 WHERE id=? AND NOT EXISTS (SELECT 1 FROM monitoring_agents WHERE certificate_fingerprint=?)"+externalCertificateNotRetired, c.Fingerprint, nullIfEmptyAudit(c.KeyFingerprint), c.PEM, c.Expires, now, id, c.Fingerprint, c.Fingerprint)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return err
	})
}

func (d *Database) AgentPeer(ctx context.Context, fingerprint string, now int64) (a AgentCertificatePeer, err error) {
	err = d.QueryRow(ctx, "SELECT id,name,environment_id,identity_mode,status,renewal_at,COALESCE(certificate_fingerprint=? AND certificate_expires>?,FALSE), COALESCE(staged_fingerprint=? AND staged_until>?,FALSE) FROM monitoring_agents WHERE (certificate_fingerprint=? OR staged_fingerprint=?)"+activeAgentEnvironment,
		fingerprint, now, fingerprint, now, fingerprint, fingerprint).Scan(&a.ID, &a.Name, &a.Environment, &a.Mode, &a.Status, &a.RenewalAt, &a.Active, &a.Staged)
	return
}

func (d *Database) AgentCertificateToken(ctx context.Context, id, fingerprint, access string, expires, now int64) error {
	return exactlyOne(d.Exec(ctx, "UPDATE monitoring_agents SET access_hash=?,access_expires=?,sequence_no=0 WHERE id=? AND status='Enabled'"+activeAgentCertificate+activeAgentEnvironment, access, expires, id, fingerprint, fingerprint, now))
}

func (d *Database) StageAgentCertificate(ctx context.Context, actor AdminActor, id, current string, replacement AgentCertificate, until, now int64) error {
	return agentChange(ctx, d, actor, "AgentCertificateRenewalIssued", id, func(tx *Tx) error {
		return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET staged_fingerprint=?,staged_key_fingerprint=?,staged_pem=?,staged_expires=?,staged_renewal_at=?,staged_until=?,renewal_outcome='Awaiting activation' WHERE id=? AND identity_mode='Managed' AND status='Enabled' AND certificate_fingerprint=? AND certificate_expires>? AND renewal_at<=? AND staged_until<=?"+activeAgentEnvironment, replacement.Fingerprint, nullIfEmptyAudit(replacement.KeyFingerprint), replacement.PEM, replacement.Expires, replacement.RenewalAt, until, id, current, now, now, now))
	})
}

func (d *Database) ActivateAgentCertificate(ctx context.Context, actor AdminActor, id, fingerprint string, now int64) error {
	return agentChange(ctx, d, actor, "AgentCertificateRenewed", id, func(tx *Tx) error {
		return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET certificate_fingerprint=staged_fingerprint,certificate_key_fingerprint=staged_key_fingerprint,certificate_pem=staged_pem,certificate_expires=staged_expires,renewal_at=staged_renewal_at,renewed_at=?,renewal_outcome='Renewed',staged_fingerprint=NULL,staged_key_fingerprint=NULL,staged_pem='',staged_until=0,access_hash=NULL WHERE id=? AND identity_mode='Managed' AND status='Enabled' AND staged_fingerprint=? AND staged_until>?"+activeAgentEnvironment, now, id, fingerprint, now))
	})
}

func (d *Database) AgentPublicCertificate(ctx context.Context, id string) (string, error) {
	var cert string
	q, args := appendAgentAccess(ctx, "SELECT certificate_pem FROM monitoring_agents WHERE id=? AND status<>'Deleted' AND certificate_pem<>''", []any{id})
	err := d.QueryRow(ctx, q, args...).Scan(&cert)
	return cert, err
}

func (d *Database) CertificateCounts(ctx context.Context) (map[string]int, error) {
	now := time.Now().Unix()
	q, args := appendAgentAccess(ctx, "SELECT COUNT(CASE WHEN status<>'Revoked' AND certificate_expires>? THEN 1 END),COUNT(CASE WHEN status<>'Revoked' AND certificate_expires>? AND certificate_expires<=? THEN 1 END),COUNT(CASE WHEN status<>'Revoked' AND certificate_expires BETWEEN 1 AND ? THEN 1 END),COUNT(CASE WHEN status='Revoked' AND identity_mode<>'Legacy' THEN 1 END),COUNT(CASE WHEN status='Enabled' AND enrollment_hash IS NOT NULL AND enrollment_expires>? AND identity_mode='Managed' THEN 1 END) FROM monitoring_agents WHERE status<>'Deleted'", []any{now, now, now + 7*86400, now, now})
	var valid, expiring, expired, revoked, pending int
	err := d.QueryRow(ctx, q, args...).Scan(&valid, &expiring, &expired, &revoked, &pending)
	return map[string]int{"valid": valid, "expiring": expiring, "expired": expired, "revoked": revoked, "pending": pending}, err
}

// Store only the latest outcome and audit changes, so repeat failures do not
// create a stream of duplicate audit rows.
func (d *Database) RecordAgentRenewalFailure(ctx context.Context, actor AdminActor, id, fingerprint, outcome string) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET renewal_outcome=? WHERE id=? AND identity_mode='Managed' AND status='Enabled' AND certificate_fingerprint=? AND renewal_outcome<>?", outcome, id, fingerprint, outcome))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = adminAudit(ctx, tx, actor, "AgentCertificateRenewalFailed", "Agent", id, outcome, "Failure", nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordAgentCertificateDeployment stores only public trust fingerprints and
// effective policy. It writes one audit entry per effective change.
func (d *Database) RecordAgentCertificateDeployment(ctx context.Context, managed, external bool, fingerprints []string, lifetime, renewal, enrollment int) error {
	entry := struct {
		Managed                  bool
		External                 bool
		ExternalRootFingerprints []string
		LifetimeHours            int
		RenewalHours             int
		EnrollmentMinutes        int
	}{managed, external, fingerprints, lifetime, renewal, enrollment}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const key = "agent-certificate-deployment"
	if !managed && !external {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM application_settings WHERE setting_key=?)", key).Scan(&exists); err != nil || !exists {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO application_settings(setting_key,document,revision) VALUES(?,?,1) ON CONFLICT(setting_key) DO UPDATE SET document=excluded.document,revision=application_settings.revision+1 WHERE application_settings.document<>excluded.document", key, string(raw))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: "deployment"}, "AgentCertificateDeploymentChanged", "AgentCertificateAuthority", "deployment", "Effective agent certificate trust and policy", "Success", nil, entry); err != nil {
		return err
	}
	return tx.Commit()
}
