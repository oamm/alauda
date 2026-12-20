package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

type instanceEnvironmentReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func instanceEnvironmentIDs(ctx context.Context, query func(context.Context, string, ...any) (*sql.Rows, error), id string) ([]string, error) {
	rows, err := query(ctx, `SELECT environment_id FROM instance_environments WHERE instance_id=? ORDER BY environment_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func primaryEnvironmentIDs(ctx context.Context, query func(context.Context, string, ...any) (*sql.Rows, error), id string) ([]string, error) {
	rows, err := query(ctx, `SELECT environment_id FROM instance_environments
		WHERE instance_id=? AND primary_deployment_id IS NOT NULL ORDER BY environment_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var environment string
		if err := rows.Scan(&environment); err != nil {
			return nil, err
		}
		ids = append(ids, environment)
	}
	return ids, rows.Err()
}

// Call under the same transaction and lock as membership changes. The deployment
// is the existing unique service/environment identity.
func setInstancePrimary(ctx context.Context, tx *Tx, instanceID, environmentID string, enabled bool) error {
	if environmentID == "" {
		return ErrAdminInvalid
	}
	if !allowsInstanceEnvironments(ctx, []string{environmentID}) {
		return ErrAdminPermission
	}
	var deploymentID, previous string
	err := tx.QueryRowContext(ctx, `SELECT m.deployment_id, COALESCE((SELECT instance_id FROM instance_environments
		WHERE primary_deployment_id=m.deployment_id), '') FROM instance_environment_scope m
		WHERE m.instance_id=? AND m.environment_id=?`, instanceID, environmentID).Scan(&deploymentID, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: primary environment must belong to the instance", ErrAdminInvalid)
	}
	if err != nil {
		return err
	}
	if enabled && previous == instanceID || !enabled && previous != instanceID {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE instance_environments SET primary_deployment_id=NULL WHERE primary_deployment_id=?`, deploymentID); err != nil {
		return err
	}
	current := ""
	if enabled {
		if _, err := tx.ExecContext(ctx, `UPDATE instance_environments SET primary_deployment_id=?
			WHERE instance_id=? AND environment_id=?`, deploymentID, instanceID, environmentID); err != nil {
			return err
		}
		current = instanceID
	}
	if actor, ok := ctx.Value(registryActorKey{}).(AdminActor); ok {
		return adminAudit(ctx, tx, actor, "registry.instance.primary", "deployment", deploymentID, "Primary instance changed", "success",
			map[string]string{"environmentId": environmentID, "instanceId": previous},
			map[string]string{"environmentId": environmentID, "instanceId": current})
	}
	return nil
}

func setPrimaryAcrossEnvironments(ctx context.Context, tx *Tx, instanceID string, enabled bool) error {
	ids, err := instanceEnvironmentIDs(ctx, tx.QueryContext, instanceID)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrAdminInvalid
	}
	if !allowsInstanceEnvironments(ctx, ids) {
		return ErrAdminPermission
	}
	for _, id := range ids {
		if err := setInstancePrimary(ctx, tx, instanceID, id, enabled); err != nil {
			return err
		}
	}
	return nil
}

func applyInstancePrimary(ctx context.Context, tx *Tx, id string, primary *v1.InstancePrimary) error {
	if primary.AllEnvironments {
		if primary.EnvironmentId != "" {
			return ErrAdminInvalid
		}
		return setPrimaryAcrossEnvironments(ctx, tx, id, primary.Enabled)
	}
	return setInstancePrimary(ctx, tx, id, primary.EnvironmentId, primary.Enabled)
}

func (d *Database) InstanceEnvironmentIDs(ctx context.Context, id string) ([]string, error) {
	return instanceEnvironmentIDs(ctx, d.Query, id)
}

func allowsInstanceEnvironments(ctx context.Context, ids []string) bool {
	allowed := environmentAccess(ctx)
	return len(allowed) == 0 || !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(allowed, id) })
}

func instanceMutationAllowed(ctx context.Context, tx *Tx, instanceID string) error {
	ids, err := instanceEnvironmentIDs(ctx, tx.QueryContext, instanceID)
	if err != nil {
		return err
	}
	if !allowsInstanceEnvironments(ctx, ids) {
		return ErrAdminPermission
	}
	return nil
}

func hydrateInstance(ctx context.Context, query instanceEnvironmentReader, item *v1.ServiceInstance) error {
	if err := query.QueryRow(ctx, `SELECT service_id FROM service_deployments WHERE id=?`, item.DeploymentId).Scan(&item.ServiceId); err != nil {
		return err
	}
	ids, err := instanceEnvironmentIDs(ctx, query.Query, item.Id)
	if err != nil {
		return err
	}
	if access := environmentAccess(ctx); len(access) != 0 {
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(access, id) })
		if len(ids) == 0 {
			return sql.ErrNoRows
		}
		// The storage owner can be outside the caller's visible membership.
		if err := query.QueryRow(ctx, `SELECT deployment_id FROM instance_environment_scope WHERE instance_id=? AND environment_id=?`, item.Id, ids[0]).Scan(&item.DeploymentId); err != nil {
			return err
		}
	}
	item.EnvironmentIds = ids
	primary, err := primaryEnvironmentIDs(ctx, query.Query, item.Id)
	item.PrimaryEnvironmentIds = slices.DeleteFunc(primary, func(id string) bool { return !slices.Contains(ids, id) })
	return err
}

func (r *RuntimeRepository) environmentDeployments(ctx context.Context, tx *Tx, serviceID string, ids []string) (map[string]string, error) {
	if len(ids) == 0 || len(ids) > 256 {
		return nil, fmt.Errorf("%w: select 1–256 environments", ErrAdminInvalid)
	}
	if !allowsInstanceEnvironments(ctx, ids) {
		return nil, ErrAdminPermission
	}
	deployments := make(map[string]string, len(ids))
	for _, id := range ids {
		if id == "" || deployments[id] != "" {
			return nil, fmt.Errorf("%w: environment IDs must be distinct and nonempty", ErrAdminInvalid)
		}
		var live bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id=? AND deleted_at IS NULL)`, id).Scan(&live); err != nil {
			return nil, err
		}
		if !live {
			return nil, fmt.Errorf("%w: environment does not exist", ErrAdminInvalid)
		}
		d, err := r.resolveDeployment(ctx, tx, serviceID, id)
		if err != nil {
			return nil, err
		}
		deployments[id] = d.Id
	}
	return deployments, nil
}

