
-- Up

ALTER TABLE service_discovery_activity ADD COLUMN identified_count BIGINT NOT NULL DEFAULT 0 CHECK (identified_count >= 0);
ALTER TABLE service_discovery_activity ADD COLUMN unidentified_count BIGINT NOT NULL DEFAULT 0 CHECK (unidentified_count >= 0);
ALTER TABLE service_discovery_activity ADD COLUMN unattributed_count BIGINT NOT NULL DEFAULT 0 CHECK (unattributed_count >= 0);

CREATE TABLE discovery_consumer_relationships (
    service_id TEXT NOT NULL,
    environment_id TEXT NOT NULL,
    consumer_name TEXT NOT NULL,
    consumer_namespace TEXT NOT NULL DEFAULT '',
    first_discovered_at_us BIGINT NOT NULL,
    last_discovered_at_us BIGINT NOT NULL,
    discovery_count BIGINT NOT NULL CHECK (discovery_count >= 0),
    PRIMARY KEY (service_id, environment_id, consumer_name, consumer_namespace),
    FOREIGN KEY (service_id, environment_id)
        REFERENCES service_discovery_activity(service_id, environment_id) ON DELETE CASCADE
);

CREATE INDEX idx_discovery_consumer_outgoing ON discovery_consumer_relationships(consumer_name, consumer_namespace, environment_id, service_id);

CREATE TABLE discovery_consumer_admission (
    id INTEGER PRIMARY KEY
);
INSERT INTO discovery_consumer_admission (id) VALUES (1);

-- Down

DROP TABLE discovery_consumer_admission;
DROP TABLE discovery_consumer_relationships;
ALTER TABLE service_discovery_activity DROP COLUMN unattributed_count;
ALTER TABLE service_discovery_activity DROP COLUMN unidentified_count;
ALTER TABLE service_discovery_activity DROP COLUMN identified_count;
