-- Up
CREATE TABLE instance_environments (
    instance_id TEXT NOT NULL REFERENCES service_instances(id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL REFERENCES environments(id),
    PRIMARY KEY (instance_id, environment_id)
);
CREATE INDEX idx_instance_environments_environment ON instance_environments(environment_id, instance_id);
INSERT INTO instance_environments(instance_id,environment_id)
SELECT i.id,d.environment_id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id;

ALTER TABLE health_checks ADD COLUMN execution_environment_id TEXT REFERENCES environments(id);
UPDATE health_checks SET execution_environment_id=(SELECT d.environment_id FROM service_instances i
    JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=health_checks.instance_id)
WHERE instance_id IS NOT NULL;
CREATE INDEX idx_health_checks_execution_environment ON health_checks(execution_environment_id, instance_id);

CREATE VIEW instance_environment_scope AS
SELECT i.id AS instance_id, d.id AS deployment_id, owner.service_id, m.environment_id
FROM instance_environments m JOIN service_instances i ON i.id=m.instance_id
JOIN service_deployments owner ON owner.id=i.deployment_id
JOIN service_deployments d ON d.service_id=owner.service_id AND d.environment_id=m.environment_id AND d.deleted_at IS NULL
JOIN environments env ON env.id=m.environment_id AND env.deleted_at IS NULL
WHERE i.deleted_at IS NULL;

DROP VIEW health_check_scope;
CREATE VIEW health_check_scope AS
SELECT h.id AS check_id, COALESCE(h.direct_environment_id,m.environment_id) AS environment_id,
       COALESCE(s.id,'') AS service_id, COALESCE(d.id,'') AS deployment_id,
       COALESCE(i.id,'') AS instance_id, COALESCE(ep.id,'') AS endpoint_id,
       COALESCE(h.direct_address,i.address,'') AS address,
       COALESCE(h.direct_port,ep.port,i.port,0) AS port,
       COALESCE(h.direct_path,ep.path,'') AS path,
       COALESCE(NULLIF(s.display_name,''),s.name,'') AS service_name,
       COALESCE(i.name,'') AS instance_name, COALESCE(ep.name,'') AS endpoint_name,
       COALESCE(CAST(ep.kind AS TEXT),'') AS endpoint_kind, s.category_id,
       env.name AS environment_name, h.direct_environment_id IS NOT NULL AS direct,
       (env.enabled AND (h.direct_environment_id IS NOT NULL OR
         (i.enabled AND (h.endpoint_id IS NULL OR h.endpoint_id='' OR (ep.id IS NOT NULL AND ep.enabled))))) AS target_enabled,
       COALESCE(d.health_enabled, h.direct_environment_id IS NOT NULL) AS scheduling_enabled
FROM health_checks h
LEFT JOIN service_instances i ON i.id=h.instance_id AND i.deleted_at IS NULL
LEFT JOIN instance_environment_scope m ON m.instance_id=i.id AND m.environment_id=h.execution_environment_id
LEFT JOIN service_deployments d ON d.id=m.deployment_id
LEFT JOIN services s ON s.id=m.service_id AND s.deleted_at IS NULL
JOIN environments env ON env.id=COALESCE(h.direct_environment_id,m.environment_id) AND env.deleted_at IS NULL
LEFT JOIN endpoints ep ON ep.id=h.endpoint_id AND ep.instance_id=i.id AND ep.deleted_at IS NULL
WHERE h.deleted_at IS NULL AND (h.direct_environment_id IS NOT NULL OR s.id IS NOT NULL);
