package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/google/uuid"
)

var ErrMonitorNotSynchronized = errors.New("Wait for the Agent to apply the current monitor revision and network authorization.")
var ErrAgentQueueFull = errors.New("The Agent has too many pending execution requests. Retry after it processes those requests.")

const (
	executionRequestTTL       = 5 * time.Minute
	executionRequestRetention = 7 * 24 * time.Hour
)

func (d *Database) PendingExecutionStats(ctx context.Context, now time.Time) (int, time.Duration, error) {
	var depth int
	var oldest sql.NullInt64
	err := d.QueryRow(ctx, `SELECT COUNT(*),MIN(requested_at) FROM monitoring_agent_jobs
		WHERE request_kind<>'' AND state='Pending' AND deadline>?`, now.UnixMilli()).Scan(&depth, &oldest)
	if err != nil || !oldest.Valid {
		return depth, 0, err
	}
	return depth, max(0, now.Sub(time.UnixMilli(oldest.Int64))), nil
}

func (d *Database) SetAgentRequestPoll(ctx context.Context, actor AdminActor, id string, seconds int) error {
	if seconds != 0 && !(agentwire.RuntimeSettings{RequestPollSeconds: seconds}).Valid() {
		return ErrAdminInvalid
	}
	return agentChange(ctx, d, actor, "AgentRuntimeChanged", id, func(tx *Tx) error {
		if err := authorizeAgentMutation(ctx, tx, id); err != nil {
			return err
		}
		return exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET request_poll_seconds=? WHERE id=?", seconds, id))
	})
}

func (d *Database) AcquireAgentPoll(ctx context.Context, id, access string, schedule bool) error {
	column := "next_request_poll_ms"
	if schedule {
		column = "next_schedule_poll_ms"
	}
	now := time.Now().UnixMilli()
	return exactlyOne(d.Exec(ctx, "UPDATE monitoring_agents SET "+column+"=? WHERE id=? AND access_hash=? AND status='Enabled' AND "+column+"<=?",
		now+2000, id, access, now))
}

