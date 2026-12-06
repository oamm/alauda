-- Up
ALTER TABLE monitoring_agents ADD COLUMN identity_mode TEXT NOT NULL DEFAULT 'Legacy';
ALTER TABLE monitoring_agents ADD COLUMN certificate_fingerprint TEXT;
ALTER TABLE monitoring_agents ADD COLUMN certificate_key_fingerprint TEXT;
ALTER TABLE monitoring_agents ADD COLUMN certificate_pem TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN certificate_expires BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN renewal_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN renewal_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN renewed_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN staged_fingerprint TEXT;
ALTER TABLE monitoring_agents ADD COLUMN staged_key_fingerprint TEXT;
ALTER TABLE monitoring_agents ADD COLUMN staged_pem TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN staged_expires BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN staged_renewal_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN staged_until BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN enrollment_receipt TEXT;
ALTER TABLE monitoring_agents ADD COLUMN invitation_result TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX monitoring_agents_certificate_idx ON monitoring_agents(certificate_fingerprint);
CREATE UNIQUE INDEX monitoring_agents_active_certificate_key_idx ON monitoring_agents(certificate_key_fingerprint);
CREATE UNIQUE INDEX monitoring_agents_staged_certificate_idx ON monitoring_agents(staged_fingerprint);
CREATE INDEX monitoring_agents_enrollment_receipt_idx ON monitoring_agents(enrollment_receipt);
CREATE TABLE monitoring_agent_ca (
 id INTEGER PRIMARY KEY CHECK (id=1),
 certificate_pem TEXT NOT NULL,
 key_envelope TEXT NOT NULL
);
CREATE TABLE monitoring_agent_retired_certificates (
 fingerprint TEXT PRIMARY KEY,
 expires BIGINT NOT NULL
);
