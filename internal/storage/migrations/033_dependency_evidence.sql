-- Up
ALTER TABLE health_reporter_bindings ADD COLUMN target_service_ids TEXT;
ALTER TABLE health_reporter_bindings ADD COLUMN evidence_ttl_seconds INTEGER NOT NULL DEFAULT 300;
ALTER TABLE reported_health ADD COLUMN evidence_level TEXT NOT NULL DEFAULT '';
ALTER TABLE reported_health ADD COLUMN target_instance_id TEXT NOT NULL DEFAULT '';
ALTER TABLE reported_health ADD COLUMN target_endpoint_id TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_reported_health_expiry ON reported_health(expires_at_us);
