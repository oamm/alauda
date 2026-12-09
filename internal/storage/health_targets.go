package storage

import (
	"context"
	"database/sql"
	"errors"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
)

const healthCheckFields = `hc.id,COALESCE(hc.instance_id,''),hc.endpoint_id,hc.name,hc.type,hc.enabled,
	hc.interval_seconds,hc.timeout_seconds,hc.failures_before_unhealthy,hc.successes_before_healthy,
	COALESCE(hc.description,''),hc.tags,hc.metadata`

const directCheckFields = `,hc.direct_environment_id,hc.direct_address,hc.direct_port,hc.direct_path,
	COALESCE(hc.measurement_started_at,''),COALESCE(hc.execution_environment_id,'')`

const healthCheckTargetFields = healthCheckFields + directCheckFields + `,
	scope.service_id,scope.environment_id,scope.address,scope.port,scope.path,hc.updated_at`

type healthTargetLookup func(context.Context, string, ...any) *sql.Row

// Serialize check association and registry deletion on PostgreSQL.
// SQLite uses immediate write transactions.
func lockHealthAssociations(ctx context.Context, tx *Tx) error {
	if tx.provider != "postgres" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext('alauda-health-associations'))")
	return err
}

func guardHealthAssociation(ctx context.Context, tx *Tx, column, id string) error {
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM health_check_scope WHERE "+column+"=?)", id).Scan(&exists)
	if err == nil && exists {
		return ErrHealthCheckDependency
	}
	return err
}

var ErrHealthCheckDependency = errors.Join(ErrAdminConflict,
	errors.New("Delete or change the targets of associated Health Checks before removing this Registry resource."))

// ResolveHealthTarget validates the same target shape used by writes and unsaved
// tests. It performs no DNS resolution and gives no authority to dial.
func (r *HealthRepository) ResolveHealthTarget(ctx context.Context, check *v1.HealthCheck, requireActive bool) (HealthCheckTarget, error) {
	return resolveHealthTarget(ctx, r.db.QueryRow, check, requireActive)
}

func resolveHealthTarget(ctx context.Context, lookup healthTargetLookup, check *v1.HealthCheck, requireActive bool) (HealthCheckTarget, error) {
	t := HealthCheckTarget{Check: check}
	if direct := check.GetDirectTarget(); direct != nil {
		if check.InstanceId != "" || check.EndpointId != "" || check.ExecutionEnvironmentId != "" {
			return t, ErrAdminInvalid
		}
		policyTarget := health.Target{Check: check, Address: direct.Address, Port: direct.Port, Path: direct.Path, EnvironmentID: direct.EnvironmentId}
		if err := health.ValidateDirectTarget(policyTarget); err != nil {
			return t, errors.Join(ErrAdminInvalid, err)
		}
		query := "SELECT id FROM environments WHERE id=? AND deleted_at IS NULL"
		if requireActive {
			query += " AND enabled=TRUE"
		}
		query, args := appendEnvironmentAccess(ctx, query, "id", []any{direct.EnvironmentId})
		if err := lookup(ctx, query, args...).Scan(&t.EnvironmentID); err != nil {
			return t, err
		}
		t.Address, t.Port, t.Path = direct.Address, direct.Port, direct.Path
		return t, nil
	}
	if check.InstanceId == "" {
		return t, ErrAdminInvalid
	}
	environment := check.ExecutionEnvironmentId
	if environment == "" {
		var count int
		if err := lookup(ctx, `SELECT COUNT(*),COALESCE(MIN(environment_id),'') FROM instance_environment_scope WHERE instance_id=?`, check.InstanceId).Scan(&count, &environment); err != nil {
			return t, err
		}
		if count != 1 {
			return t, errors.Join(ErrAdminInvalid, errors.New("Select an execution environment for this instance."))
		}
	}
	query := `SELECT d.service_id,d.environment_id,i.address,COALESCE(ep.port,i.port),COALESCE(ep.path,'')
		FROM service_instances i
		JOIN instance_environment_scope m ON m.instance_id=i.id AND m.environment_id=?
		JOIN service_deployments d ON d.id=m.deployment_id
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments e ON e.id=d.environment_id AND e.deleted_at IS NULL
		LEFT JOIN endpoints ep ON ep.instance_id=i.id AND ep.id=? AND ep.deleted_at IS NULL
		WHERE i.id=? AND i.deleted_at IS NULL AND (?='' OR ep.id IS NOT NULL)`
	if requireActive {
		query += " AND i.enabled=TRUE AND d.health_enabled=TRUE AND e.enabled=TRUE AND (ep.id IS NULL OR ep.enabled=TRUE)"
	}
	query, args := appendEnvironmentAccess(ctx, query, "d.environment_id", []any{environment, check.EndpointId, check.InstanceId, check.EndpointId})
	err := lookup(ctx, query, args...).Scan(&t.ServiceID, &t.EnvironmentID, &t.Address, &t.Port, &t.Path)
	return t, err
}

func directTargetValues(t *v1.DirectHealthTarget) (any, any, any, any) {
	if t == nil {
		return nil, nil, nil, nil
	}
	return t.EnvironmentId, t.Address, t.Port, t.Path
}
