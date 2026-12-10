package config

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/address"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/httpaccess"
	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

// Config represents the registry configuration
type Config struct {
	Agents struct {
		Enabled                     bool                    `yaml:"enabled"`
		CoreURL                     string                  `yaml:"coreUrl"`
		OfflineAuthorizationSeconds int                     `yaml:"offlineAuthorizationSeconds"`
		Certificates                AgentCertificatesConfig `yaml:"certificates"`
	} `yaml:"agents"`
	SecretProviders struct {
		EnableDevelopmentResolution bool                                `yaml:"enableDevelopmentResolution"`
		AuthenticationProfiles      []secrets.Profile                   `yaml:"authenticationProfiles"`
		ApplicationCredentials      secrets.ApplicationCredentialConfig `yaml:"applicationCredentials"`
	} `yaml:"secretProviders"`
	NetworkSecurity     NetworkSecurityConfig   `yaml:"networkSecurity"`
	Server              ServerConfig            `yaml:"server"`
	Storage             StorageConfig           `yaml:"storage"`
	Health              HealthConfig            `yaml:"health"`
	Telemetry           TelemetryConfig         `yaml:"telemetry"`
	Alerts              AlertsConfig            `yaml:"alerts"`
	Auth                AuthConfig              `yaml:"auth"`
	RateLimit           RateLimitConfig         `yaml:"rateLimit"`
	DiscoveryInsights   DiscoveryInsightsConfig `yaml:"discoveryInsights"`
	ServiceTopology     ServiceTopologyConfig   `yaml:"serviceTopology"`
	EnforceOperational  []string                `yaml:"enforceOperational"`
	EnforcedOperational map[string]bool         `yaml:"-"`
	OperationalOrigins  map[string]string       `yaml:"-"`
}

type ServiceTopologyConfig struct {
	DefaultDepth    int `yaml:"defaultDepth"`
	MaxDepth        int `yaml:"maxDepth"`
	DefaultMaxNodes int `yaml:"defaultMaxNodes"`
	MaxNodes        int `yaml:"maxNodes"`
	MaxEdges        int `yaml:"maxEdges"`
}

func DefaultServiceTopology() ServiceTopologyConfig {
	return ServiceTopologyConfig{DefaultDepth: 1, MaxDepth: 3, DefaultMaxNodes: 100, MaxNodes: 250, MaxEdges: 500}
}

type DiscoveryInsightsConfig struct {
	Enabled                     bool                      `yaml:"enabled"`
	FlushInterval               time.Duration             `yaml:"flushInterval"`
	RecentlyDiscoveredThreshold time.Duration             `yaml:"recentlyDiscoveredThreshold"`
	InactiveThreshold           time.Duration             `yaml:"inactiveThreshold"`
	ConsumerTracking            discovery.ConsumerOptions `yaml:"consumerTracking"`
}

func DefaultDiscoveryInsights() DiscoveryInsightsConfig {
	return DiscoveryInsightsConfig{
		Enabled: true, FlushInterval: 15 * time.Second,
		RecentlyDiscoveredThreshold: time.Hour, InactiveThreshold: 24 * time.Hour,
		ConsumerTracking: discovery.DefaultConsumerOptions(),
	}
}

// ServerConfig represents server configuration
type ServerConfig struct {
	Address             string            `yaml:"address"`
	Port                int               `yaml:"port"`
	HTTPPort            int               `yaml:"httpPort"`
	API                 httpaccess.Policy `yaml:"api"`
	TLSCert             string            `yaml:"tlsCert"`
	TLSKey              string            `yaml:"tlsKey"`
	TLSModeSetting      string            `yaml:"tlsMode"`
	TLSOwnership        string            `yaml:"tlsOwnership"`
	TLSHosts            []string          `yaml:"tlsHosts"`
	TLSDirectory        string            `yaml:"tlsDirectory"`
	TLSActivationCAFile string            `yaml:"tlsActivationCAFile"`
	TLSAutoRenew        *bool             `yaml:"tlsAutoRenew"`
	PublicBaseURL       string            `yaml:"publicBaseURL"`
	TrustedProxies      []string          `yaml:"trustedProxies"`
	TLSOrigins          map[string]string `yaml:"-"`
	DevMode             bool              `yaml:"devMode"`
	LogLevel            string            `yaml:"logLevel"`
	ReadTimeout         time.Duration     `yaml:"readTimeout"`
	WriteTimeout        time.Duration     `yaml:"writeTimeout"`
}

