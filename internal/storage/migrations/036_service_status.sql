-- Up
ALTER TABLE health_checks ADD COLUMN status_visibility TEXT NOT NULL DEFAULT 'hidden'
    CHECK (status_visibility IN ('hidden', 'internal', 'public'));
ALTER TABLE health_checks ADD COLUMN status_name TEXT NOT NULL DEFAULT '';
ALTER TABLE health_checks ADD COLUMN status_description TEXT NOT NULL DEFAULT '';
ALTER TABLE health_checks ADD COLUMN status_public_category TEXT NOT NULL DEFAULT '';
ALTER TABLE health_checks ADD COLUMN status_affects_overall BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE health_checks ADD COLUMN status_revision BIGINT NOT NULL DEFAULT 0;
ALTER TABLE health_checks ADD COLUMN status_published_at TEXT;
ALTER TABLE health_checks ADD COLUMN status_published_revision TEXT;
CREATE INDEX idx_health_checks_status ON health_checks(status_visibility, id)
    WHERE deleted_at IS NULL AND status_visibility <> 'hidden';
CREATE TABLE application_settings (
    setting_key TEXT PRIMARY KEY,
    document TEXT NOT NULL,
    revision BIGINT NOT NULL
);
INSERT INTO application_settings(setting_key, document, revision)
VALUES ('public-service-status', '{"enabled":false,"title":"Service Status","description":"","days":30,"groupByCategory":false}', 1);

-- Down
DROP TABLE application_settings;
DROP INDEX idx_health_checks_status;
ALTER TABLE health_checks DROP COLUMN status_published_revision;
ALTER TABLE health_checks DROP COLUMN status_published_at;
ALTER TABLE health_checks DROP COLUMN status_revision;
ALTER TABLE health_checks DROP COLUMN status_affects_overall;
ALTER TABLE health_checks DROP COLUMN status_public_category;
ALTER TABLE health_checks DROP COLUMN status_description;
ALTER TABLE health_checks DROP COLUMN status_name;
ALTER TABLE health_checks DROP COLUMN status_visibility;
