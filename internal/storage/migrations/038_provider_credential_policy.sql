-- Up
INSERT INTO application_settings(setting_key,document,revision) VALUES
    ('provider_credential_policy', '{"allowRegistration":true}', 1),
    ('provider_automatic_key', '""', 1);

-- Down
DELETE FROM application_settings WHERE setting_key IN ('provider_credential_policy', 'provider_automatic_key');
