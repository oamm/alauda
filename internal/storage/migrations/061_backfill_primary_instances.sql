-- Up
-- A disabled registration still counts toward the deployment's instance total.
WITH singleton_memberships AS (
    SELECT scope.deployment_id, scope.environment_id, MIN(scope.instance_id) AS instance_id
    FROM instance_environment_scope scope
    JOIN services service ON service.id = scope.service_id AND service.deleted_at IS NULL
    GROUP BY scope.deployment_id, scope.environment_id
    HAVING COUNT(*) = 1
)
UPDATE instance_environments AS membership
SET primary_deployment_id = singleton.deployment_id
FROM singleton_memberships singleton
JOIN service_instances instance ON instance.id = singleton.instance_id
WHERE membership.instance_id = singleton.instance_id
  AND membership.environment_id = singleton.environment_id
  AND instance.enabled = TRUE
  AND membership.primary_deployment_id IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM instance_environments assigned
      WHERE assigned.primary_deployment_id = singleton.deployment_id
  );
