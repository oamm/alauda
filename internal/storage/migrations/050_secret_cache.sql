-- Up
ALTER TABLE secret_references ADD COLUMN cache_revision BIGINT NOT NULL DEFAULT 0;
INSERT INTO application_settings(setting_key,document,revision)
VALUES('secret_cache','{"enabled":true,"defaultTTLSeconds":300,"maxEntries":1000,"refreshOnAuthenticationFailure":true,"allowExpiredSecrets":false,"staleGraceSeconds":0}',1)
ON CONFLICT(setting_key) DO NOTHING;
