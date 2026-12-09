-- Up
UPDATE application_settings
SET document='{"enabled":false,"title":"Service Status","description":"","days":0,"range":"24h","groupByCategory":false}'
WHERE setting_key='public-service-status' AND revision=1
  AND document='{"enabled":false,"title":"Service Status","description":"","days":30,"groupByCategory":false}';

-- Down
UPDATE application_settings
SET document='{"enabled":false,"title":"Service Status","description":"","days":30,"groupByCategory":false}'
WHERE setting_key='public-service-status' AND revision=1
  AND document='{"enabled":false,"title":"Service Status","description":"","days":0,"range":"24h","groupByCategory":false}';