// StorageConfig represents storage configuration
type StorageConfig struct {
	PostgresMinimumTLSMode string        `yaml:"postgresMinimumTLSMode"`
	Provider               string        `yaml:"provider"`
	Connection             string        `yaml:"connectionString"`
	Path                   string        `yaml:"path"`
	BusyTimeout            time.Duration `yaml:"busyTimeout"`
}

// HealthConfig represents health check configuration
type HealthConfig struct {
	MinimumTLSMode            string `yaml:"minimumTLSMode"`
	TLSRootCAFile             string `yaml:"tlsRootCAFile"`
	monitoringRoots           *x509.CertPool
	AllowedDNSNames           []string      `yaml:"allowedDnsNames"`
	AllowedNetworksAsBoundary bool          `yaml:"allowedNetworksAsBoundary"`
	AllowedNetworks           []string      `yaml:"allowedNetworks"`
	AllowedPorts              []int         `yaml:"allowedPorts"`
	PerDestination            int           `yaml:"perDestination"`
	WorkerCount               int           `yaml:"workerCount"`
	CheckInterval             time.Duration `yaml:"checkInterval"`
	DefaultTimeout            time.Duration `yaml:"defaultTimeout"`
	DefaultFailureThreshold   int           `yaml:"defaultFailureThreshold"`
	DefaultSuccessThreshold   int           `yaml:"defaultSuccessThreshold"`
	ResultRetentionExplicit   bool          `yaml:"-"`
	ResultRetentionHours      int           `yaml:"resultRetentionHours"`
	CheckQueueCapacity        int           `yaml:"checkQueueCapacity"`
	ResultQueueCapacity       int           `yaml:"resultQueueCapacity"`
}

// TelemetryConfig represents telemetry configuration
type TelemetryConfig struct {
	Enabled        bool   `yaml:"enabled"`
	OTLPEndpoint   string `yaml:"otlpEndpoint"`
	ServiceName    string `yaml:"serviceName"`
	ServiceVersion string `yaml:"serviceVersion"`
}

// AlertsConfig represents alerts configuration
type AlertsConfig struct {
	WebhookTargets map[string]string `yaml:"webhookTargets"`
	Enabled        bool              `yaml:"enabled"`
	Cooldown       time.Duration     `yaml:"cooldown"`
	MaxRetries     int               `yaml:"maxRetries"`
}

// AuthConfig controls local authentication and API token authorization.
type RegistryWriter struct {
	ApplicationKeyID string `yaml:"applicationKeyId"`
	ServiceID        string `yaml:"serviceId"`
	EnvironmentID    string `yaml:"environmentId"`
}
type AuthConfig struct {
	RegistryWriters         []RegistryWriter `yaml:"registryWriters"`
	Enabled                 bool             `yaml:"enabled"`
	BootstrapAdminUsername  string           `yaml:"bootstrapAdminUsername"`
	BootstrapAdminEmail     string           `yaml:"bootstrapAdminEmail"`
	BootstrapCredentialPath string           `yaml:"bootstrapCredentialPath"`
	TokenTTL                time.Duration    `yaml:"tokenTTL"`
	SessionCookieName       string           `yaml:"sessionCookieName"`
}

// RateLimitConfig controls API request throttling.
type RateLimitConfig struct {
	Enabled           bool `yaml:"enabled"`
	RequestsPerMinute int  `yaml:"requestsPerMinute"`
	Burst             int  `yaml:"burst"`
}

