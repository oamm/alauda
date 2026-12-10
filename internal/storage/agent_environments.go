package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/company/service-registry/internal/agentwire"
)

// Administrative details and lifecycle operations span the entire identity.
func appendAgentAccess(ctx context.Context, query string, args []any) (string, []any) {
	ids := environmentAccess(ctx)
	if len(ids) == 0 {
		return query, args
	}
	query += " AND EXISTS(SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=monitoring_agents.id) AND NOT EXISTS(SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=monitoring_agents.id AND m.environment_id NOT IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + "))"
	for _, id := range ids {
		args = append(args, id)
	}
	return query, args
}

const agentEnvironmentFilter = " AND EXISTS(SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=monitoring_agents.id AND m.environment_id=?)"

const checkEnvironmentSQL = "SELECT hc.environment_id FROM health_check_scope hc"

func checkAgentEnvironment(ctx context.Context, row func(context.Context, string, ...any) *sql.Row, id, env string) error {
	var one int
	return row(ctx, "SELECT 1 FROM monitoring_agent_environments m JOIN environments e ON e.id=m.environment_id WHERE m.agent_id=? AND m.environment_id=? AND e.enabled=TRUE AND e.deleted_at IS NULL", id, env).Scan(&one)
}

func checkAgentAssignmentEnvironment(ctx context.Context, tx *Tx, id, check string) error {
	var env string
	if err := tx.QueryRowContext(ctx, checkEnvironmentSQL+" WHERE hc.check_id=?", check).Scan(&env); err != nil {
		return err
	}
	return checkAgentEnvironment(ctx, tx.QueryRowContext, id, env)
}

func authorizeAgentMutation(ctx context.Context, tx *Tx, id string) error {
	if len(environmentAccess(ctx)) == 0 {
		return nil
	}
	// Serialize membership edits before evaluating the current grants in a fresh statement.
	if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status<>'Deleted'", id)); err != nil {
		return err
	}
	q, args := appendAgentAccess(ctx, "SELECT 1 FROM monitoring_agents WHERE id=?", []any{id})
	var one int
	return tx.QueryRowContext(ctx, q, args...).Scan(&one)
}

func writeAgentEnvironments(ctx context.Context, tx *Tx, id string, envs []string) error {
	if len(envs) == 0 {
		return ErrAdminInvalid
	}
	seen := map[string]bool{}
	for _, env := range envs {
		if !agentwire.ID(env) || seen[env] {
			return ErrAdminInvalid
		}
		seen[env] = true
		if ids := environmentAccess(ctx); len(ids) > 0 && !slices.Contains(ids, env) {
			return ErrAdminPermission
		}
		if err := exactlyOne(tx.ExecContext(ctx, "INSERT INTO monitoring_agent_environments(agent_id,environment_id) SELECT ?,id FROM environments WHERE id=? AND enabled=TRUE AND deleted_at IS NULL", id, env)); err != nil {
			return err
		}
	}
	return nil
}

func (d *Database) EditAgent(ctx context.Context, actor AdminActor, id, name string, envs []string, expected []string) error {
	if !agentwire.Label.MatchString(name) {
		return ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET name=CASE WHEN registered=0 THEN ? ELSE name END,display_name=? WHERE id=? AND status<>'Deleted'", name, name, id)); err != nil {
		return err
	}
	if err := authorizeAgentMutation(ctx, tx, id); err != nil {
		return err
	}
	view, err := scanAgent(tx.QueryRowContext(ctx, "SELECT "+agentColumns+" FROM monitoring_agents WHERE id=?", id))
	if err != nil {
		return err
	}
	slices.Sort(expected)
	if !slices.Equal(expected, view.Environments) {
		return ErrAdminConflict
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM monitoring_agent_environments WHERE agent_id=?", id); err != nil {
		return err
	}
	if err = writeAgentEnvironments(ctx, tx, id, envs); err != nil {
		return err
	}
	for _, check := range view.AssignedChecks {
		if err = checkAgentAssignmentEnvironment(ctx, tx, id, check); err == sql.ErrNoRows {
			return ErrAgentAssigned
		}
		if err != nil {
			return err
		}
	}
	if view.LocalCheck != "" {
		err = checkAgentAssignmentEnvironment(ctx, tx, id, view.LocalCheck)
		if err == sql.ErrNoRows {
			_, err = tx.ExecContext(ctx, "UPDATE monitoring_agents SET local_check='',readiness='Restricted',policy_rev='',config_rev='',executor_id='',local_timeout=0,local_host_pin='',local_dns_name='',local_environment='',local_definitions='' WHERE id=?", id)
		}
		if err != nil {
			return err
		}
	}
	if err = adminAudit(ctx, tx, actor, "AgentEnvironmentsUpdated", "Agent", id, "Explicit environment grants", "Success", map[string]any{"environmentIds": view.Environments}, map[string]any{"environmentIds": envs}); err != nil {
		return err
	}
	return tx.Commit()
}

func agentMutation(ctx context.Context, d *Database, actor AdminActor, action, id string, fn func(*Tx) error) error {
	return agentChange(ctx, d, actor, action, id, func(tx *Tx) error {
		if err := authorizeAgentMutation(ctx, tx, id); err != nil {
			return err
		}
		return fn(tx)
	})
}
