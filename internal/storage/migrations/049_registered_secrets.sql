-- Up
CREATE TABLE secret_definitions_new (
 id TEXT PRIMARY KEY, provider_id TEXT REFERENCES secret_providers(id),
 revision BIGINT NOT NULL, document TEXT NOT NULL,
 name TEXT NOT NULL, service_id TEXT NOT NULL, environment_id TEXT NOT NULL, enabled INTEGER NOT NULL,
 envelope TEXT NOT NULL DEFAULT '',
 CHECK ((provider_id IS NULL AND envelope<>'') OR (provider_id IS NOT NULL AND envelope=''))
);
INSERT INTO secret_definitions_new(id,provider_id,revision,document,name,service_id,environment_id,enabled)
 SELECT id,provider_id,revision,document,name,service_id,environment_id,enabled FROM secret_references;

CREATE TABLE secret_collections_new (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
 environment_id TEXT NOT NULL DEFAULT '', enabled INTEGER NOT NULL, revision BIGINT NOT NULL,
 created_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL DEFAULT '', updated_by TEXT NOT NULL DEFAULT ''
);
INSERT INTO secret_collections_new(id,name,description,enabled,revision,created_at,updated_at,created_by,updated_by)
 SELECT id,name,description,enabled,revision,created_at,updated_at,created_by,updated_by FROM secret_groups;

CREATE TABLE secret_group_members (
 group_id TEXT NOT NULL REFERENCES secret_collections_new(id) ON DELETE CASCADE,
 secret_id TEXT NOT NULL REFERENCES secret_definitions_new(id),
 alias TEXT NOT NULL,
 PRIMARY KEY(group_id,secret_id)
);
CREATE UNIQUE INDEX secret_group_alias_idx ON secret_group_members(group_id,LOWER(alias));
CREATE INDEX secret_group_member_idx ON secret_group_members(secret_id);
INSERT INTO secret_group_members(group_id,secret_id,alias)
 SELECT group_id,id,COALESCE(NULLIF(json_extract(document,'$.alias'),''),'value')
 FROM secret_references WHERE group_id IS NOT NULL;

CREATE TABLE health_secret_bindings_new (
 check_id TEXT PRIMARY KEY REFERENCES health_checks(id) ON DELETE CASCADE,
 credential_id TEXT NOT NULL REFERENCES secret_definitions_new(id),
 username_id TEXT REFERENCES secret_definitions_new(id),
 group_id TEXT, username_group_id TEXT,
 document TEXT NOT NULL,
 FOREIGN KEY(group_id,credential_id) REFERENCES secret_group_members(group_id,secret_id),
 FOREIGN KEY(username_group_id,username_id) REFERENCES secret_group_members(group_id,secret_id)
);
INSERT INTO health_secret_bindings_new(check_id,credential_id,username_id,group_id,username_group_id,document)
 SELECT b.check_id,b.credential_id,b.username_id,
  CASE WHEN c.group_id=json_extract(b.document,'$.groupId') THEN c.group_id END,
  CASE WHEN u.group_id=json_extract(b.document,'$.groupId') THEN u.group_id END,b.document
 FROM health_secret_bindings b JOIN secret_references c ON c.id=b.credential_id
 LEFT JOIN secret_references u ON u.id=b.username_id;

DROP TABLE health_secret_bindings;
DROP TABLE secret_references;
DROP TABLE secret_groups;
ALTER TABLE secret_definitions_new RENAME TO secret_references;
ALTER TABLE secret_collections_new RENAME TO secret_groups;
ALTER TABLE health_secret_bindings_new RENAME TO health_secret_bindings;
CREATE INDEX secret_reference_provider_idx ON secret_references(provider_id);
CREATE INDEX secret_reference_scope_idx ON secret_references(environment_id,service_id,enabled);
CREATE INDEX health_secret_credential_idx ON health_secret_bindings(credential_id);
CREATE INDEX health_secret_username_idx ON health_secret_bindings(username_id);
