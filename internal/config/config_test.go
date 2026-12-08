package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInvalidDeploymentYAMLDoesNotExposeScalarValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REGISTRY_CONFIG", path)
	data := []byte("secretProviders:\n  authenticationProfiles:\n    - disabled: sensitive-canary\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "sensitive-canary") {
		t.Fatal("malformed YAML must fail without including its scalar values")
	}
}

func TestDiscoveryInsightsConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REGISTRY_CONFIG", path)
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil || loaded.DiscoveryInsights != DefaultDiscoveryInsights() {
		t.Fatalf("discovery defaults: %+v, %v", loaded, err)
	}
	if err := os.WriteFile(path, []byte("discoveryInsights:\n  enabled: false\n  flushInterval: 30s\n  recentlyDiscoveredThreshold: 2h\n  inactiveThreshold: 48h\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = Load()
	if err != nil || loaded.DiscoveryInsights.Enabled ||
		loaded.DiscoveryInsights.FlushInterval != 30*time.Second ||
		loaded.DiscoveryInsights.RecentlyDiscoveredThreshold != 2*time.Hour ||
		loaded.DiscoveryInsights.InactiveThreshold != 48*time.Hour {
		t.Fatalf("discovery overrides: %+v, %v", loaded, err)
	}
	for _, change := range []func(*DiscoveryInsightsConfig){
		func(c *DiscoveryInsightsConfig) { c.FlushInterval = 0 },
		func(c *DiscoveryInsightsConfig) { c.RecentlyDiscoveredThreshold = 0 },
		func(c *DiscoveryInsightsConfig) { c.InactiveThreshold = c.RecentlyDiscoveredThreshold },
		func(c *DiscoveryInsightsConfig) { c.ConsumerTracking.MaxConsumersPerService = 0 },
		func(c *DiscoveryInsightsConfig) { c.ConsumerTracking.MaxConsumerRelationships = -1 },
		func(c *DiscoveryInsightsConfig) { c.ConsumerTracking.MaxConsumerNameLength = 129 },
		func(c *DiscoveryInsightsConfig) { c.ConsumerTracking.MaxConsumerNamespaceLength = 0 },
	} {
		cfg := defaultConfig()
		change(&cfg.DiscoveryInsights)
		if err := cfg.Validate(); err == nil {
			t.Fatal("invalid discovery configuration was accepted")
		}
	}
	if err := os.WriteFile(path, []byte("discoveryInsights:\n  consumerTracking:\n    enabled: false\n    maxConsumersPerService: 20\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	consumer := loaded.DiscoveryInsights.ConsumerTracking
	if !loaded.DiscoveryInsights.Enabled || consumer.Enabled || consumer.MaxConsumersPerService != 20 ||
		consumer.MaxConsumerRelationships != 100000 || consumer.MaxConsumerNameLength != 128 || consumer.MaxConsumerNamespaceLength != 128 {
		t.Fatalf("consumer overrides: %+v", consumer)
	}
}

func TestValidateRejectsInvalidPort(t *testing.T) {
	cfg := defaultConfig()
	cfg.Server.Port = 70000
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected invalid port error")
	}
}

func TestValidateRequiresAuthBootstrapOutsideDev(t *testing.T) {
	cfg := defaultConfig()
	cfg.Auth.BootstrapCredentialPath = ""
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected bootstrap credential path error")
	}
}

func TestValidateRejectsDefaultConfigWithoutBootstrap(t *testing.T) {
	cfg := defaultConfig()
	cfg.Auth.SessionCookieName = ""
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected session cookie name error")
	}
}

func TestValidateRejectsDisabledAuthOutsideDev(t *testing.T) {
	cfg := defaultConfig()
	cfg.Auth.Enabled = false
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected disabled auth to be rejected outside dev mode")
	}
}