func (d *Database) QueueAgentExecution(ctx context.Context, actor AdminActor, a AgentView, c AgentCheck, revision, key string) (string, error) {
	if len(revision) == 0 || len(revision) > 64 || key != "" && !agentwire.ID(key) {
		return "", ErrAdminInvalid
	}
	id := uuid.NewString()
	err := agentChange(ctx, d, actor, "AgentExecutionRequested", id, func(tx *Tx) error {
		now := time.Now()
		if err := lockCheckSource(ctx, tx, c.savedID()); err != nil {
			return err
		}
		if err := authorizeAgentMutation(ctx, tx, a.ID); err != nil {
			return err
		}
		if _, err := lockAgentExecution(ctx, tx, a, c, "", now, true); err != nil {
			return err
		}
		if key != "" {
			var existing, agent, check, savedRevision string
			err := tx.QueryRowContext(ctx, `SELECT id,agent_id,check_id,required_revision FROM monitoring_agent_jobs WHERE requester_id=? AND idempotency_key=?`, actor.ID, key).Scan(&existing, &agent, &check, &savedRevision)
			if err == nil {
				if agent != a.ID || check != c.savedID() || savedRevision != revision {
					return ErrAdminConflict
				}
				id = existing
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if err := validateAgentGrant(ctx, tx, a.ID, c); err != nil {
			return err
		}
		var pending int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM monitoring_agent_jobs WHERE agent_id=? AND request_kind<>'' AND state='Pending' AND deadline>?`, a.ID, now.UnixMilli()).Scan(&pending); err != nil {
			return err
		}
		if pending >= 32 {
			return ErrAgentQueueFull
		}
		deadline := now.Add(executionRequestTTL).UnixMilli()
		inserted, err := tx.ExecContext(ctx, `INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state,
			request_kind,request_environment,request_resource_name,requested_by,requester_id,requested_at,request_expires,required_revision,idempotency_key)
			SELECT ?,?,?,?,?,?,?,?,?,'Pending','HealthCheck',?,h.name,?,?,?,?,?,? FROM health_checks h
			JOIN monitoring_agent_applied_checks p ON p.check_id=h.id AND p.agent_id=h.execution_agent_id
			JOIN monitoring_agents a ON a.id=h.execution_agent_id
			WHERE h.id=? AND h.execution_agent_id=? AND h.enabled=TRUE AND h.deleted_at IS NULL AND h.updated_at=?
			AND p.revision=h.updated_at AND p.policy_revision=? AND a.applied_schedule_until>? AND a.schedule_error=''
			AND EXISTS(SELECT 1 FROM monitoring_agent_schedule_snapshots s WHERE s.agent_id=a.id
				AND s.revision=a.applied_schedule_revision AND s.local_policy=a.policy_rev)`,
			id, a.ID, c.savedID(), c.Definition.Revision(), a.Policy, c.Central, c.Definition.Objective, now.UnixMilli(), deadline,
			c.Definition.Environment, actor.Name, actor.ID, now.UnixMilli(), deadline, revision, key, c.savedID(), a.ID, revision, c.Central, now.UnixMilli())
		if err != nil {
			return err
		}
		if count, err := inserted.RowsAffected(); err != nil || count != 1 {
			return errors.Join(ErrMonitorNotSynchronized, err)
		}
		return nil
	})
	return id, err
}

type ExecutionRequest struct {
	ID               string            `json:"id"`
	Operation        string            `json:"operation"`
	Agent            string            `json:"agentId"`
	Environment      string            `json:"environmentId"`
	Check            string            `json:"healthCheckId"`
	Resource         string            `json:"resourceName"`
	Revision         string            `json:"requiredRevision"`
	Requester        string            `json:"requestedBy"`
	Created          int64             `json:"createdAtMs"`
	Expires          int64             `json:"expiresAtMs"`
	Claimed          int64             `json:"claimedAtMs,omitempty"`
	Started          int64             `json:"startedAtMs,omitempty"`
	Finished         int64             `json:"finishedAtMs,omitempty"`
	Status           string            `json:"status"`
	Attempts         int               `json:"attemptCount"`
	Reason           string            `json:"reasonCode,omitempty"`
	Policy           string            `json:"policyRevision"`
	DeploymentPolicy string            `json:"deploymentPolicyRevision"`
	Result           *agentwire.Report `json:"result,omitempty"`
}

type ExecutionRequestFilter struct {
	ID, Agent, Environment, Status, Search string
	From, To                               int64
	Limit, Offset                          int
}

const executionStatusSQL = `CASE WHEN j.state IN ('Pending','Leased','Running') AND j.deadline<=? THEN 'Expired' WHEN j.state='Leased' THEN 'Claimed' ELSE j.state END`

func executionRequestScope(ctx context.Context, filter ExecutionRequestFilter, now int64) (string, []any) {
	query, args := appendEnvironmentAccess(ctx, " FROM monitoring_agent_jobs j JOIN monitoring_agents ON monitoring_agents.id=j.agent_id WHERE j.request_kind<>''", "j.request_environment", []any{now})
	query, args = appendAgentAccess(ctx, query, args)
	for _, p := range [][2]string{{"j.id", filter.ID}, {"j.agent_id", filter.Agent}, {"j.request_environment", filter.Environment}} {
		if p[1] != "" {
			query += " AND " + p[0] + "=?"
			args = append(args, p[1])
		}
	}
	if filter.Status != "" {
		query += " AND (" + executionStatusSQL + ")=?"
		args = append(args, now, filter.Status)
	}
	if filter.Search != "" {
		value := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(filter.Search)) + "%"
		query += " AND (LOWER(j.id) LIKE ? ESCAPE '!' OR LOWER(j.request_resource_name) LIKE ? ESCAPE '!')"
		args = append(args, value, value)
	}
	if filter.From > 0 {
		query += " AND j.requested_at>=?"
		args = append(args, filter.From)
	}
	if filter.To > 0 {
		query += " AND j.requested_at<=?"
		args = append(args, filter.To)
	}
	return query, args
}

func (d *Database) ExecutionRequests(ctx context.Context, filter ExecutionRequestFilter) ([]ExecutionRequest, error) {
	scope, args := executionRequestScope(ctx, filter, time.Now().UnixMilli())
	query := `SELECT j.id,j.request_kind,j.agent_id,j.request_environment,j.check_id,j.request_resource_name,j.required_revision,j.requested_by,
		j.requested_at AS requested_ms,j.request_expires,CASE WHEN j.leased_definition<>'' THEN j.issued ELSE 0 END,j.started,COALESCE(j.finished,0),
		` + executionStatusSQL + `,j.rejection,j.central_rev,j.policy_rev,COALESCE(j.report,'')` + scope
	args = append(args, max(1, min(filter.Limit, 101)), filter.Offset)
	rows, err := d.Query(ctx, query+" ORDER BY requested_ms DESC,j.id DESC LIMIT ? OFFSET ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExecutionRequest{}
	for rows.Next() {
		var x ExecutionRequest
		var raw string
		if err := rows.Scan(&x.ID, &x.Operation, &x.Agent, &x.Environment, &x.Check, &x.Resource, &x.Revision, &x.Requester,
			&x.Created, &x.Expires, &x.Claimed, &x.Started, &x.Finished, &x.Status, &x.Reason, &x.Policy, &x.DeploymentPolicy, &raw); err != nil {
			return nil, err
		}
		if x.Claimed != 0 {
			x.Attempts = 1
		}
		if x.Status == "Expired" && x.Reason == "" {
			x.Reason = "AgentExecutionRequestExpired"
		}
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &x.Result); err != nil {
				return nil, err
			}
			x.Reason = x.Result.Code
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (d *Database) ExecutionRequestCounts(ctx context.Context, filter ExecutionRequestFilter) (map[string]int, error) {
	scope, args := executionRequestScope(ctx, filter, time.Now().UnixMilli())
	rows, err := d.Query(ctx, "SELECT state,COUNT(*) FROM (SELECT "+executionStatusSQL+" AS state"+scope+") scoped GROUP BY state", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, rows.Err()
}

func (d *Database) CancelExecutionRequest(ctx context.Context, actor AdminActor, id string) error {
	return agentChange(ctx, d, actor, "AgentExecutionRequestCancelled", id, func(tx *Tx) error {
		now := time.Now().UnixMilli()
		query, args := appendEnvironmentAccess(ctx, `SELECT agent_id FROM monitoring_agent_jobs
			WHERE id=? AND request_kind<>'' AND state='Pending' AND deadline>?`, "request_environment", []any{id, now})
		var agent string
		if err := tx.QueryRowContext(ctx, query, args...).Scan(&agent); err != nil {
			return err
		}
		if err := authorizeAgentMutation(ctx, tx, agent); err != nil {
			return err
		}
		return exactlyOne(tx.ExecContext(ctx, `UPDATE monitoring_agent_jobs SET state='Cancelled',finished=?
			WHERE id=? AND agent_id=? AND request_kind<>'' AND state='Pending' AND deadline>?`, now, id, agent, now))
	})
}

func (d *Database) StartExecutionRequest(ctx context.Context, id, access, job string) error {
	if !agentwire.ID(job) {
		return ErrAdminInvalid
	}
	now := time.Now().UnixMilli()
	err := exactlyOne(d.Exec(ctx, `UPDATE monitoring_agent_jobs SET state='Running',started=CASE WHEN started=0 THEN ? ELSE started END
		WHERE id=? AND agent_id=? AND request_kind<>''
		AND state IN ('Leased','Running') AND lease_execution_until>?
		AND EXISTS(SELECT 1 FROM monitoring_agents a JOIN monitoring_agent_environments e ON e.agent_id=a.id
			JOIN monitoring_agent_applied_checks p ON p.agent_id=a.id
			WHERE a.id=? AND a.status='Enabled' AND a.access_hash=? AND a.policy_rev=monitoring_agent_jobs.policy_rev
			AND e.environment_id=monitoring_agent_jobs.request_environment AND p.check_id=monitoring_agent_jobs.check_id
			AND p.revision=monitoring_agent_jobs.required_revision AND p.policy_revision=monitoring_agent_jobs.central_rev
			AND a.applied_schedule_until>? AND a.schedule_error=''
			AND EXISTS(SELECT 1 FROM monitoring_agent_schedule_snapshots s WHERE s.agent_id=a.id
				AND s.revision=a.applied_schedule_revision AND s.local_policy=a.policy_rev))
		AND EXISTS(SELECT 1 FROM health_checks h JOIN health_check_scope s ON s.check_id=h.id
			WHERE h.id=monitoring_agent_jobs.check_id AND h.execution_agent_id=? AND h.enabled=TRUE AND h.deleted_at IS NULL
			AND h.updated_at=monitoring_agent_jobs.required_revision AND s.environment_id=monitoring_agent_jobs.request_environment)
		AND EXISTS(SELECT 1 FROM network_policy_revision WHERE id=1 AND CAST(version AS TEXT)=monitoring_agent_jobs.central_rev)`, now, job, id, now, id, access, now, id))
	if errors.Is(err, sql.ErrNoRows) {
		if rejectErr := d.DeclineExecutionRequest(ctx, id, access, job, "AgentConfigurationChanged"); rejectErr != nil && !errors.Is(rejectErr, sql.ErrNoRows) {
			return rejectErr
		}
		return ErrMonitorNotSynchronized
	}
	return err
}

func (d *Database) DeclineExecutionRequest(ctx context.Context, agent, access, job, reason string) error {
	state := "Rejected"
	switch reason {
	case "AgentConfigurationChanged":
	case "AgentResultStorageUnavailable":
		state = "Failed"
	default:
		return ErrAdminInvalid
	}
	if !agentwire.ID(job) {
		return ErrAdminInvalid
	}
	now := time.Now().UnixMilli()
	return exactlyOne(d.Exec(ctx, `UPDATE monitoring_agent_jobs SET state=?,finished=?,rejection=?
		WHERE id=? AND agent_id=? AND request_kind<>'' AND state='Leased' AND lease_execution_until>?
		AND EXISTS(SELECT 1 FROM monitoring_agents WHERE id=? AND status='Enabled' AND access_hash=?)`, state, now, reason, job, agent, now, agent, access))
}

func (d *Database) RejectStaleExecutionRequests(ctx context.Context, a AgentView) error {
	now := time.Now().UnixMilli()
	_, err := d.Exec(ctx, `UPDATE monitoring_agent_jobs SET state='Rejected',finished=?,rejection='AgentConfigurationChanged'
		WHERE agent_id=? AND request_kind<>'' AND state='Pending' AND deadline>?
		AND (policy_rev<>? OR NOT EXISTS(SELECT 1 FROM network_policy_revision WHERE id=1 AND CAST(version AS TEXT)=monitoring_agent_jobs.central_rev)
		OR NOT EXISTS(SELECT 1 FROM health_checks WHERE id=monitoring_agent_jobs.check_id AND execution_agent_id=? AND enabled=TRUE AND deleted_at IS NULL AND updated_at=monitoring_agent_jobs.required_revision))`, now, a.ID, now, a.Policy, a.ID)
	return err
}

func pruneExecutionRequests(ctx context.Context, tx *Tx, agent string, now time.Time) error {
	// A request remains addressable past the maximum delayed-result window.
	_, err := tx.ExecContext(ctx, `DELETE FROM monitoring_agent_jobs WHERE id IN (
		SELECT id FROM monitoring_agent_jobs WHERE agent_id=? AND request_kind<>'' AND deadline<?
		ORDER BY deadline LIMIT 128)`, agent, now.Add(-executionRequestRetention).UnixMilli())
	return err
}
