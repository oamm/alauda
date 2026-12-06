
-- Up

CREATE TABLE service_discovery_activity (
    service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    discovery_count BIGINT NOT NULL CHECK (discovery_count >= 0),
    last_discovered_at_us BIGINT NOT NULL,
    PRIMARY KEY (service_id, environment_id)
);

CREATE INDEX idx_discovery_activity_environment ON service_discovery_activity(environment_id, service_id);

CREATE TABLE discovery_insight_writers (
    id TEXT PRIMARY KEY,
    last_batch BIGINT NOT NULL,
    updated_at_us BIGINT NOT NULL
);

CREATE INDEX idx_discovery_writers_updated ON discovery_insight_writers(updated_at_us);

-- Down

DROP TABLE discovery_insight_writers;
DROP TABLE service_discovery_activity;
