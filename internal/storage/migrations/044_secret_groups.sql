-- Up
CREATE TABLE secret_groups (
 id TEXT PRIMARY KEY, provider_id TEXT NOT NULL REFERENCES secret_providers(id),
 name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL,
 revision BIGINT NOT NULL, created_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL DEFAULT '', updated_by TEXT NOT NULL DEFAULT ''
);
ALTER TABLE secret_references ADD COLUMN group_id TEXT REFERENCES secret_groups(id);
INSERT INTO secret_groups(id,provider_id,name,description,enabled,revision)
 SELECT 'legacy:' || id,provider_id,name,'Migrated reference; original consumption restrictions retained.',enabled,1 FROM secret_references;
UPDATE secret_references SET group_id='legacy:' || id;
CREATE INDEX secret_group_reference_idx ON secret_references(group_id);
