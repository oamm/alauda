package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

var ErrAgentDeploymentRestriction = errors.New("The Agent deployment policy does not permit this monitor operation or destination.")

type agentPolicyRejection string

func (r agentPolicyRejection) Error() string { return ErrAgentPolicy.Error() }
func (r agentPolicyRejection) Unwrap() error { return ErrAgentPolicy }

func AgentCheckRejection(err error) string {
	var policy agentPolicyRejection
	switch {
	case errors.Is(err, ErrAgentDeploymentRestriction):
		return "AgentDeploymentRestriction"
	case errors.As(err, &policy):
		return string(policy)
	case errors.Is(err, ErrAgentPolicy):
		return "AgentNetworkPolicyDenied"
	case errors.Is(err, ErrAgentEnvironment):
		return "AgentEnvironmentUnauthorized"
	case errors.Is(err, ErrAgentCapability):
		return "AgentOperationUnsupported"
	case errors.Is(err, ErrAdminInvalid), errors.Is(err, sql.ErrNoRows):
		return "AgentConfigurationChanged"
	default:
		return ""
	}
}

func (d *Database) agentDestinationGrant(ctx context.Context, executor *health.Executor, agent string, c *AgentCheck) error {
	def := c.Definition
	scope := def.AgentScope()
	scope.AgentID = agent
	var decision health.NetworkDecision
	var err error
	if def.HostPin != "" {
		decision, err = executor.EvaluateAgentDNS(ctx, scope, def.HostPin, def.DNSName)
	} else {
		decision, err = executor.EvaluatePolicy(ctx, scope)
	}
	if err != nil || decision.Decision != "Allowed" && !(c.CentralPolicy && decision.Decision == "Indeterminate" && decision.ReasonCode == "ResolutionRequired") {
		if err == nil && decision.Decision == "Denied" {
			switch {
			case decision.MatchedRuleID == "system:protected":
				return agentPolicyRejection("ProtectedDestination")
			case decision.ReasonCode == "ExplicitDenyRule", decision.ReasonCode == "NoMatchingAllowRule":
				return agentPolicyRejection(decision.ReasonCode)
			}
		}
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
				return AgentCheck{}, ErrAgentDeploymentRestriction
			}
			return AgentCheck{}, err
		}
		if legacy, err := definitionForAgent(target, target.EnvironmentID, a.LocalCheck, pin, name, false); err == nil &&
			legacy.Definition.Revision() == a.Revision {
			candidates = []health.LocalDefinition{legacy.Definition}
		}
	}
	for _, def := range candidates {
		c, err := definitionForAgent(target, target.EnvironmentID, def.ID, def.HostPin, def.DNSName, false)
		if err != nil || def != c.Definition {
			continue
		}
		if err := d.agentDestinationGrant(ctx, executor, a.ID, &c); err != nil {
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
		c, err := definitionForAgent(target, target.EnvironmentID, localID, pin, expanded, false)
		if err != nil || !destination.Authorizes(c.Definition) {
			continue
		}
		c.Managed = true
		if err := d.agentDestinationGrant(ctx, executor, a.ID, &c); err != nil {
			return AgentCheck{}, err
		}
		return c, nil
	}
	if a.CentralPolicy != nil {
		c, err := definitionForAgent(target, target.EnvironmentID, localID, "", "", true)
		if err != nil || !a.CentralPolicy.Allows(c.Definition) {
			return AgentCheck{}, ErrAgentDeploymentRestriction
		}
		c.Managed, c.CentralPolicy = true, true
		if err := d.agentDestinationGrant(ctx, executor, a.ID, &c); err != nil {
			return AgentCheck{}, err
		}
		return c, nil
	}
	return AgentCheck{}, ErrAgentDeploymentRestriction
}

// AgentDraft reauthorizes the exact installed definition. Only the selected
// authenticated Agent can complete a draft that was leased before the upgrade.
func (d *Database) AgentDraft(ctx context.Context, executor *health.Executor, a AgentView, id string) (AgentCheck, error) {
	var c AgentCheck
	var raw, central string
	if err := d.QueryRow(ctx, "SELECT draft,central_rev FROM monitoring_agent_jobs WHERE agent_id=? AND id=? AND draft IS NOT NULL AND state='Leased' AND deadline>?",
		a.ID, id, time.Now().UnixMilli()).Scan(&raw, &central); err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, err
	}
	if !a.hasInstalledDefinition(c.Definition) {
		return c, ErrAgentDeploymentRestriction
	}
	if err := checkAgentEnvironment(ctx, d.QueryRow, a.ID, c.Definition.Environment); err != nil {
		return c, err
	}
	if err := d.agentDestinationGrant(ctx, executor, a.ID, &c); err != nil {
		return c, err
	}
	if c.Central != central {
		return c, ErrAgentPolicy
	}
	return c, nil
}
