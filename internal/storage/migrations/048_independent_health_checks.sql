-- SQLite: rebuild table
-- Up
CREATE TABLE health_checks_target_migration (
    id TEXT PRIMARY KEY,
    instance_id TEXT REFERENCES service_instances(id) ON DELETE CASCADE,
    endpoint_id TEXT REFERENCES endpoints(id) ON DELETE SET NULL,
    name TEXT NOT NULL, type TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT TRUE,
    interval_seconds INTEGER NOT NULL, timeout_seconds INTEGER NOT NULL,
    failures_before_unhealthy INTEGER NOT NULL DEFAULT 3, successes_before_healthy INTEGER NOT NULL DEFAULT 2,
    description TEXT, tags TEXT NOT NULL DEFAULT '{}', metadata TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT, inherited_policy_id TEXT,
    status_visibility TEXT NOT NULL DEFAULT 'hidden' CHECK (status_visibility IN ('hidden','internal','public')),
    status_name TEXT NOT NULL DEFAULT '', status_description TEXT NOT NULL DEFAULT '', status_public_category TEXT NOT NULL DEFAULT '',
    status_affects_overall BOOLEAN NOT NULL DEFAULT TRUE, status_revision BIGINT NOT NULL DEFAULT 0,
    status_published_at TEXT, status_published_revision TEXT, direct_credential_envelope TEXT NOT NULL DEFAULT '',
    direct_environment_id TEXT REFERENCES environments(id), direct_address TEXT, direct_port INTEGER, direct_path TEXT,
    measurement_started_at TEXT,
    UNIQUE(instance_id,name),
    CHECK (
 (instance_id IS NOT NULL AND direct_environment_id IS NULL AND direct_address IS NULL AND direct_port IS NULL AND direct_path IS NULL)
 OR (instance_id IS NULL AND endpoint_id IS NULL AND direct_environment_id IS NOT NULL
   AND direct_address IS NOT NULL AND direct_address<>'' AND direct_port IS NOT NULL AND direct_port BETWEEN 0 AND 65535 AND direct_path IS NOT NULL)
)
);
INSERT INTO health_checks_target_migration
SELECT id,instance_id,endpoint_id,name,type,enabled,interval_seconds,timeout_seconds,failures_before_unhealthy,
       successes_before_healthy,description,tags,metadata,created_at,updated_at,deleted_at,inherited_policy_id,
       status_visibility,status_name,status_description,status_public_category,status_affects_overall,status_revision,
       status_published_at,status_published_revision,direct_credential_envelope,NULL,NULL,NULL,NULL,NULL
FROM health_checks;
DROP TABLE health_checks;
ALTER TABLE health_checks_target_migration RENAME TO health_checks;
CREATE INDEX idx_health_checks_instance ON health_checks(instance_id) WHERE deleted_at IS NULL;
CREATE INDEX idx_health_checks_enabled ON health_checks(enabled) WHERE deleted_at IS NULL;
CREATE INDEX idx_health_checks_type ON health_checks(type) WHERE deleted_at IS NULL;
CREATE INDEX idx_health_checks_status ON health_checks(status_visibility,id) WHERE deleted_at IS NULL AND status_visibility<>'hidden';

CREATE TABLE health_results_target_migration (
    id TEXT PRIMARY KEY,
    health_check_id TEXT NOT NULL REFERENCES health_checks(id),
    instance_id TEXT REFERENCES service_instances(id),
    timestamp TEXT NOT NULL, success BOOLEAN NOT NULL, latency_ms INTEGER, status_code INTEGER,
    error_type TEXT, error_message TEXT, metadata TEXT NOT NULL DEFAULT '{}', expires_at TEXT
);
INSERT INTO health_results_target_migration SELECT id,health_check_id,instance_id,timestamp,success,latency_ms,status_code,error_type,error_message,metadata,expires_at FROM health_results;
DROP TABLE health_results;
ALTER TABLE health_results_target_migration RENAME TO health_results;
CREATE INDEX idx_health_results_check ON health_results(health_check_id,timestamp DESC);
CREATE INDEX idx_health_results_instance ON health_results(instance_id,timestamp DESC);
CREATE INDEX idx_health_results_expires ON health_results(expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX idx_health_results_chronology ON health_results(julianday(timestamp),id);
CREATE INDEX idx_health_results_policy_denied ON health_results(julianday(timestamp)) WHERE error_type='policy_denied';
CREATE INDEX idx_health_results_check_time_id ON health_results(health_check_id,julianday(timestamp) DESC,id DESC);

CREATE TABLE incidents_target_migration (
    id TEXT PRIMARY KEY,
    instance_id TEXT REFERENCES service_instances(id), deployment_id TEXT REFERENCES service_deployments(id),
    environment_id TEXT NOT NULL REFERENCES environments(id), service_id TEXT REFERENCES services(id),
    state TEXT NOT NULL, opened_at TEXT NOT NULL, resolved_at TEXT, duration_seconds INTEGER,
    reason TEXT NOT NULL, impact_summary TEXT, tags TEXT NOT NULL DEFAULT '{}', metadata TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL,
    resolution_method TEXT NOT NULL DEFAULT '', resolution_note TEXT NOT NULL DEFAULT '',
    resolution_evidence_health_result_id TEXT NOT NULL DEFAULT '', resolved_by TEXT NOT NULL DEFAULT '',
    health_check_id TEXT REFERENCES health_checks(id),
    CHECK ((instance_id IS NOT NULL AND deployment_id IS NOT NULL AND service_id IS NOT NULL)
      OR (instance_id IS NULL AND deployment_id IS NULL AND service_id IS NULL AND health_check_id IS NOT NULL))
);
INSERT INTO incidents_target_migration
SELECT id,instance_id,deployment_id,environment_id,service_id,state,opened_at,resolved_at,duration_seconds,reason,
       impact_summary,tags,metadata,created_at,resolution_method,resolution_note,resolution_evidence_health_result_id,resolved_by,NULL
FROM incidents;
DROP TABLE incidents;
ALTER TABLE incidents_target_migration RENAME TO incidents;
CREATE INDEX idx_incidents_state ON incidents(state) WHERE state='OPEN';
CREATE INDEX idx_incidents_instance ON incidents(instance_id);
CREATE INDEX idx_incidents_deployment ON incidents(deployment_id);
CREATE INDEX idx_incidents_environment ON incidents(environment_id);
CREATE INDEX idx_incidents_service ON incidents(service_id);
CREATE INDEX idx_incidents_opened ON incidents(opened_at DESC);
CREATE INDEX idx_incidents_evidence ON incidents(resolution_evidence_health_result_id);
CREATE INDEX idx_incidents_resolved_history ON incidents(julianday(resolved_at));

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