// Load loads configuration from file or environment variables
func Load() (*Config, error) {
	cfg := defaultConfig()
	var rawConfig []byte
	agentsSource := "Core default"

	// Try to load from file if specified
	configFile := os.Getenv("REGISTRY_CONFIG")
	if configFile == "" {
		configFile = "config.yaml"
	}

	if _, err := os.Stat(configFile); err != nil && os.Getenv("REGISTRY_CONFIG") != "" {
		return nil, errors.New("the configured REGISTRY_CONFIG file is unavailable")
	} else if err == nil {
		data, err := os.ReadFile(configFile)
		if err != nil {
			return nil, err
		}
		if err := validateNetworkSecurityYAML(data); err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, errors.New("invalid deployment YAML; check its syntax and field types")
		}
		var explicitFields struct {
			Agents struct {
				Enabled *bool `yaml:"enabled"`
			} `yaml:"agents"`
			Health struct {
				RetentionHours *int `yaml:"resultRetentionHours"`
			} `yaml:"health"`
		}
		if err := yaml.Unmarshal(data, &explicitFields); err != nil {
			return nil, errors.New("invalid explicit field in deployment YAML")
		}
		cfg.Health.ResultRetentionExplicit = explicitFields.Health.RetentionHours != nil
		if explicitFields.Agents.Enabled != nil {
			agentsSource = "Deployment YAML (agents.enabled)"
		}
		rawConfig = data
	}

	if err := cfg.loadNetworkSecurityEnvironment(); err != nil {
		return nil, err
	}
	cfg.OperationalOrigins = map[string]string{}
	if err := cfg.operationalSources(rawConfig); err != nil {
		return nil, errors.New("invalid deployment YAML while resolving operational settings")
	}
	enforced := cfg.EnforceOperational
	if value, present := os.LookupEnv("REGISTRY_ENFORCE_OPERATIONAL"); present {
		enforced = strings.FieldsFunc(value, func(r rune) bool { return r == ',' })
	}
	cfg.EnforcedOperational = map[string]bool{}
	known := cfg.OperationalState().Bootstrap
	for _, key := range enforced {
		key = strings.TrimSpace(key)
		if _, ok := known[key]; !ok {
			return nil, errors.New("enforceOperational contains an unsupported property")
		}
		cfg.EnforcedOperational[key] = true
	}

	// Override with environment variables
	if port := os.Getenv("REGISTRY_PORT"); port != "" {
		if parsed, err := strconv.Atoi(port); err == nil {
			cfg.Server.Port = parsed
		}
	}
	if addr := os.Getenv("REGISTRY_ADDRESS"); addr != "" {
		cfg.Server.Address = addr
	}
	if cert := os.Getenv("REGISTRY_TLS_CERT"); cert != "" {
		cfg.Server.TLSCert = cert
	}
	if key := os.Getenv("REGISTRY_TLS_KEY"); key != "" {
		cfg.Server.TLSKey = key
	}
	if err := cfg.Server.applyTLSEnvironment(); err != nil {
		return nil, err
	}
	if err := cfg.Server.applyHTTPEnvironment(); err != nil {
		return nil, err
	}
	cfg.Server.TLSOrigins["agentsEnabled"] = agentsSource
	if enabled := os.Getenv("REGISTRY_AGENTS_ENABLED"); enabled != "" {
		parsed, err := strconv.ParseBool(enabled)
		if err != nil {
			return nil, errors.New("REGISTRY_AGENTS_ENABLED must be a boolean")
		}
		cfg.Agents.Enabled = parsed
		cfg.Server.TLSOrigins["agentsEnabled"] = "Environment variable REGISTRY_AGENTS_ENABLED"
	}
	if origin := os.Getenv("REGISTRY_AGENTS_CORE_URL"); origin != "" {
		cfg.Agents.CoreURL = origin
	}
	if logLevel := os.Getenv("REGISTRY_LOG_LEVEL"); logLevel != "" {
		cfg.Server.LogLevel = logLevel
		cfg.OperationalOrigins[LogLevelProperty] = "Environment variable"
	}
	if dev := os.Getenv("REGISTRY_DEV_MODE"); dev != "" {
		if parsed, err := strconv.ParseBool(dev); err == nil {
			cfg.Server.DevMode = parsed
		}
	}
	if dbPath := os.Getenv("REGISTRY_STORAGE_PATH"); dbPath != "" {
		cfg.Storage.Path = dbPath
	}
	if provider := os.Getenv("ALAUDA_STORAGE_PROVIDER"); provider != "" {
		cfg.Storage.Provider = provider
	}
	if mode := os.Getenv("ALAUDA_POSTGRES_MINIMUM_TLS_MODE"); mode != "" {
		cfg.Storage.PostgresMinimumTLSMode = mode
	}
	if connection := os.Getenv("ALAUDA_DATABASE_URL"); connection != "" {
		cfg.Storage.Connection = unwrapEnvValue(connection)
	} else if (cfg.Storage.Provider == "" || cfg.Storage.Provider == "postgres") && postgresEnvironmentPresent() {
		cfg.Storage.Provider = "postgres"
		cfg.Storage.Connection = postgresConnectionFromEnvironment(cfg.Storage.Connection)
	}
	if workers := os.Getenv("REGISTRY_HEALTH_WORKERS"); workers != "" {
		if parsed, err := strconv.Atoi(workers); err == nil && parsed > 0 {
			cfg.Health.WorkerCount = parsed
			cfg.OperationalOrigins[WorkerCountProperty] = "Environment variable"
		}
	}
	if telemetry := os.Getenv("REGISTRY_TELEMETRY_ENABLED"); telemetry != "" {
		if parsed, err := strconv.ParseBool(telemetry); err == nil {
			cfg.Telemetry.Enabled = parsed
		}
	}
	if endpoint := os.Getenv("REGISTRY_OTLP_ENDPOINT"); endpoint != "" {
		cfg.Telemetry.OTLPEndpoint = endpoint
	}
	if authEnabled := os.Getenv("REGISTRY_AUTH_ENABLED"); authEnabled != "" {
		if parsed, err := strconv.ParseBool(authEnabled); err == nil {
			cfg.Auth.Enabled = parsed
		}
	}
	if username := os.Getenv("REGISTRY_BOOTSTRAP_ADMIN_USERNAME"); username != "" {
		cfg.Auth.BootstrapAdminUsername = username
	}
	if email := os.Getenv("REGISTRY_BOOTSTRAP_ADMIN_EMAIL"); email != "" {
		cfg.Auth.BootstrapAdminEmail = email
	}
	if credentialPath := os.Getenv("REGISTRY_BOOTSTRAP_CREDENTIAL_PATH"); credentialPath != "" {
		cfg.Auth.BootstrapCredentialPath = credentialPath
	}
	if cookieName := os.Getenv("REGISTRY_AUTH_SESSION_COOKIE"); cookieName != "" {
		cfg.Auth.SessionCookieName = cookieName
	}
	if ttl := os.Getenv("REGISTRY_AUTH_TOKEN_TTL"); ttl != "" {
		if parsed, err := time.ParseDuration(ttl); err == nil && parsed > 0 {
			cfg.Auth.TokenTTL = parsed
		}
	}
	if rateLimitEnabled := os.Getenv("REGISTRY_RATE_LIMIT_ENABLED"); rateLimitEnabled != "" {
		if parsed, err := strconv.ParseBool(rateLimitEnabled); err == nil {
			cfg.RateLimit.Enabled = parsed
		}
	}
	if rpm := os.Getenv("REGISTRY_RATE_LIMIT_REQUESTS_PER_MINUTE"); rpm != "" {
		if parsed, err := strconv.Atoi(rpm); err == nil && parsed > 0 {
			cfg.RateLimit.RequestsPerMinute = parsed
		}
	}
	if burst := os.Getenv("REGISTRY_RATE_LIMIT_BURST"); burst != "" {
		if parsed, err := strconv.Atoi(burst); err == nil && parsed > 0 {
			cfg.RateLimit.Burst = parsed
		}
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func isPostgresURL(connection string) bool {
	return strings.HasPrefix(connection, "postgres://") || strings.HasPrefix(connection, "postgresql://")
}

func postgresEnvironmentPresent() bool {
	for _, name := range []string{
		"ALAUDA_POSTGRES_HOST",
		"ALAUDA_POSTGRES_PORT",
		"ALAUDA_POSTGRES_USER",
		"ALAUDA_POSTGRES_PASSWORD",
		"ALAUDA_POSTGRES_DATABASE",
		"ALAUDA_POSTGRES_SSLMODE",
	} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	return false
}

func postgresConnectionFromEnvironment(fallback string) string {
	parsed, _ := url.Parse(fallback)
	query := url.Values{}
	user := "registry"
	var password string
	host := "localhost"
	port := "5432"
	database := "registry"
	sslmode := "verify-full"

	if parsed != nil && isPostgresURL(fallback) {
		var err error
		query, err = url.ParseQuery(parsed.RawQuery)
		if err != nil {
			return fallback
		}
		if parsed.User != nil {
			user = parsed.User.Username()
			if value, ok := parsed.User.Password(); ok {
				password = value
			}
		}
		if parsed.Hostname() != "" {
			host = parsed.Hostname()
		}
		if parsed.Port() != "" {
			port = parsed.Port()
		}
		if path := strings.TrimPrefix(parsed.Path, "/"); path != "" {
			database = path
		}
	}

	if value := os.Getenv("ALAUDA_POSTGRES_USER"); value != "" {
		user = value
	}
	if value := os.Getenv("ALAUDA_POSTGRES_PASSWORD"); value != "" {
		password = value
	}
	if value := os.Getenv("ALAUDA_POSTGRES_HOST"); value != "" {
		host = value
	}
	if value := os.Getenv("ALAUDA_POSTGRES_PORT"); value != "" {
		port = value
	}
	if value := os.Getenv("ALAUDA_POSTGRES_DATABASE"); value != "" {
		database = value
	}
	if value := os.Getenv("ALAUDA_POSTGRES_SSLMODE"); value != "" {
		query.Set("sslmode", value)
	} else if !query.Has("sslmode") {
		query.Set("sslmode", sslmode)
	}

	connection := &url.URL{
		Scheme: "postgres",
		User:   url.User(user),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + database,
	}
	if password != "" {
		connection.User = url.UserPassword(user, password)
	}
	connection.RawQuery = query.Encode()
	return connection.String()
}

func unwrapEnvValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 2 {
		return value
	}
	if (value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"') {
		return value[1 : len(value)-1]
	}
	return value
}

