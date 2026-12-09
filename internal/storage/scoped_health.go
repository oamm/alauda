package storage

import (
	"context"
	"encoding/json"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

type HealthPolicy struct {
	ID                      string            `json:"id"`
	Name                    string            `json:"name"`
	EnvironmentID           string            `json:"environmentId,omitempty"`
	EndpointName            string            `json:"endpointName,omitempty"`
	Type                    string            `json:"type"`
	Enabled                 bool              `json:"enabled"`
	IntervalSeconds         int32             `json:"intervalSeconds"`
	TimeoutSeconds          int32             `json:"timeoutSeconds"`
	FailuresBeforeUnhealthy int32             `json:"failuresBeforeUnhealthy"`
	SuccessesBeforeHealthy  int32             `json:"successesBeforeHealthy"`
	Description             string            `json:"description,omitempty"`
	Metadata                map[string]string `json:"metadata,omitempty"`
}

func (r *HealthRepository) SaveHealthPolicy(ctx context.Context, serviceID string, policy HealthPolicy) (HealthPolicy, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	policy.ID = uuid.NewString()
	if policy.Metadata == nil {
		policy.Metadata = map[string]string{}
	}
	policy.Metadata = health.ConfigureNewCheck(parseHealthCheckType(policy.Type), policy.Metadata)
	policy.Metadata["policyScope"] = "Service"
	if policy.EnvironmentID != "" {
		policy.Metadata["policyScope"] = "Environment"
	}
	data, err := json.Marshal(policy.Metadata)
	if err != nil {
		return policy, err
	}
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return policy, err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return policy, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO scoped_health_policies
		(id,service_id,environment_id,name,endpoint_name,type,enabled,interval_seconds,timeout_seconds,failures_before_unhealthy,
		successes_before_healthy,description,metadata,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(service_id,environment_id,name) DO UPDATE SET endpoint_name=excluded.endpoint_name,
		type=excluded.type,enabled=excluded.enabled,interval_seconds=excluded.interval_seconds,timeout_seconds=excluded.timeout_seconds,
		failures_before_unhealthy=excluded.failures_before_unhealthy,successes_before_healthy=excluded.successes_before_healthy,
		description=excluded.description,metadata=excluded.metadata,updated_at=excluded.updated_at RETURNING id`,
		policy.ID, serviceID, policy.EnvironmentID, policy.Name, policy.EndpointName, policy.Type, policy.Enabled, policy.IntervalSeconds,
		policy.TimeoutSeconds, policy.FailuresBeforeUnhealthy, policy.SuccessesBeforeHealthy, policy.Description, string(data), now).Scan(&policy.ID)
	if err != nil {
		return policy, err
	}
	if err = reconcileHealthPolicies(ctx, tx); err != nil {
		return policy, err
	}
	return policy, tx.Commit()
}

func (r *HealthRepository) MaterializedHealthCheck(ctx context.Context, instanceID, name string) (*v1.HealthCheck, error) {
	var id string
	if err := r.db.QueryRow(ctx, "SELECT id FROM health_checks WHERE instance_id=? AND name=? AND deleted_at IS NULL", instanceID, name).Scan(&id); err != nil {
		return nil, err
	}
	return r.GetHealthCheck(ctx, id)
}

func (r *HealthRepository) ReconcileHealthPolicies(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return err
	}
	if err := reconcileHealthPolicies(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func reconcileHealthPolicies(ctx context.Context, tx transaction) error {
	_, err := tx.ExecContext(ctx, `WITH ranked AS (
		SELECT i.id AS instance_id, e.id AS endpoint_id,d.environment_id AS execution_env,p.*,
			CASE WHEN p.endpoint_name='' OR e.id IS NOT NULL THEN p.enabled ELSE FALSE END AS active,
			ROW_NUMBER() OVER (PARTITION BY i.id,p.name ORDER BY CASE WHEN p.environment_id='' THEN 1 ELSE 0 END,p.id) AS precedence
		FROM scoped_health_policies p
		JOIN services s ON s.id=p.service_id AND s.deleted_at IS NULL
		JOIN service_deployments d ON d.service_id=p.service_id AND d.deleted_at IS NULL AND (p.environment_id='' OR p.environment_id=d.environment_id)
		JOIN service_instances i ON i.deployment_id=d.id AND i.deleted_at IS NULL
		LEFT JOIN endpoints e ON e.instance_id=i.id AND e.name=p.endpoint_name AND e.deleted_at IS NULL AND e.enabled=TRUE
		WHERE NOT EXISTS (SELECT 1 FROM health_checks moved
			WHERE moved.id=p.id||'-'||i.id AND COALESCE(moved.instance_id,'')<>i.id)
	)
	INSERT INTO health_checks(id,instance_id,endpoint_id,name,type,enabled,interval_seconds,timeout_seconds,
		failures_before_unhealthy,successes_before_healthy,description,tags,metadata,created_at,updated_at,inherited_policy_id,execution_environment_id)
	SELECT id||'-'||instance_id,instance_id,endpoint_id,name,type,active,interval_seconds,timeout_seconds,
		failures_before_unhealthy,successes_before_healthy,description,'{}',metadata,updated_at,updated_at,id,execution_env
	FROM ranked WHERE precedence=1
	ON CONFLICT(instance_id,name) DO UPDATE SET endpoint_id=excluded.endpoint_id,type=excluded.type,enabled=excluded.enabled,
		interval_seconds=excluded.interval_seconds,timeout_seconds=excluded.timeout_seconds,
		failures_before_unhealthy=excluded.failures_before_unhealthy,successes_before_healthy=excluded.successes_before_healthy,
		description=excluded.description,metadata=excluded.metadata,updated_at=excluded.updated_at,inherited_policy_id=excluded.inherited_policy_id
	WHERE health_checks.inherited_policy_id IS NOT NULL AND health_checks.deleted_at IS NULL AND health_checks.execution_environment_id=excluded.execution_environment_id
	AND (health_checks.inherited_policy_id<>excluded.inherited_policy_id OR
		health_checks.updated_at<>excluded.updated_at OR health_checks.enabled<>excluded.enabled OR
		COALESCE(health_checks.endpoint_id,'')<>COALESCE(excluded.endpoint_id,''))`)
	return err
}