func TestAgentEnvironmentRequiresAuthenticatedTLS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("health:\n  allowedPorts: [6379]\nagents:\n  enabled: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	t.Setenv("REGISTRY_DEV_MODE", "true")
	t.Setenv("REGISTRY_AUTH_ENABLED", "true")
	t.Setenv("REGISTRY_AGENTS_ENABLED", "true")
	t.Setenv("REGISTRY_AGENTS_CORE_URL", "https://core.example.test:9700")
	t.Setenv("REGISTRY_TLS_CERT", "core.pem")
	t.Setenv("REGISTRY_TLS_KEY", "core-key.pem")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Agents.Enabled || cfg.Agents.CoreURL != "https://core.example.test:9700" ||
		cfg.Server.TLSCert != "core.pem" || cfg.Server.TLSKey != "core-key.pem" {
		t.Fatal("agent environment did not override launcher settings")
	}
	if len(cfg.Health.AllowedPorts) != 1 || cfg.Health.AllowedPorts[0] != 6379 {
		t.Fatal("agent environment changed the configured network policy")
	}

	for _, tc := range []struct {
		name, variable, value string
	}{
		{"plaintext origin", "REGISTRY_AGENTS_CORE_URL", "http://core.example.test:9700"},
		{"missing origin", "REGISTRY_AGENTS_CORE_URL", ""},
		{"missing certificate", "REGISTRY_TLS_CERT", ""},
		{"missing key", "REGISTRY_TLS_KEY", ""},
		{"authentication disabled", "REGISTRY_AUTH_ENABLED", "false"},
		{"invalid activation flag", "REGISTRY_AGENTS_ENABLED", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.variable, tc.value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid agent configuration was accepted")
			}
		})
	}
}

func TestLoadAppliesEnvironmentOverrides(t *testing.T) {
	t.Setenv("REGISTRY_CONFIG", emptyNetworkConfigFixture(t))
	t.Setenv("REGISTRY_PORT", "9800")
	t.Setenv("REGISTRY_ADDRESS", "127.0.0.1")
	t.Setenv("REGISTRY_LOG_LEVEL", "debug")
	t.Setenv("REGISTRY_DEV_MODE", "true")
	t.Setenv("REGISTRY_STORAGE_PATH", ":memory:")
	t.Setenv("REGISTRY_HEALTH_WORKERS", "7")
	t.Setenv("REGISTRY_TELEMETRY_ENABLED", "false")
	t.Setenv("REGISTRY_OTLP_ENDPOINT", "http://collector:4317")
	t.Setenv("REGISTRY_AUTH_ENABLED", "true")
	t.Setenv("REGISTRY_BOOTSTRAP_ADMIN_USERNAME", "root")
	t.Setenv("REGISTRY_BOOTSTRAP_ADMIN_EMAIL", "root@example.test")
	t.Setenv("REGISTRY_BOOTSTRAP_CREDENTIAL_PATH", "./tmp/bootstrap")
	t.Setenv("REGISTRY_AUTH_SESSION_COOKIE", "test_session")
	t.Setenv("REGISTRY_AUTH_TOKEN_TTL", "2h")
	t.Setenv("REGISTRY_RATE_LIMIT_ENABLED", "true")
	t.Setenv("REGISTRY_RATE_LIMIT_REQUESTS_PER_MINUTE", "120")
	t.Setenv("REGISTRY_RATE_LIMIT_BURST", "12")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Server.Port != 9800 || cfg.Server.Address != "127.0.0.1" || cfg.Server.LogLevel != "debug" || !cfg.Server.DevMode {
		t.Fatalf("server env overrides not applied: %+v", cfg.Server)
	}
	if cfg.Storage.Path != ":memory:" || cfg.Health.WorkerCount != 7 {
		t.Fatalf("storage/health env overrides not applied: storage=%+v health=%+v", cfg.Storage, cfg.Health)
	}
	if cfg.Telemetry.Enabled || cfg.Telemetry.OTLPEndpoint != "http://collector:4317" {
		t.Fatalf("telemetry env overrides not applied: %+v", cfg.Telemetry)
	}
	if !cfg.Auth.Enabled || cfg.Auth.BootstrapAdminUsername != "root" || cfg.Auth.TokenTTL != 2*time.Hour || cfg.Auth.BootstrapCredentialPath != "./tmp/bootstrap" || cfg.Auth.SessionCookieName != "test_session" {
		t.Fatalf("auth env overrides not applied: %+v", cfg.Auth)
	}
	if !cfg.RateLimit.Enabled || cfg.RateLimit.RequestsPerMinute != 120 || cfg.RateLimit.Burst != 12 {
		t.Fatalf("rate limit env overrides not applied: %+v", cfg.RateLimit)
	}
}