func (c *Config) Validate() error {
	if _, err := c.NetworkDeployment(); err != nil {
		return err
	}
	if err := c.Server.validateHTTP(); err != nil {
		return err
	}
	if _, err := c.ServerTLS(); err != nil {
		return err
	}
	if c.Agents.OfflineAuthorizationSeconds < 0 || c.Agents.OfflineAuthorizationSeconds > int(agentwire.MaxOfflineGrant/time.Second) {
		return errors.New("agents.offlineAuthorizationSeconds must be between 0 and 300")
	}
	if c.Agents.Certificates.Managed {
		if _, _, _, err := c.Agents.Certificates.Policy(); err != nil {
			return err
		}
	}
	if c.Agents.Enabled {
		if _, e := agentwire.Origin(c.Agents.CoreURL); e != nil || !c.Server.NativeTLS() || !c.Auth.Enabled {
			return fmt.Errorf("agents require a trusted HTTPS origin, native server TLS (auto or manual), and authentication")
		}
	}
	seenWriters := make(map[RegistryWriter]bool)
	for _, grant := range c.Auth.RegistryWriters {
		if seenWriters[grant] {
			return fmt.Errorf("duplicate registry writer grant")
		}
		for _, value := range []string{grant.ServiceID, grant.EnvironmentID, grant.ApplicationKeyID} {
			id, err := uuid.Parse(value)
			if err != nil || id == uuid.Nil || id.String() != value {
				return fmt.Errorf("registry writer grant requires canonical resource IDs")
			}
		}
		seenWriters[grant] = true
	}
	for target, ip := range c.Alerts.WebhookTargets {
		if _, _, err := address.WebhookTarget(target, ip); err != nil {
			return err
		}
	}
	if c.SecretProviders.EnableDevelopmentResolution && (!c.Server.DevMode || !c.Auth.Enabled) {
		return fmt.Errorf("Core credential resolution requires authenticated development mode")
	}
	for _, name := range c.Health.AllowedDNSNames {
		host, err := address.NormalizeHost(name)
		if err != nil || net.ParseIP(host) != nil {
			return fmt.Errorf("health.allowedDnsNames requires exact hostnames")
		}
	}
	for _, raw := range c.Health.AllowedNetworks {
		if _, err := netip.ParsePrefix(raw); err != nil {
			return fmt.Errorf("health.allowedNetworks requires valid CIDR ranges")
		}
	}
	for _, port := range c.Health.AllowedPorts {
		if port < 1 || port > 65535 {
			return fmt.Errorf("health.allowedPorts must contain ports from 1 through 65535")
		}
	}
	if c.Health.PerDestination < 0 {
		return fmt.Errorf("health.perDestination must be positive when configured")
	}
	if t := c.ServiceTopology; t.DefaultDepth < 1 || t.DefaultDepth > t.MaxDepth || t.MaxDepth > 3 ||
		t.DefaultMaxNodes < 1 || t.DefaultMaxNodes > t.MaxNodes || t.MaxNodes > 250 || t.MaxEdges < 1 || t.MaxEdges > 500 {
		return fmt.Errorf("serviceTopology requires depth limits within 1–3, node limits within 1–250, and an edge limit within 1–500")
	}
	if c.DiscoveryInsights.FlushInterval <= 0 || c.DiscoveryInsights.RecentlyDiscoveredThreshold <= 0 || c.DiscoveryInsights.InactiveThreshold <= 0 {
		return fmt.Errorf("discoveryInsights durations must be positive")
	}
	if c.DiscoveryInsights.InactiveThreshold <= c.DiscoveryInsights.RecentlyDiscoveredThreshold {
		return fmt.Errorf("discoveryInsights.inactiveThreshold must exceed recentlyDiscoveredThreshold")
	}
	consumer := c.DiscoveryInsights.ConsumerTracking
	if consumer.MaxConsumersPerService <= 0 || consumer.MaxConsumerRelationships <= 0 ||
		consumer.MaxConsumerNameLength <= 0 || consumer.MaxConsumerNameLength > 128 ||
		consumer.MaxConsumerNamespaceLength <= 0 || consumer.MaxConsumerNamespaceLength > 128 {
		return fmt.Errorf("discoveryInsights.consumerTracking requires positive limits and identity lengths no greater than 128")
	}
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535")
	}
	if c.Server.Address == "" {
		return fmt.Errorf("server.address is required")
	}
	if c.Server.ReadTimeout <= 0 || c.Server.WriteTimeout <= 0 {
		return fmt.Errorf("server read/write timeouts must be positive")
	}
	if c.Storage.Provider == "" {
		c.Storage.Provider = "sqlite"
		if isPostgresURL(c.Storage.Connection) {
			c.Storage.Provider = "postgres"
		}
	}
	switch c.Storage.Provider {
	case "postgres":
		if c.Storage.Connection == "" {
			return fmt.Errorf("PostgreSQL requires an explicit connection URL or ALAUDA_POSTGRES_* settings")
		}
	case "sqlite":
		if c.Storage.Connection == "" {
			c.Storage.Connection = c.Storage.Path
		}
		if c.Storage.Connection == "" || isPostgresURL(c.Storage.Connection) {
			return fmt.Errorf("SQLite requires a database file path in storage.connectionString or storage.path")
		}
	default:
		return fmt.Errorf("unsupported storage provider %q; supported values: sqlite, postgres", c.Storage.Provider)
	}
	if c.Health.WorkerCount <= 0 {
		return fmt.Errorf("health.workerCount must be positive")
	}
	if c.Health.MinimumTLSMode != "" && health.TLSModeRank(c.Health.MinimumTLSMode) < 0 {
		return errors.New("health.minimumTLSMode must be disable, require, verify-ca or verify-full")
	}
	if c.Health.TLSRootCAFile != "" {
		certs, err := os.ReadFile(c.Health.TLSRootCAFile)
		if err != nil {
			return errors.New("cannot read the deployment CA for Health Checks")
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(certs) {
			return errors.New("Health Check deployment CA must contain PEM certificates")
		}
		c.Health.monitoringRoots = roots
	}
	if c.Health.CheckInterval <= 0 {
		return fmt.Errorf("health.checkInterval must be positive")
	}
	if c.Health.CheckQueueCapacity <= 0 {
		return fmt.Errorf("health.checkQueueCapacity must be positive")
	}
	if c.Health.ResultRetentionHours <= 0 {
		return fmt.Errorf("health.resultRetentionHours must be positive")
	}
	if !c.Auth.Enabled {
		return fmt.Errorf("auth must be enabled for the registry server")
	}
	if c.Auth.BootstrapAdminUsername == "" {
		return fmt.Errorf("auth.bootstrapAdminUsername is required")
	}
	if c.Auth.BootstrapCredentialPath == "" {
		return fmt.Errorf("auth.bootstrapCredentialPath is required")
	}
	if c.Auth.SessionCookieName == "" {
		return fmt.Errorf("auth.sessionCookieName is required")
	}
	if c.Auth.TokenTTL <= 0 {
		return fmt.Errorf("auth.tokenTTL must be positive")
	}
	if c.RateLimit.Enabled {
		if c.RateLimit.RequestsPerMinute <= 0 {
			return fmt.Errorf("rateLimit.requestsPerMinute must be positive")
		}
		if c.RateLimit.Burst <= 0 {
			return fmt.Errorf("rateLimit.burst must be positive")
		}
	}
	return nil
}

