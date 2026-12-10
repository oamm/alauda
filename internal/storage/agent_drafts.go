package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

var ErrAgentDraftConfiguration = errors.New("Install a local Agent definition that matches the draft target, environment and operation before testing.")

func (d *Database) agentDestinationGrant(ctx context.Context, executor *health.Executor, c *AgentCheck) error {
	def := c.Definition
	scope := def.AgentScope()
	var decision health.NetworkDecision
	var err error
	if def.HostPin != "" {
		decision, err = executor.EvaluateAgentDNS(ctx, scope, def.HostPin, def.DNSName)
	} else {
		decision, err = executor.EvaluatePolicy(ctx, scope)
	}
	if err != nil || decision.Decision != "Allowed" {
		return ErrAgentPolicy
	}
	c.Central = decision.Version
	if decision.GrantExpiresAt != nil {
		c.grantExpiresAt = *decision.GrantExpiresAt
	}
	return nil
}

// QueueAgentDraft uses the existing slot without claiming a scheduled interval or
// associating the observation with a monitor. The wire job carries only revisions.
func (d *Database) QueueAgentDraft(ctx context.Context, actor AdminActor, executor *health.Executor, a AgentView, target HealthCheckTarget) (string, error) {
	if err := checkAgentEnvironment(ctx, d.QueryRow, a.ID, target.EnvironmentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrAgentEnvironment
		}
		return "", err
	}
	var pin, name, localEnv string
	if err := d.QueryRow(ctx, "SELECT local_host_pin,local_dns_name,local_environment FROM monitoring_agents WHERE id=? AND local_check=?", a.ID, a.LocalCheck).Scan(&pin, &name, &localEnv); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrAgentDraftConfiguration
		}
		return "", err
	}
	if a.LocalCheck == "" || localEnv != "" && localEnv != target.EnvironmentID {
		return "", ErrAgentDraftConfiguration
	}
	if err := executor.ValidateTransport(target.Check.GetType(), target.Check.GetMetadata()); err != nil {
		return "", ErrAgentPolicy
	}
	operation, err := health.AgentDefinition(health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path,
		EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Source: "Agent"}, a.LocalCheck, "", "")
	if err != nil || operation.Objective == health.LocalHTTPVerification && !a.HTTPSupported {
		return "", ErrAgentCapability
	}
	c, err := definitionForAgent(target, target.EnvironmentID, a.LocalCheck, pin, name)
	if err != nil || c.Definition.Revision() != a.Revision {
		return "", ErrAgentDraftConfiguration
	}
	if err = d.agentDestinationGrant(ctx, executor, &c); err != nil {
		return "", err
	}
	c.DraftID = uuid.NewString()
	data, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	now := time.Now()
	err = agentChange(ctx, d, actor, "AgentDraftRequested", c.DraftID, func(tx *Tx) error {
		if err := authorizeAgentMutation(ctx, tx, a.ID); err != nil {
			return err
		}
		if err := exactlyOne(tx.ExecContext(ctx, `UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled'
 AND readiness='Ready' AND heartbeat>? AND local_check=? AND config_rev=? AND policy_rev=? AND local_host_pin=? AND local_dns_name=?`,
			a.ID, now.Unix()-agentHeartbeatWindow, a.LocalCheck, a.Revision, a.Policy, pin, name)); err != nil {
			return err
		}
		if err := validateAgentGrant(ctx, tx, a.ID, c); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Pending','Leased') AND deadline<=?", a.ID, now.UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NOT NULL AND deadline<?", a.ID, now.Add(-time.Minute).UnixMilli()); err != nil {
			return err
		}
		return exactlyOne(tx.ExecContext(ctx, `INSERT INTO monitoring_agent_jobs(id,agent_id,draft,config_rev,policy_rev,central_rev,objective,issued,deadline,state)
VALUES(?,?,?,?,?,?,?,?,?,'Pending') ON CONFLICT DO NOTHING`, c.DraftID, a.ID, string(data), a.Revision, a.Policy, c.Central, c.Definition.Objective, now.UnixMilli(), now.Add(20*time.Second).UnixMilli()))
	})
	return c.DraftID, err
}

// AgentDraft reauthorizes the exact installed definition. Only the selected
// authenticated Agent can fetch its bounded pending or leased draft.
func (d *Database) AgentDraft(ctx context.Context, executor *health.Executor, a AgentView, id string) (AgentCheck, error) {
	var c AgentCheck
	query := "SELECT draft,central_rev FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NOT NULL AND deadline>?"
	args := []any{a.ID, time.Now().UnixMilli()}
	if id == "" {
		query += " AND state='Pending'"
	} else {
		query += " AND id=?"
		args = append(args, id)
	}
	var raw, central string
	if err := d.QueryRow(ctx, query, args...).Scan(&raw, &central); err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, err
	}
	if c.Definition.ID != a.LocalCheck || c.Definition.Revision() != a.Revision {
		return c, ErrAgentDraftConfiguration
	}
	if err := checkAgentEnvironment(ctx, d.QueryRow, a.ID, c.Definition.Environment); err != nil {
		return c, err
	}
	if err := d.agentDestinationGrant(ctx, executor, &c); err != nil {
		return c, err
	}
	if c.Central != central {
		return c, ErrAgentPolicy
	}
	return c, nil
}

func (d *Database) WaitAgentDraft(ctx context.Context, agent, job string) (*agentwire.Report, error) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		var state, raw string
		var deadline int64
		if err := d.QueryRow(ctx, "SELECT state,COALESCE(report,''),deadline FROM monitoring_agent_jobs WHERE agent_id=? AND id=? AND draft IS NOT NULL", agent, job).Scan(&state, &raw, &deadline); err != nil {
			return nil, err
		}
		if raw != "" {
			var report agentwire.Report
			return &report, json.Unmarshal([]byte(raw), &report)
		}
		if state == "Cancelled" || state == "Expired" || deadline <= time.Now().UnixMilli() {
			return nil, context.DeadlineExceeded
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

func (d *Database) CancelPendingAgentDraft(ctx context.Context, agent, job string) error {
	_, err := d.Exec(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND id=? AND draft IS NOT NULL AND state='Pending'", agent, job)
	return err
}