func setInstanceEnvironments(ctx context.Context, tx *Tx, item *v1.ServiceInstance, deployments map[string]string) error {
	old, err := instanceEnvironmentIDs(ctx, tx.QueryContext, item.Id)
	if err != nil {
		return err
	}
	if !allowsInstanceEnvironments(ctx, old) {
		return ErrAdminPermission
	}
	ids := make([]string, 0, len(deployments))
	for environment := range deployments {
		ids = append(ids, environment)
	}
	slices.Sort(ids)
	for _, environment := range ids {
		var collision bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM instance_environment_scope m JOIN service_instances i ON i.id=m.instance_id
			WHERE m.deployment_id=? AND i.name=? AND i.id<>?)`, deployments[environment], item.Name, item.Id).Scan(&collision); err != nil {
			return err
		}
		if collision {
			return fmt.Errorf("%w: an instance with that name already belongs to the environment", ErrAdminConflict)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO instance_environments(instance_id,environment_id) VALUES(?,?) ON CONFLICT DO NOTHING`, item.Id, environment); err != nil {
			return err
		}
	}
	for _, environment := range old {
		if deployments[environment] != "" {
			continue
		}
		var referenced bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_checks WHERE instance_id=? AND execution_environment_id=? AND deleted_at IS NULL)`, item.Id, environment).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			return ErrHealthCheckDependency
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM instance_environments WHERE instance_id=? AND environment_id=?`, item.Id, environment); err != nil {
			return err
		}
	}
	var ownerEnvironment string
	if err := tx.QueryRowContext(ctx, `SELECT environment_id FROM service_deployments WHERE id=?`, item.DeploymentId).Scan(&ownerEnvironment); err != nil {
		return err
	}
	if deployments[ownerEnvironment] == "" {
		if len(ids) == 0 {
			return ErrAdminInvalid
		}
		var reporter bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_reporter_bindings WHERE instance_id=?)`, item.Id).Scan(&reporter); err != nil {
			return err
		}
		if reporter {
			return fmt.Errorf("%w: remove the health reporter binding before removing its environment", ErrAdminConflict)
		}
		if err := freezeInstanceResultEnvironments(ctx, tx, item.Id, ""); err != nil {
			return err
		}
		item.DeploymentId = deployments[ids[0]]
		if _, err := tx.ExecContext(ctx, `UPDATE service_instances SET deployment_id=?,name=? WHERE id=?`, item.DeploymentId, item.Name, item.Id); err != nil {
			return err
		}
	}
	item.EnvironmentIds = ids
	return nil
}

func freezeInstanceResultEnvironments(ctx context.Context, tx *Tx, instanceID, environmentID string) error {
	// Results created before environment attribution inherit their original owner.
	environment := `(SELECT d.environment_id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=health_results.instance_id)`
	set := `json_set(CASE WHEN json_type(metadata)='object' THEN metadata ELSE '{}' END,'$.registryEnvironmentId',` + environment + `)`
	if tx.provider == "postgres" {
		set = `jsonb_set(CASE WHEN jsonb_typeof(metadata::jsonb)='object' THEN metadata::jsonb ELSE '{}'::jsonb END,'{registryEnvironmentId}',to_jsonb(` + environment + `),true)::text`
	}
	query := `UPDATE health_results SET metadata=` + set + ` WHERE instance_id IS NOT NULL AND COALESCE(json_extract(metadata,'$.registryEnvironmentId'),'')=''`
	var args []any
	if instanceID != "" {
		query += " AND instance_id=?"
		args = append(args, instanceID)
	}
	if environmentID != "" {
		query += " AND " + environment + "=?"
		args = append(args, environmentID)
	}
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

func detachSharedEnvironment(ctx context.Context, tx *Tx, environment string) error {
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.deployment_id,i.name,other.environment_id,other.deployment_id
		FROM instance_environment_scope m JOIN service_instances i ON i.id=m.instance_id
		JOIN instance_environment_scope other ON other.instance_id=i.id AND other.environment_id<>m.environment_id
		WHERE m.environment_id=? ORDER BY i.id,other.environment_id`, environment)
	if err != nil {
		return err
	}
	type association struct {
		instance *v1.ServiceInstance
		members  map[string]string
	}
	var shared []association
	for rows.Next() {
		var id, owner, name, envID, deployment string
		if err := rows.Scan(&id, &owner, &name, &envID, &deployment); err != nil {
			rows.Close()
			return err
		}
		if len(shared) == 0 || shared[len(shared)-1].instance.Id != id {
			shared = append(shared, association{&v1.ServiceInstance{Id: id, DeploymentId: owner, Name: name}, map[string]string{}})
		}
		shared[len(shared)-1].members[envID] = deployment
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, item := range shared {
		if err := setInstanceEnvironments(ctx, tx, item.instance, item.members); err != nil {
			return err
		}
	}
	return nil
}

func addInitialInstanceEnvironment(ctx context.Context, tx *Tx, instance *v1.ServiceInstance) error {
	var env string
	if err := tx.QueryRowContext(ctx, `SELECT service_id,environment_id FROM service_deployments WHERE id=?`, instance.DeploymentId).Scan(&instance.ServiceId, &env); err != nil {
		return err
	}
	if !allowsInstanceEnvironments(ctx, []string{env}) {
		return ErrAdminPermission
	}
	return setInstanceEnvironments(ctx, tx, instance, map[string]string{env: instance.DeploymentId})
}

// Translate an absent source into the same validation error as a missing explicit owner.
func instanceOwnerError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAdminInvalid
	}
	return err
}
