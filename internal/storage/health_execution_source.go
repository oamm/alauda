package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

var (
	ErrHealthCheckExecutionActive = errors.New("Wait for the active Health Check execution to finish, then save again.")
	ErrAgentEnvironment           = errors.New("The selected Agent is not authorized for this environment. Choose another execution source.")
	ErrAgentCapability            = errors.New("The selected Agent does not support this operation or authentication mode.")
	ErrAgentAssignmentUnavailable = errors.New("Choose an enabled enrolled Agent.")
)

// The monitor owns its execution source and schedule. Submission still takes the Agent lease.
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
		if def.Objective == health.LocalHTTPVerification || def.Objective == health.LocalDNSVerification {
			var http, dns bool
			if err = tx.QueryRowContext(ctx, "SELECT http_supported,dns_supported FROM monitoring_agents WHERE id=?", next).Scan(&http, &dns); err != nil {
				return err
			}
			if def.Objective == health.LocalHTTPVerification && !http || def.Objective == health.LocalDNSVerification && !dns {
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
	}
	if next != "" {
		if err := authorizeAgentMutation(ctx, tx, next); err != nil {
			return err
		}
		if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND registered>0", next)); err != nil {
			if errors.Is(err, ErrAdminConflict) || errors.Is(err, sql.ErrNoRows) {
				return ErrAgentAssignmentUnavailable
			}
			return err
		}
	}
	if err := exactlyOne(tx.ExecContext(ctx, "UPDATE health_checks SET execution_agent_id=?,agent_next_due=0 WHERE id=? AND COALESCE(execution_agent_id,'')=?", nullIfEmpty(next), check, prior)); err != nil {
		return err
	}
	return adminAudit(ctx, tx, AdminActor{Name: secrets.ExecutionAuthority(ctx).Actor}, "health.execution_source.change", "health_check", check, "", "Success", nil, nil)
}

func agentCheckBusy(ctx context.Context, tx *Tx, check string) (bool, error) {
	var busy bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE check_id=?
		AND (state IN ('Leased','Running') OR state='Cancelled' AND finished IS NULL) AND deadline>?
		UNION ALL SELECT 1 FROM health_check_leases WHERE check_id=? AND expires_at_us>?)`,
		check, time.Now().UnixMilli(), check, time.Now().UnixMicro()).Scan(&busy)
	return busy, err
}
