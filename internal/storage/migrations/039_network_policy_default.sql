-- Up
ALTER TABLE network_policy_revision ADD COLUMN default_action TEXT NOT NULL DEFAULT 'Deny'
    CHECK (default_action IN ('Allow', 'Deny'));

-- Down
ALTER TABLE network_policy_revision DROP COLUMN default_action;
