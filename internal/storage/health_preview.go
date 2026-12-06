package storage

import (
	"context"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

// PreviewHealthTarget accepts registry IDs only and never writes a check or a result.
func (r *HealthRepository) PreviewHealthTarget(ctx context.Context, instanceID, endpointID string) (HealthCheckTarget, string, error) {
	var target HealthCheckTarget
	var serviceID string
	query := `SELECT d.service_id,d.environment_id,i.address,COALESCE(e.port,i.port),COALESCE(e.path,'')
		FROM service_instances i
		JOIN service_deployments d ON i.deployment_id=d.id AND d.deleted_at IS NULL AND d.health_enabled=1
		JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL AND env.enabled=1
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		LEFT JOIN endpoints e ON e.instance_id=i.id AND e.id=? AND e.deleted_at IS NULL AND e.enabled=1
		WHERE i.id=? AND i.deleted_at IS NULL AND i.enabled=1 AND (?='' OR e.id IS NOT NULL)`
	query, args := appendEnvironmentAccess(ctx, query, "d.environment_id", []any{endpointID, instanceID, endpointID})
	err := r.db.QueryRow(ctx, query, args...).Scan(&serviceID, &target.EnvironmentID, &target.Address, &target.Port, &target.Path)
	target.Check = &v1.HealthCheck{InstanceId: instanceID, EndpointId: endpointID}
	return target, serviceID, err
}
