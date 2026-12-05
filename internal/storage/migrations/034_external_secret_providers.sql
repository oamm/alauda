-- Up
CREATE TABLE secret_providers (
 id TEXT PRIMARY KEY, revision BIGINT NOT NULL, document TEXT NOT NULL,
 name TEXT NOT NULL, environment_id TEXT NOT NULL, enabled INTEGER NOT NULL,
 verified_at TEXT, verification TEXT NOT NULL DEFAULT ''
);
CREATE TABLE secret_references (
 id TEXT PRIMARY KEY, provider_id TEXT NOT NULL REFERENCES secret_providers(id),
 revision BIGINT NOT NULL, document TEXT NOT NULL,
 name TEXT NOT NULL, service_id TEXT NOT NULL, environment_id TEXT NOT NULL, enabled INTEGER NOT NULL
);
CREATE INDEX secret_reference_provider_idx ON secret_references(provider_id);
CREATE INDEX secret_reference_scope_idx ON secret_references(environment_id,service_id,enabled);
CREATE TABLE health_secret_bindings (
 check_id TEXT PRIMARY KEY REFERENCES health_checks(id) ON DELETE CASCADE,
 credential_id TEXT NOT NULL REFERENCES secret_references(id),
 username_id TEXT REFERENCES secret_references(id),
 document TEXT NOT NULL
);
CREATE INDEX health_secret_credential_idx ON health_secret_bindings(credential_id);
CREATE INDEX health_secret_username_idx ON health_secret_bindings(username_id);