// defaultConfig returns the default configuration
func defaultConfig() *Config {
	return &Config{
		DiscoveryInsights: DefaultDiscoveryInsights(),
		ServiceTopology:   DefaultServiceTopology(),
		Server: ServerConfig{
			Address:      "0.0.0.0",
			Port:         9700,
			HTTPPort:     0,
			LogLevel:     "info",
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 15 * time.Second,
		},
		Storage: StorageConfig{
			Path:        "./data/registry.db",
			BusyTimeout: 5 * time.Second,
		},
		Health: HealthConfig{
			WorkerCount:             20,
			CheckInterval:           10 * time.Second,
			DefaultTimeout:          5 * time.Second,
			DefaultFailureThreshold: 3,
			DefaultSuccessThreshold: 2,
			ResultRetentionHours:    720,
			CheckQueueCapacity:      1000,
			ResultQueueCapacity:     1000,
		},
		Telemetry: TelemetryConfig{
			Enabled:        true,
			OTLPEndpoint:   "http://localhost:4317",
			ServiceName:    "registry",
			ServiceVersion: buildinfo.Current().Version,
		},
		Alerts: AlertsConfig{
			Enabled:    true,
			Cooldown:   10 * time.Minute,
			MaxRetries: 5,
		},
		Auth: AuthConfig{
			Enabled:                 true,
			BootstrapAdminUsername:  "root",
			BootstrapAdminEmail:     "root@example.local",
			BootstrapCredentialPath: "./data/bootstrap-admin-credential",
			TokenTTL:                24 * time.Hour,
			SessionCookieName:       "alauda_session",
		},
		RateLimit: RateLimitConfig{
			Enabled:           true,
			RequestsPerMinute: 600,
			Burst:             60,
		},
	}
}

