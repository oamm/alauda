package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

// Runs under the policy revision lock. Legacy eligibility never reaches the executor.
func syncNetworkAuthorization(ctx context.Context, tx *Tx, b health.NetworkBootstrap) (bool, error) {
	snapshot, err := readNetworkPolicy(ctx, tx.QueryContext)
	if err != nil {
		return false, err
	}
	after := health.NetworkAuthorization{ManagementMode: health.PolicyOnly, Networks: []health.ManagedNetwork{}, OperatorPortsRecorded: b.OperatorPorts, OperatorCeilingRecorded: b.Deployment.CeilingEnabled, HostnameScopesMigrated: true}
	before := snapshot.Authorization
	previous := snapshot.DeploymentFingerprint
	if snapshot.DefaultAction != "Deny" {
		return false, fmt.Errorf("%w Restore Default deny on the previous release before upgrading. Replace any intended fallback grants with explicit policies.", ErrAdminProtected)
	}
	if before != nil {
		if before.OperatorPortsRecorded && !b.OperatorPorts && !b.Deployment.PortsDeclared {
			return false, fmt.Errorf("%w Explicitly declare health.allowedPorts: [] to retire the operator port boundary.", ErrAdminProtected)
		}
		if before.OperatorCeilingRecorded && before.ManagementMode != health.DeploymentManaged && !b.Deployment.CeilingEnabled && !b.Deployment.CeilingDeclared {
			return false, fmt.Errorf("%w Explicitly declare networkSecurity.deploymentCeiling.enabled: false to retire the operator boundary.", ErrAdminProtected)
		}
		after.LegacyImported = before.LegacyImported
	}
	changes := map[string]string{}
	preservePublicOnly := previous != ""
	switch {
	case before != nil && before.ManagementMode == health.PolicyOnly:
		if len(before.Networks) != 0 || before.AllowPublicHostnames {
			return false, health.ErrNetworkPolicyUnavailable
		}
	case before != nil && before.ManagementMode == health.RuntimeManaged:
		if previous != b.PreviousRuntimeFingerprint {
			return false, fmt.Errorf("%w Restore the previously enforced networks, ports and DNS settings before consolidating legacy eligibility.", ErrAdminProtected)
		}
		var conflict string
		changes, conflict = snapshot.ConsolidatedDestinations()
		if conflict != "" {
			return false, fmt.Errorf("%w %s Review on the previous release before retrying the upgrade.", ErrAdminProtected, conflict)
		}
		after.LegacyImported = true
	case previous != "" && (before == nil || before.ManagementMode == health.DeploymentManaged):
		expected := b.PreviousDeploymentFingerprint
		if before == nil {
			expected = b.PreModeFingerprint
		}
		if previous != expected {
			return false, fmt.Errorf("%w Restore the previously enforced networks, ports and DNS settings before importing deployment grants.", ErrAdminProtected)
		}
		// The old engine intersected the legacy prefix list with any explicit ceiling.
		// Keep that intersection as an independent boundary throughout migration.
		for _, raw := range b.Deployment.CeilingNetworks {
			candidate, _ := netip.ParsePrefix(raw)
			covered := false
			for _, old := range b.LegacyNetworks {
				prefix, _ := netip.ParsePrefix(old)
				covered = covered || prefix.Bits() <= candidate.Bits() && prefix.Contains(candidate.Addr())
			}
			if !covered {
				return false, fmt.Errorf("%w The old deployment limits intersect. Align the operator ceiling with the old effective prefixes before upgrading.", ErrAdminProtected)
			}
		}
		if len(b.LegacyNetworks) > 0 && !b.Deployment.CeilingEnabled {
			return false, fmt.Errorf("%w Retain the previous network boundary during import. Retire it explicitly after a successful upgrade.", ErrAdminProtected)
		}
		if len(b.LegacyNetworks) == 0 {
			for _, rule := range snapshot.Rules {
				if rule.Action == "Allow" && rule.Enabled && (rule.ExpiresAt == nil || rule.ExpiresAt.After(time.Now())) {
					return false, fmt.Errorf("%w Rule %s was blocked by an empty legacy deployment. Review and disable it on the previous release before upgrading.", ErrAdminProtected, rule.Name)
				}
			}
		}
		if b.LegacyInherited && !after.LegacyImported {
			for _, network := range b.Deployment.CeilingNetworks {
				prefix, _ := netip.ParsePrefix(network)
				if prefix.Bits() == 0 {
					return false, fmt.Errorf("%w Review inherited unrestricted prefix %s on the previous release before upgrading.", ErrAdminProtected, network)
				}
				id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("alauda:legacy-network:"+network)).String()
				now := time.Now().UTC()
				rule := health.NetworkRule{ID: id, Name: "Imported deployment grant: " + network, Action: "Allow", DestinationType: "CIDR", Destination: network, Ports: health.All, Protocol: health.All, EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true, Origin: "Custom", Version: 1, CreatedAt: now, UpdatedAt: now, CreatedBy: "system", UpdatedBy: "system"}
				raw, err := json.Marshal(rule)
				if err != nil {
					return false, err
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO network_policy_rules(id,version,policy_document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", id, 1, string(raw)); err != nil {
					return false, err
				}
				if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "migration.import", "network_policy", id, "Materialized a legacy Core grant within the retained operator boundary.", "success", nil, rule); err != nil {
					return false, err
				}
			}
		}
		preservePublicOnly = false
		after.LegacyImported = true
	case before != nil:
		return false, health.ErrNetworkPolicyUnavailable
	}

	for _, rule := range snapshot.Rules {
		old := rule
		if dst, ok := changes[rule.ID]; ok {
			rule.Destination = dst
		}
		if preservePublicOnly && (before == nil || !before.HostnameScopesMigrated) && rule.Action == "Allow" && rule.DestinationType == "Hostname" {
			rule.LegacyPublicOnly = true
		}
		if rule.Destination == old.Destination && rule.LegacyPublicOnly == old.LegacyPublicOnly {
			continue
		}
		rule.Version++
		rule.UpdatedAt, rule.UpdatedBy = time.Now().UTC(), "system"
		raw, err := json.Marshal(rule)
		if err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE network_policy_rules SET version=?,policy_document=? WHERE id=?", rule.Version, string(raw), rule.ID); err != nil {
			return false, err
		}
		if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "migration.scope", "network_policy", rule.ID, "Preserved the effective legacy destination scope.", "success", old, rule); err != nil {
			return false, err
		}
	}
	raw, err := json.Marshal(after)
	if err != nil {
		return false, err
	}
	var current string
	if err = tx.QueryRowContext(ctx, "SELECT authorization_document FROM network_policy_revision WHERE id=1").Scan(&current); err != nil {
		return false, err
	}
	if current == string(raw) {
		return false, nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET authorization_document=? WHERE id=1", string(raw)); err != nil {
		return false, err
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "authorization.initialize", "network_policy", "configuration", "Initialized consolidated network authorization.", "success", before, after); err != nil {
		return false, err
	}
	return true, nil
}
