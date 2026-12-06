-- Up
CREATE TABLE network_policy_revision (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    version BIGINT NOT NULL,
    deployment_fingerprint TEXT NOT NULL
);
INSERT INTO network_policy_revision VALUES (1, 1, '');
CREATE TABLE network_policy_rules (
    id TEXT PRIMARY KEY,
    version BIGINT NOT NULL,
    document TEXT NOT NULL
);
CREATE TABLE retention_policies (
    dataset TEXT PRIMARY KEY,
    version BIGINT NOT NULL,
    hours INTEGER NOT NULL,
    cleanup_enabled BOOLEAN NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL
);
CREATE TABLE cleanup_schedule (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    version BIGINT NOT NULL,
    enabled BOOLEAN NOT NULL,
    hour INTEGER NOT NULL,
    minute INTEGER NOT NULL,
    interval_days INTEGER NOT NULL,
    batch_size INTEGER NOT NULL,
    max_seconds INTEGER NOT NULL,
    preview_key TEXT NOT NULL,
    next_run_us BIGINT NOT NULL
);
INSERT INTO cleanup_schedule VALUES (1, 1, FALSE, 2, 0, 1, 5000, 120, '', 0);
CREATE TABLE cleanup_executions (
    id TEXT PRIMARY KEY,
    dataset TEXT NOT NULL REFERENCES retention_policies(dataset),
    trigger_type TEXT NOT NULL,
    requested_by TEXT NOT NULL,
    correlation_id TEXT NOT NULL,
    policy_version BIGINT NOT NULL,
    schedule_version BIGINT NOT NULL,
    cutoff_us BIGINT NOT NULL,
    created_us BIGINT NOT NULL,
    started_us BIGINT NOT NULL DEFAULT 0,
    finished_us BIGINT NOT NULL DEFAULT 0,
    batches INTEGER NOT NULL DEFAULT 0,
    deleted BIGINT NOT NULL DEFAULT 0,
    protected BIGINT,
    eligible BIGINT,
    status TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_cleanup_executions_queue ON cleanup_executions(status, created_us, id);
CREATE INDEX idx_cleanup_executions_history ON cleanup_executions(created_us, id);
CREATE UNIQUE INDEX idx_cleanup_executions_active ON cleanup_executions(dataset) WHERE status IN ('Pending', 'Running');
CREATE TABLE health_aggregate_hourly (
    health_check_id TEXT NOT NULL,
    bucket_us BIGINT NOT NULL,
    passed BIGINT NOT NULL,
    failed BIGINT NOT NULL,
    blocked BIGINT NOT NULL,
    unknown_count BIGINT NOT NULL,
    cancelled BIGINT NOT NULL,
    latency_sum BIGINT NOT NULL,
    latency_count BIGINT NOT NULL,
    PRIMARY KEY (health_check_id, bucket_us)
);
CREATE INDEX idx_health_aggregate_hourly_age ON health_aggregate_hourly(bucket_us, health_check_id);
CREATE TABLE health_aggregate_daily (
    health_check_id TEXT NOT NULL,
    bucket_us BIGINT NOT NULL,
    passed BIGINT NOT NULL,
    failed BIGINT NOT NULL,
    blocked BIGINT NOT NULL,
    unknown_count BIGINT NOT NULL,
    cancelled BIGINT NOT NULL,
    latency_sum BIGINT NOT NULL,
    latency_count BIGINT NOT NULL,
    PRIMARY KEY (health_check_id, bucket_us)
);
CREATE INDEX idx_health_aggregate_daily_age ON health_aggregate_daily(bucket_us, health_check_id);

-- Down
DROP TABLE health_aggregate_daily;
DROP TABLE health_aggregate_hourly;
DROP TABLE cleanup_executions;
DROP TABLE cleanup_schedule;
DROP TABLE retention_policies;
DROP TABLE network_policy_rules;
DROP TABLE network_policy_revision;
