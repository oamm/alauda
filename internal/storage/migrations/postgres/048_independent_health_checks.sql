-- Up
ALTER TABLE health_checks ALTER COLUMN instance_id DROP NOT NULL;
ALTER TABLE health_checks ADD COLUMN direct_environment_id TEXT REFERENCES environments(id);
ALTER TABLE health_checks ADD COLUMN direct_address TEXT;
ALTER TABLE health_checks ADD COLUMN direct_port INTEGER;
ALTER TABLE health_checks ADD COLUMN direct_path TEXT;
ALTER TABLE health_checks ADD COLUMN measurement_started_at TEXT;
ALTER TABLE health_checks ADD CONSTRAINT health_checks_target_shape CHECK (
 (instance_id IS NOT NULL AND direct_environment_id IS NULL AND direct_address IS NULL AND direct_port IS NULL AND direct_path IS NULL)
 OR (instance_id IS NULL AND endpoint_id IS NULL AND direct_environment_id IS NOT NULL
   AND direct_address IS NOT NULL AND direct_address<>'' AND direct_port IS NOT NULL AND direct_port BETWEEN 0 AND 65535 AND direct_path IS NOT NULL)
);
ALTER TABLE health_results ALTER COLUMN instance_id DROP NOT NULL;
ALTER TABLE incidents ALTER COLUMN instance_id DROP NOT NULL;
ALTER TABLE incidents ALTER COLUMN deployment_id DROP NOT NULL;
ALTER TABLE incidents ALTER COLUMN service_id DROP NOT NULL;
ALTER TABLE incidents ADD COLUMN health_check_id TEXT REFERENCES health_checks(id);
ALTER TABLE incidents ADD CONSTRAINT incidents_target_shape
 CHECK ((instance_id IS NOT NULL AND deployment_id IS NOT NULL AND service_id IS NOT NULL)
 OR (instance_id IS NULL AND deployment_id IS NULL AND service_id IS NULL AND health_check_id IS NOT NULL));

-- Registry data resolves attached targets. Direct targets resolve in their own environment.
CREATE VIEW health_check_scope AS
SELECT h.id AS check_id, COALESCE(h.direct_environment_id,d.environment_id) AS environment_id,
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
LEFT JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
LEFT JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
JOIN environments env ON env.id=COALESCE(h.direct_environment_id,d.environment_id) AND env.deleted_at IS NULL
LEFT JOIN endpoints ep ON ep.id=h.endpoint_id AND ep.instance_id=i.id AND ep.deleted_at IS NULL
WHERE h.deleted_at IS NULL AND (h.direct_environment_id IS NOT NULL OR s.id IS NOT NULL);

CREATE UNIQUE INDEX idx_health_checks_direct_name ON health_checks(direct_environment_id, name)
WHERE direct_environment_id IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX idx_incidents_check ON incidents(health_check_id,state) WHERE health_check_id IS NOT NULL;
