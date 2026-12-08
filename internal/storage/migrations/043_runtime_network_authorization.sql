-- Up
-- Empty is uninitialized, distinct from a persisted document with no networks.
ALTER TABLE network_policy_revision ADD COLUMN authorization_document TEXT NOT NULL DEFAULT '';

-- Down
ALTER TABLE network_policy_revision DROP COLUMN authorization_document;
