package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/company/service-registry/internal/agentwire"
)

func (d *Database) RenameAgent(ctx context.Context, actor AdminActor, id, name string) error {
	if !agentwire.Label.MatchString(name) {
		return ErrAdminInvalid
	}
	return agentChange(ctx, d, actor, "AgentRenamed", id, func(tx *Tx) error {
		// Existing agents compare the enrollment name on managed renewal.
		return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET name=CASE WHEN registered=0 THEN ? ELSE name END,display_name=? WHERE id=? AND status<>'Deleted'", name, name, id))
	})
}

// DeleteAgent keeps the identity row for historical job FKs. A retained
// assigned_check is a reservation, not an active agent assignment.
func (d *Database) DeleteAgent(ctx context.Context, actor AdminActor, id, expectedCheck string, acknowledgeAssignment bool) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var name, environment, lifecycle, check string
	var active, staged sql.NullString
	var activeExpires, stagedExpires int64
	err = tx.QueryRowContext(ctx, `UPDATE monitoring_agents SET next_due=next_due WHERE id=? AND status<>'Deleted'
 RETURNING COALESCE(display_name,name),environment_id,status,COALESCE(assigned_check,''),certificate_fingerprint,certificate_expires,staged_fingerprint,staged_expires`, id).
		Scan(&name, &environment, &lifecycle, &check, &active, &activeExpires, &staged, &stagedExpires)
	if err != nil {
		return err
	}
	if check != expectedCheck {
		return ErrAdminConflict
	}
	if check != "" && !acknowledgeAssignment {
		return ErrAdminInvalid
	}
	for _, cert := range []struct {
		hash    sql.NullString
		expires int64
	}{{active, activeExpires}, {staged, stagedExpires}} {
		if cert.hash.Valid {
			if _, err := tx.ExecContext(ctx, "INSERT INTO monitoring_agent_retired_certificates(fingerprint,expires) VALUES(?,?) ON CONFLICT DO NOTHING", cert.hash.String, cert.expires); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE monitoring_agents SET status='Deleted',revoked=?,enrollment_hash=NULL,
 enrollment_receipt=NULL,enrollment_expires=0,invitation_result='',identity_hash=NULL,access_hash=NULL,access_expires=0,sequence_no=0,
	certificate_pem='',certificate_expires=0,renewal_at=0,
	staged_pem='',staged_expires=0,staged_renewal_at=0,staged_until=0,
 readiness='Restricted',next_due=0,local_check='',policy_rev='',config_rev='',executor_id='' WHERE id=?`, time.Now().Unix(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id); err != nil {
		return err
	}
	returned := 0
	if check != "" {
		returned = 1
	}
	before := map[string]any{"name": name, "environmentId": environment, "administrativeStatus": lifecycle, "assignedChecks": returned}
	after := map[string]any{"administrativeStatus": "Deleted", "checksRequiringReassignment": returned}
	if err := adminAudit(ctx, tx, actor, "AgentDeleted", "Agent", id, "Operational inventory deletion", "Success", before, after); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *Database) ChangeLegacyInvitation(ctx context.Context, actor AdminActor, id, hash string, expires, now int64) error {
	if hash == "" {
		return agentChange(ctx, d, actor, "AgentEnrollmentRevoked", id, func(tx *Tx) error {
			return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET enrollment_receipt=enrollment_hash,enrollment_hash=NULL,invitation_result='EnrollmentTokenRevoked' WHERE id=? AND identity_mode='Legacy' AND status='Enabled' AND registered=0 AND enrollment_hash IS NOT NULL", id))
		})
	}
	if expires <= now {
		return ErrAdminInvalid
	}
	err := agentChange(ctx, d, actor, "AgentEnrollmentReplaced", id, func(tx *Tx) error {
		if err := exactlyOne(tx.ExecContext(ctx, `UPDATE monitoring_agents SET status='Enabled',registered=0,heartbeat=0,revoked=0,
 readiness='Restricted',identity_hash=NULL,access_hash=NULL,enrollment_receipt=enrollment_hash,enrollment_hash=?,enrollment_expires=?,invitation_result=''
 WHERE id=? AND identity_mode='Legacy' AND (status='Revoked' OR status='Enabled' AND registered=0)`+activeAgentEnvironment, hash, expires, id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND state IN ('Pending','Leased')", id)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAdminConflict
	}
	return err
}