func TestLoadBuildsPostgresURLFromComponentEnvironment(t *testing.T) {
	t.Setenv("REGISTRY_CONFIG", emptyNetworkConfigFixture(t))
	t.Setenv("REGISTRY_DEV_MODE", "true")
	t.Setenv("ALAUDA_POSTGRES_HOST", "host.docker.internal")
	t.Setenv("ALAUDA_POSTGRES_PORT", "5432")
	t.Setenv("ALAUDA_POSTGRES_USER", "elephas")
	t.Setenv("ALAUDA_POSTGRES_PASSWORD", "15Qx(8qo<%,2")
	t.Setenv("ALAUDA_POSTGRES_DATABASE", "alauda")
	t.Setenv("ALAUDA_POSTGRES_SSLMODE", "disable")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	parsed, err := url.Parse(cfg.Storage.Connection)
	if err != nil {
		t.Fatalf("parse generated connection: %v", err)
	}
	if cfg.Storage.Provider != "postgres" || parsed.Scheme != "postgres" || parsed.Host != "host.docker.internal:5432" || parsed.Path != "/alauda" {
		t.Fatalf("unexpected generated connection: provider=%s connection=%s", cfg.Storage.Provider, cfg.Storage.Connection)
	}
	if parsed.User.Username() != "elephas" {
		t.Fatalf("username = %q, want elephas", parsed.User.Username())
	}
	if password, _ := parsed.User.Password(); password != "15Qx(8qo<%,2" {
		t.Fatalf("password = %q, want original password", password)
	}
	if parsed.Query().Get("sslmode") != "disable" {
		t.Fatalf("sslmode = %q, want disable", parsed.Query().Get("sslmode"))
	}
}

func TestLoadUnwrapsQuotedDatabaseURL(t *testing.T) {
	t.Setenv("REGISTRY_CONFIG", emptyNetworkConfigFixture(t))
	t.Setenv("REGISTRY_DEV_MODE", "true")
	t.Setenv("ALAUDA_STORAGE_PROVIDER", "postgres")
	t.Setenv("ALAUDA_DATABASE_URL", "'postgres://elephas:secret@db.example.test:5432/alauda?sslmode=require'")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Storage.Connection != "postgres://elephas:secret@db.example.test:5432/alauda?sslmode=require" {
		t.Fatalf("connection = %q", cfg.Storage.Connection)
	}
}

func TestLoadReadsYAMLConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(`
server:
  address: 127.0.0.1
  port: 9900
  devMode: true
  readTimeout: 3s
  writeTimeout: 4s
storage:
  provider: sqlite
  connectionString: ":memory:"
  path: ":memory:"
health:
  workerCount: 3
  checkInterval: 2s
  checkQueueCapacity: 10
  resultRetentionHours: 12
auth:
  tokenTTL: 30m
rateLimit:
  enabled: true
  requestsPerMinute: 60
  burst: 6
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("REGISTRY_CONFIG", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Port != 9900 || cfg.Server.ReadTimeout != 3*time.Second || cfg.Storage.Path != ":memory:" {
		t.Fatalf("yaml config not applied: %+v", cfg)
	}
}

func TestValidateRejectsInvalidCoreSettings(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{name: "empty address", mutate: func(c *Config) { c.Server.Address = "" }},
		{name: "nonpositive timeouts", mutate: func(c *Config) { c.Server.ReadTimeout = 0 }},
		{name: "empty SQLite connection", mutate: func(c *Config) { c.Storage.Provider = "sqlite"; c.Storage.Connection = ""; c.Storage.Path = "" }},
		{name: "unsupported provider", mutate: func(c *Config) { c.Storage.Provider = "mysql" }},
		{name: "nonpositive workers", mutate: func(c *Config) { c.Health.WorkerCount = 0 }},
		{name: "nonpositive interval", mutate: func(c *Config) { c.Health.CheckInterval = 0 }},
		{name: "nonpositive queue", mutate: func(c *Config) { c.Health.CheckQueueCapacity = 0 }},
		{name: "nonpositive retention", mutate: func(c *Config) { c.Health.ResultRetentionHours = 0 }},
		{name: "nonpositive token ttl", mutate: func(c *Config) { c.Auth.TokenTTL = 0 }},
		{name: "nonpositive rate limit rpm", mutate: func(c *Config) {
			c.RateLimit.Enabled = true
			c.RateLimit.RequestsPerMinute = 0
		}},
		{name: "nonpositive rate limit burst", mutate: func(c *Config) {
			c.RateLimit.Enabled = true
			c.RateLimit.Burst = 0
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultConfig()
			tc.mutate(cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}
