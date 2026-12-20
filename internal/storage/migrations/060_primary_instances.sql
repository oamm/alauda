-- Up
ALTER TABLE instance_environments ADD COLUMN primary_deployment_id TEXT REFERENCES service_deployments(id);
CREATE UNIQUE INDEX idx_instance_environments_primary ON instance_environments(primary_deployment_id)
WHERE primary_deployment_id IS NOT NULL;
