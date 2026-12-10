package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/company/service-registry/internal/agentwire"
)

// AcknowledgeAgentSchedule records the exact monitor revisions in a grant issued
// to the authenticated Agent. A telemetry digest by itself confers no authority.
func (d *Database) AcknowledgeAgentSchedule(ctx context.Context, id, access string, ack agentwire.ScheduleAcknowledgement) error {
	if !agentwire.ID(ack.Grant) || !agentwire.Digest.MatchString(ack.Revision) ||
		ack.Error != "" && ack.Error != "AgentConfigurationOutsideDeploymentPolicy" && ack.Error != "AgentConfigurationRejected" {
		return ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND access_hash=?", id, access)); err != nil {
		return err
	}
	var old, current, raw string
	var lastIssued, issued, expires int64
	var poll int
	err = tx.QueryRowContext(ctx, `SELECT a.applied_schedule_revision,a.applied_schedule_issued,a.sync_status,
		g.issued,g.expires,s.checks_json,s.request_poll_seconds FROM monitoring_agents a
		JOIN monitoring_agent_schedule_grants g ON g.agent_id=a.id
		JOIN monitoring_agent_schedule_snapshots s ON s.agent_id=a.id AND s.revision=g.revision
		WHERE a.id=? AND g.id=? AND g.revision=? AND g.expires>? AND s.local_policy=a.policy_rev AND s.request_poll_seconds>0`,
		id, ack.Grant, ack.Revision, time.Now().UnixMilli()).Scan(&old, &lastIssued, &current, &issued, &expires, &raw, &poll)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAdminConflict
	}
	if err != nil {
		return err
	}
	var desired agentwire.ScheduleStatus
	if err := json.Unmarshal([]byte(current), &desired); err != nil {
		return err
	}
	if issued < lastIssued || desired.Desired != ack.Revision {
		return ErrAdminConflict
	}
	if ack.Error != "" {
		if issued == lastIssued {
			return ErrAdminConflict
		}
		if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agents SET schedule_error=? WHERE id=?", ack.Error, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	if issued == lastIssued && old == ack.Revision {
		return tx.Commit()
	}
	now := time.Now().UnixMilli()
	if old != ack.Revision {
		var checks []agentwire.ScheduledCheck
		if err := json.Unmarshal([]byte(raw), &checks); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM monitoring_agent_applied_checks WHERE agent_id=?", id); err != nil {
			return err
		}
		for _, check := range checks {
			if _, err := tx.ExecContext(ctx, `INSERT INTO monitoring_agent_applied_checks(agent_id,check_id,revision,policy_revision,applied_at)
				VALUES (?,?,?,?,?)`, id, check.ID, check.Revision, check.Policy, now); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE monitoring_agents SET applied_schedule_revision=?,applied_schedule_issued=?,
		applied_schedule_at=?,applied_schedule_until=?,applied_request_poll_seconds=?,schedule_error='' WHERE id=?`, ack.Revision, issued, now, expires, poll, id); err != nil {
		return err
	}
	return tx.Commit()
}

type AgentMonitorSync struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Environment string `json:"environmentId"`
	Protocol    string `json:"protocol"`
	Desired     string `json:"desiredRevision"`
	Applied     string `json:"appliedRevision"`
	AppliedAt   int64  `json:"appliedAtMs,omitempty"`
	Status      string `json:"status"`
	Reason      string `json:"reasonCode,omitempty"`
}

const agentMonitorSynchronizationSQL = `CASE
	WHEN hc.execution_agent_id IS NULL OR (NOT hc.enabled AND applied.revision IS NULL) THEN 'Not applicable'
	WHEN issue.reason IS NOT NULL OR (agent.schedule_error<>'' AND (COALESCE(applied.revision,'')<>hc.updated_at OR COALESCE(applied.policy_revision,'')<>CAST(policy.version AS TEXT))) THEN 'Failed'
	WHEN applied.revision IS NULL THEN 'Pending'
	WHEN applied.revision<>hc.updated_at OR applied.policy_revision<>CAST(policy.version AS TEXT)
	OR COALESCE(snapshot.local_policy,'')<>agent.policy_rev
	OR agent.applied_schedule_until<=1000*CAST(strftime('%s','now') AS BIGINT) THEN 'Outdated'
	ELSE 'Synchronized' END`

const agentMonitorSyncJoins = `
	JOIN network_policy_revision policy ON policy.id=1
	LEFT JOIN monitoring_agent_applied_checks applied ON applied.agent_id=agent.id AND applied.check_id=hc.id
	LEFT JOIN monitoring_agent_schedule_snapshots snapshot ON snapshot.agent_id=agent.id AND snapshot.revision=agent.applied_schedule_revision
	LEFT JOIN monitoring_agent_check_issues issue ON issue.agent_id=agent.id AND issue.check_id=hc.id AND issue.revision=hc.updated_at`

func (d *Database) AgentMonitorSynchronization(ctx context.Context, agent string) ([]AgentMonitorSync, error) {
	query, args := appendEnvironmentAccess(ctx, `SELECT hc.id,hc.name,s.environment_id,hc.type,hc.updated_at,COALESCE(applied.revision,''),
		COALESCE(applied.applied_at,0),`+agentMonitorSynchronizationSQL+`,COALESCE(issue.reason,'')
		FROM health_checks hc JOIN health_check_scope s ON s.check_id=hc.id
		JOIN monitoring_agents agent ON agent.id=hc.execution_agent_id`+agentMonitorSyncJoins+`
		WHERE agent.id=? AND hc.deleted_at IS NULL`, "s.environment_id", []any{agent})
	rows, err := d.Query(ctx, query+" ORDER BY hc.id LIMIT 128", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []AgentMonitorSync{}
	for rows.Next() {
		var monitor AgentMonitorSync
		if err := rows.Scan(&monitor.ID, &monitor.Name, &monitor.Environment, &monitor.Protocol, &monitor.Desired, &monitor.Applied, &monitor.AppliedAt,
			&monitor.Status, &monitor.Reason); err != nil {
			return nil, err
		}
		list = append(list, monitor)
	}
	return list, rows.Err()
}
