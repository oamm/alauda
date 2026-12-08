package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

// Called while holding the existing network revision write lock. Bootstrap and
// mode transition share the transaction with the deployment fingerprint.
func syncNetworkAuthorization(ctx context.Context, tx *Tx, b health.NetworkBootstrap) (bool, error) {
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT authorization_document FROM network_policy_revision WHERE id=1").Scan(&raw); err != nil {
		return false, err
	}
	a := health.NetworkAuthorization{ManagementMode: b.Deployment.ManagementMode, Networks: []health.ManagedNetwork{}}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return false, err
		}
	}
	before := a
	if raw != "" && a.ManagementMode != b.Deployment.ManagementMode && b.Deployment.AutomaticMode {
		return false, fmt.Errorf("%w An explicit networkSecurity.managementMode transition is required.", ErrAdminProtected)
	}
	if a.OperatorCeilingRecorded && b.Deployment.ManagementMode == health.RuntimeManaged && !b.Deployment.CeilingEnabled && !b.Deployment.CeilingDeclared {
		return false, fmt.Errorf("%w Explicitly declare networkSecurity.deploymentCeiling.enabled:false to remove a previously recorded operator boundary.", ErrAdminProtected)
	}
	a.OperatorCeilingRecorded = b.Deployment.CeilingEnabled || b.Deployment.ManagementMode == health.DeploymentManaged
	a.ManagementMode = b.Deployment.ManagementMode
	if a.ManagementMode != health.DeploymentManaged && a.ManagementMode != health.RuntimeManaged {
		return false, ErrAdminInvalid
	}
	if a.ManagementMode == health.RuntimeManaged && !a.LegacyImported {
		a.LegacyImported = true
		seen := map[string]bool{}
		for _, network := range b.LegacyNetworks {
			if seen[network] {
				continue
			}
			seen[network] = true
			now := time.Now().UTC()
			a.Networks = append(a.Networks, health.ManagedNetwork{ID: uuid.NewString(), Network: network, Description: "Imported legacy deployment network", Enabled: true, CreatedAt: now, UpdatedAt: now, CreatedBy: "system", UpdatedBy: "system"})
			if b.LegacyInherited {
				id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("alauda:legacy-network:"+network)).String()
				rule := health.NetworkRule{ID: id, Name: "Imported deployment grant: " + network, Description: "Preserves a legacy inherited Core grant. Managed networks alone establish eligibility only.", Justification: "Explicit operator transition to runtime-managed networking.", Action: "Allow", DestinationType: "CIDR", Destination: network, Ports: health.All, Protocol: health.All, EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true, Origin: "Custom", Version: 1, CreatedAt: now, UpdatedAt: now, CreatedBy: "system", UpdatedBy: "system"}
				encoded, err := json.Marshal(rule)
				if err != nil {
					return false, err
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO network_policy_rules(id,version,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", id, 1, string(encoded)); err != nil {
					return false, err
				}
			}
		}
	}
	if err := health.NormalizeManagedNetworks(a.Networks); err != nil {
		return false, err
	}
	next, err := json.Marshal(a)
	if err != nil {
		return false, err
	}
	if raw == string(next) {
		return false, nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET authorization_document=? WHERE id=1", string(next)); err != nil {
		return false, err
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "authorization.initialize", "network_policy", "allowed-networks", "Initialize or explicitly transition network management mode.", "success", before, a); err != nil {
		return false, err
	}
	return true, nil
}

func (d *Database) SaveNetworkAuthorization(ctx context.Context, actor AdminActor, version int64, fingerprint string, networks []health.ManagedNetwork, public, confirmed bool) error {
	if version < 1 || fingerprint == "" {
		return ErrAdminInvalid
	}
	if err := health.NormalizeManagedNetworks(networks); err != nil {
		return fmt.Errorf("%w %s", ErrAdminInvalid, err)
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE network_policy_revision SET version=version WHERE id=1 AND version=? AND deployment_fingerprint=?", version, fingerprint)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return errors.Join(ErrAdminConflict, e)
	}
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT authorization_document FROM network_policy_revision WHERE id=1").Scan(&raw); err != nil {
		return err
	}
	var before health.NetworkAuthorization
	if raw == "" || json.Unmarshal([]byte(raw), &before) != nil {
		return health.ErrNetworkPolicyUnavailable
	}
	if before.ManagementMode != health.RuntimeManaged {
		return ErrAdminProtected
	}
	previous := map[string]health.ManagedNetwork{}
	for _, n := range before.Networks {
		previous[n.ID] = n
	}
	now := time.Now().UTC()
	for i := range networks {
		n := &networks[i]
		if n.ID == "" {
			n.ID = uuid.NewString()
			n.CreatedAt = now
			n.CreatedBy = actor.Name
		} else {
			old, exists := previous[n.ID]
			if !exists {
				return fmt.Errorf("%w Unknown managed network identifier.", ErrAdminInvalid)
			}
			n.CreatedAt, n.CreatedBy = old.CreatedAt, old.CreatedBy
			if n.Network == old.Network && n.Description == old.Description && n.Enabled == old.Enabled {
				n.UpdatedAt, n.UpdatedBy = old.UpdatedAt, old.UpdatedBy
				continue
			}
		}
		n.UpdatedAt, n.UpdatedBy = now, actor.Name
	}
	after := before
	after.Networks, after.AllowPublicHostnames = networks, public
	if health.AuthorizationExpands(before, after) && !confirmed {
		return fmt.Errorf("%w Confirm the expansion of destination eligibility.", ErrAdminInvalid)
	}
	next, err := json.Marshal(after)
	if err != nil {
		return err
	}
	if string(next) == raw {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET authorization_document=?,version=version+1 WHERE id=1", string(next)); err != nil {
		return err
	}
	if err = adminAudit(ctx, tx, actor, "authorization.update", "network_policy", "allowed-networks", "Managed destination eligibility changed.", "success", before, after); err != nil {
		return err
	}
	return tx.Commit()
}
