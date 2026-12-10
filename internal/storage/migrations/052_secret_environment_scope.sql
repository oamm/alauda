-- Up
ALTER TABLE secret_groups ADD COLUMN environment_ids TEXT NOT NULL DEFAULT 'null';

CREATE TABLE secret_mappings_052 (
 group_id TEXT NOT NULL REFERENCES secret_groups(id) ON DELETE CASCADE,
 secret_id TEXT NOT NULL REFERENCES secret_references(id),
 mapping_id TEXT NOT NULL,
 alias TEXT NOT NULL,
 PRIMARY KEY(group_id,mapping_id),
 UNIQUE(group_id,mapping_id,secret_id)
);
INSERT INTO secret_mappings_052(group_id,secret_id,mapping_id,alias)
 SELECT group_id,secret_id,secret_id,alias FROM secret_group_members;

CREATE TABLE health_bindings_052 (
 check_id TEXT PRIMARY KEY REFERENCES health_checks(id) ON DELETE CASCADE,
 credential_id TEXT NOT NULL REFERENCES secret_references(id),
 username_id TEXT REFERENCES secret_references(id),
 group_id TEXT, username_group_id TEXT,
 credential_mapping_id TEXT, username_mapping_id TEXT,
 document TEXT NOT NULL,
 CHECK ((group_id IS NULL) = (credential_mapping_id IS NULL)),
 CHECK ((username_group_id IS NULL) = (username_mapping_id IS NULL)),
 FOREIGN KEY(group_id,credential_mapping_id,credential_id)
  REFERENCES secret_mappings_052(group_id,mapping_id,secret_id),
 FOREIGN KEY(username_group_id,username_mapping_id,username_id)
  REFERENCES secret_mappings_052(group_id,mapping_id,secret_id)
);
INSERT INTO health_bindings_052(check_id,credential_id,username_id,group_id,username_group_id,credential_mapping_id,username_mapping_id,document)
 SELECT check_id,credential_id,username_id,group_id,username_group_id,
  CASE WHEN group_id IS NOT NULL THEN credential_id END,
  CASE WHEN username_group_id IS NOT NULL THEN username_id END,
  document FROM health_secret_bindings;

DROP TABLE health_secret_bindings;
DROP TABLE secret_group_members;
ALTER TABLE secret_mappings_052 RENAME TO secret_group_members;
ALTER TABLE health_bindings_052 RENAME TO health_secret_bindings;
CREATE UNIQUE INDEX secret_group_alias_idx ON secret_group_members(group_id,LOWER(alias));
CREATE INDEX secret_group_member_idx ON secret_group_members(secret_id);
CREATE INDEX health_secret_credential_idx ON health_secret_bindings(credential_id);
CREATE INDEX health_secret_username_idx ON health_secret_bindings(username_id);
