-- Up
CREATE TABLE scoped_health_policies (
    id TEXT PRIMARY KEY,
    service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    endpoint_name TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL,
    enabled BOOLEAN NOT NULL,
    interval_seconds INTEGER NOT NULL,
    timeout_seconds INTEGER NOT NULL,
    failures_before_unhealthy INTEGER NOT NULL,
    successes_before_healthy INTEGER NOT NULL,
    description TEXT NOT NULL,
    metadata TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(service_id,environment_id,name)
);
ALTER TABLE health_checks ADD COLUMN inherited_policy_id TEXT;
CREATE TABLE health_check_leases (
    check_id TEXT PRIMARY KEY REFERENCES health_checks(id) ON DELETE CASCADE,
    holder TEXT NOT NULL,
    expires_at_us BIGINT NOT NULL
);
CREATE TABLE health_reporter_bindings (
    application_key_id TEXT PRIMARY KEY REFERENCES application_keys(id) ON DELETE CASCADE,
    instance_id TEXT NOT NULL REFERENCES service_instances(id) ON DELETE CASCADE,
    latest_report_us BIGINT NOT NULL DEFAULT 0,
    latest_received_us BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE health_check_evaluations (
    check_id TEXT PRIMARY KEY REFERENCES health_checks(id) ON DELETE CASCADE,
    status TEXT NOT NULL,
    failures INTEGER NOT NULL,
    successes INTEGER NOT NULL
);
CREATE TABLE reported_health (
    application_key_id TEXT NOT NULL REFERENCES application_keys(id) ON DELETE CASCADE,
    reporter_instance_id TEXT NOT NULL REFERENCES service_instances(id) ON DELETE CASCADE,
    target_service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    check_name TEXT NOT NULL,
    status TEXT NOT NULL,
    reason_code TEXT NOT NULL,
    duration_ms INTEGER NOT NULL,
    observed_at_us BIGINT NOT NULL,
    received_at_us BIGINT NOT NULL,
    expires_at_us BIGINT NOT NULL,
    PRIMARY KEY (application_key_id, reporter_instance_id, target_service_id, check_name)
);
CREATE INDEX idx_reported_health_target ON reported_health(target_service_id, environment_id, observed_at_us);
CREATE INDEX idx_reported_health_retention ON reported_health(received_at_us);

-- Down
DROP TABLE reported_health;
DROP TABLE health_check_evaluations;
DROP TABLE health_reporter_bindings;
DROP TABLE health_check_leases;
ALTER TABLE health_checks DROP COLUMN inherited_policy_id;
DROP TABLE scoped_health_policies;
