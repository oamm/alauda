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

var ErrAgentDraftConfiguration = errors.New("Approve this target in the Agent deployment ceiling or install a matching local definition.")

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

func (d *Database) installedAgentCheck(ctx context.Context, executor *health.Executor, a AgentView, target HealthCheckTarget, check string) (AgentCheck, error) {
	if err := checkAgentEnvironment(ctx, d.QueryRow, a.ID, target.EnvironmentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AgentCheck{}, ErrAgentEnvironment
		}
		return AgentCheck{}, err
	}
	if err := executor.ValidateTransport(target.Check.GetType(), target.Check.GetMetadata()); err != nil {
		return AgentCheck{}, ErrAgentPolicy
	}
	t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path,
		EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Source: "Agent"}
	base, err := health.AgentDefinition(t, a.ID, "", "")
	if err != nil || base.Objective == health.LocalHTTPVerification && !a.HTTPSupported ||
		base.Objective == health.LocalDNSVerification && !a.DNSSupported {
		return AgentCheck{}, ErrAgentCapability
	}
	candidates := a.Definitions
	if len(candidates) == 0 && a.LocalCheck != "" && (check == "" || check == a.LocalCheck) {
		var pin, name string
		if err := d.QueryRow(ctx, "SELECT local_host_pin,local_dns_name FROM monitoring_agents WHERE id=? AND local_check=?", a.ID, a.LocalCheck).Scan(&pin, &name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return AgentCheck{}, ErrAgentDraftConfiguration
			}
			return AgentCheck{}, err
		}
		if legacy, err := definitionForAgent(target, target.EnvironmentID, a.LocalCheck, pin, name); err == nil &&
			legacy.Definition.Revision() == a.Revision {
			candidates = []health.LocalDefinition{legacy.Definition}
		}
	}
	for _, def := range candidates {
		c, err := definitionForAgent(target, target.EnvironmentID, def.ID, def.HostPin, def.DNSName)
		if err != nil || def != c.Definition {
			continue
		}
		if err := d.agentDestinationGrant(ctx, executor, &c); err != nil {
			return AgentCheck{}, err
		}
		return c, nil
	}
	localID := check
	if localID == "" {
		localID = uuid.NewString()
	}
	for _, destination := range a.Destinations {
		pin, expanded := destination.Pin, destination.DNSName
		if base.Protocol == "dns" {
			pin, expanded = "", ""
		}
		c, err := definitionForAgent(target, target.EnvironmentID, localID, pin, expanded)
		if err != nil || !destination.Authorizes(c.Definition) {
			continue
		}
		c.Managed = true
		if err := d.agentDestinationGrant(ctx, executor, &c); err != nil {
			return AgentCheck{}, err
		}
		return c, nil
	}
	return AgentCheck{}, ErrAgentDraftConfiguration
}

// QueueAgentDraft uses the existing slot without claiming a scheduled interval or
// associating the observation with a monitor. The wire job carries only revisions.
func (d *Database) QueueAgentDraft(ctx context.Context, actor AdminActor, executor *health.Executor, a AgentView, target HealthCheckTarget) (string, error) {
	c, err := d.installedAgentCheck(ctx, executor, a, target, "")
	if err != nil {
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
		if _, err := lockAgentExecution(ctx, tx, a, c, "", now, true); err != nil {
			return err
		}
		if err := validateAgentGrant(ctx, tx, a.ID, c); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Expired' WHERE agent_id=? AND state IN ('Pending','Leased') AND deadline<=?", a.ID, now.UnixMilli()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM monitoring_agent_jobs WHERE agent_id=? AND draft IS NOT NULL AND deadline<? AND (leased_definition='' OR lease_execution_until<?)", a.ID, now.Add(-time.Minute).UnixMilli(), now.Add(-agentwire.ResultRetention).UnixMilli()); err != nil {
			return err
		}
		return exactlyOne(tx.ExecContext(ctx, `INSERT INTO monitoring_agent_jobs(id,agent_id,draft,config_rev,policy_rev,central_rev,objective,issued,deadline,state)
VALUES(?,?,?,?,?,?,?,?,?,'Pending') ON CONFLICT DO NOTHING`, c.DraftID, a.ID, string(data), c.Definition.Revision(), a.Policy, c.Central, c.Definition.Objective, now.UnixMilli(), now.Add(20*time.Second).UnixMilli()))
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
	if !a.hasInstalledDefinition(c.Definition) {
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

func (d *Database) WaitAgentDraft(ctx context.Context, agent, job string) (*agentwire.Report, string, error) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		var state, raw, revision string
		var deadline int64
		if err := d.QueryRow(ctx, "SELECT state,COALESCE(report,''),deadline,config_rev FROM monitoring_agent_jobs WHERE agent_id=? AND id=? AND draft IS NOT NULL", agent, job).Scan(&state, &raw, &deadline, &revision); err != nil {
			return nil, "", err
		}
		if raw != "" {
			var report agentwire.Report
			return &report, revision, json.Unmarshal([]byte(raw), &report)
		}
		if state == "Cancelled" || state == "Expired" || deadline <= time.Now().UnixMilli() {
			return nil, "", context.DeadlineExceeded
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-tick.C:
		}
	}
}

func (d *Database) CancelPendingAgentDraft(ctx context.Context, agent, job string) error {
	_, err := d.Exec(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE agent_id=? AND id=? AND draft IS NOT NULL AND state='Pending'", agent, job)
	return err
}