// ValidateStorageTransport is applied by server and administrative database entry points.
func (c *Config) ValidateStorageTransport() error {
	if c.Storage.Provider != "postgres" {
		return nil
	}
	u, err := url.Parse(c.Storage.Connection)
	if err != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" {
		return errors.New("PostgreSQL requires an explicit TCP connection URL")
	}
	q, err := url.ParseQuery(u.RawQuery)
	levels := []string{"disable", "require", "verify-ca", "verify-full"}
	minimum := c.Storage.PostgresMinimumTLSMode
	if minimum == "" {
		minimum = "verify-full"
		if c.Server.DevMode {
			minimum = "disable"
		}
	}
	floor := slices.Index(levels, minimum)
	if floor < 0 {
		return errors.New("storage.postgresMinimumTLSMode must be disable, require, verify-ca or verify-full")
	}
	mode := q.Get("sslmode")
	if err != nil || len(q["sslmode"]) != 1 || slices.Index(levels, mode) < 0 {
		return errors.New("PostgreSQL requires exactly one explicit sslmode: disable, require, verify-ca or verify-full")
	}
	if slices.Index(levels, mode) < floor {
		return fmt.Errorf("PostgreSQL sslmode is below the deployment minimum of %s", minimum)
	}
	if q.Get("sslrootcert") == "system" && mode != "verify-full" {
		return errors.New("PostgreSQL sslrootcert=system requires sslmode=verify-full")
	}
	if mode == "disable" {
		for _, key := range []string{"sslrootcert", "sslcert", "sslkey", "sslpassword", "sslnegotiation"} {
			if q.Get(key) != "" {
				return errors.New("PostgreSQL certificate and TLS negotiation options require an encrypted sslmode")
			}
		}
	}
	password, _ := u.User.Password()
	if !c.Server.DevMode && (password == "change-me" || password == "dev_password" || q.Get("password") == "change-me" || q.Get("password") == "dev_password") {
		return fmt.Errorf("production database credentials must be provisioned by the deployment")
	}
	return nil
}
