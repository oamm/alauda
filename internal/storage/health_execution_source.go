package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

var (
	ErrHealthCheckExecutionActive = errors.New("Wait for the active Health Check execution to finish, then save again.")
	ErrAgentEnvironment           = errors.New("The selected Agent is not authorized for this environment. Choose another execution source.")
	ErrAgentCapability            = errors.New("The selected Agent does not support this operation or authentication mode.")
	ErrAgentAssignmentUnavailable = errors.New("Choose an enabled enrolled Agent without another assignment.")
)

// The existing Agent slot is the persisted source. Configuration has no dependency
// on connectivity or a local policy revision becoming available.
func configureCheckAgent(ctx context.Context, tx *Tx, check, prior, next string, target HealthCheckTarget) error {
	if next != "" {
		if err := checkAgentEnvironment(ctx, tx.QueryRowContext, next, target.EnvironmentID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrAgentEnvironment
			}
			return err
		}
		def, err := health.AgentDefinition(health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path,
			EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Source: "Agent"}, check, "", "")
		if err != nil || !health.AgentAddress(def.Host) && !health.AgentHostname(def.Host) {
			return ErrAgentCapability
		}
		if def.Objective == health.LocalHTTPVerification {
			var supported bool
			if err = tx.QueryRowContext(ctx, "SELECT http_supported FROM monitoring_agents WHERE id=?", next).Scan(&supported); err != nil {
				return err
			}
			if !supported {
				return ErrAgentCapability
			}
		}
	}
	if prior == next {
		return nil
	}
	if prior != "" {
		if err := authorizeAgentMutation(ctx, tx, prior); err != nil {
			return err
		}
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET assigned_check=NULL,next_due=0 WHERE id=? AND assigned_check=?", prior, check)); err != nil {
			return err
		}
	}
	if next != "" {
		if err := authorizeAgentMutation(ctx, tx, next); err != nil {
			return err
		}
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET assigned_check=?,next_due=0 WHERE id=? AND status='Enabled' AND registered>0 AND assigned_check IS NULL", check, next)); err != nil {
			if errors.Is(err, ErrAdminConflict) || errors.Is(err, sql.ErrNoRows) {
				return ErrAgentAssignmentUnavailable
			}
			return err
		}
	}
	return adminAudit(ctx, tx, AdminActor{Name: secrets.ExecutionAuthority(ctx).Actor}, "health.execution_source.change", "health_check", check, "", "Success", nil, nil)
}
