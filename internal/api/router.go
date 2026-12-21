package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/alerts"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

// RegisterRoutes installs API endpoints onto the given mux.
func RegisterRoutes(mux *http.ServeMux, db *storage.Database) {
	RegisterRoutesWithConfig(mux, db, nil)
}

// RegisterRoutesWithConfig installs authenticated API endpoints. Missing settings deny outbound access.
func RegisterRoutesWithConfig(mux *http.ServeMux, db *storage.Database, cfg *config.Config) {
	RegisterRoutesWithDiscovery(mux, db, cfg, nil)
}

// RegisterRoutesWithDiscovery mounts the routes with the server-owned collector.
func RegisterRoutesWithDiscovery(mux *http.ServeMux, db *storage.Database, cfg *config.Config, tracker *discovery.Tracker, executors ...*health.Executor) {
	if err := registerRoutes(mux, db, cfg, tracker, nil, nil, nil, executors...); err != nil {
		slog.Error("Network authorization initialization failed", "error", err)
	}
}

// RegisterServerRoutes installs API routes with the listener's certificate manager.
func RegisterServerRoutes(mux *http.ServeMux, db *storage.Database, cfg *config.Config, tracker *discovery.Tracker, manager *servertls.Manager, executor *health.Executor, access *HTTPAPIListener, settings ...*storage.OperationalSettings) error {
	var operational *storage.OperationalSettings
	if len(settings) > 0 {
		operational = settings[0]
	}
	return registerRoutes(mux, db, cfg, tracker, manager, operational, access, executor)
}

func registerRoutes(mux *http.ServeMux, db *storage.Database, cfg *config.Config, tracker *discovery.Tracker, manager *servertls.Manager, operational *storage.OperationalSettings, access *HTTPAPIListener, executors ...*health.Executor) error {
	insights := config.DefaultDiscoveryInsights()
	if cfg != nil && cfg.DiscoveryInsights.FlushInterval != 0 {
		insights = cfg.DiscoveryInsights
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	authRepo := auth.NewRepository(db)
	auditRepo := storage.NewAuditRepository(db)
	tokenTTL := 24 * time.Hour
	if cfg.Auth.TokenTTL > 0 {
		tokenTTL = cfg.Auth.TokenTTL
	}
	authService := auth.NewService(authRepo, tokenTTL)
	apiMux := http.NewServeMux()
	rateLimit := newRateLimitMiddleware(cfg.RateLimit)
	cookieName := "alauda_session"
	if cfg.Auth.SessionCookieName != "" {
		cookieName = cfg.Auth.SessionCookieName
	}
	secure := func(handler http.Handler) http.Handler {
		return publicErrors(http.NewCrossOriginProtection().Handler(hardeningMiddleware(rateLimit(auth.MiddlewareWithCookieName(true, authService, cookieName, environmentAuthorization(db, auth.AuditMiddleware(auditRepo, handler)))))))
	}
	var executor *health.Executor
	if len(executors) > 0 {
		executor = executors[0]
	}
	ctx, cancelNetwork := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelNetwork()
	if executor == nil {
		executor = health.NewPolicyExecutor(cfg.CorePolicy(db))
	}
	if err := db.RecordNetworkDeployment(ctx, executor.DeploymentFingerprint(), executor.BuiltinNetworkRules(), executor.NetworkBootstrap()); err != nil {
		return err
	}
	resolution := cfg.Server.DevMode && cfg.Auth.Enabled && cfg.SecretProviders.EnableDevelopmentResolution
	declarations := append(cfg.SecretProviders.ApplicationCredentials.Profiles(), cfg.SecretProviders.AuthenticationProfiles...)
	protection := loadProviderCustody(db, cfg, declarations, resolution)
	custody := protection.key
	catalog, profiles := deploymentProfiles(declarations, resolution, custody != nil)
	credentials := &health.CredentialRuntime{Store: db, Profiles: profiles, Adapters: map[string]secrets.Adapter{}, Cache: secrets.NewCache(), CachePolicy: db.SecretCachePolicy}
	if !protection.restricted {
		credentials.DirectCustody, credentials.DirectEnvelope = custody, db.DirectHealthEnvelope
	}
	for id, profile := range profiles {
		credentials.Adapters[id] = secrets.NewInfisical(profile, executor.ProviderClient).UseCustody(custody)
	}
	var applicationVerifier *secrets.Infisical
	if protection.runtime && custody != nil {
		applicationVerifier = secrets.NewInfisical(secrets.Profile{Direct: true, Runtime: true}, executor.ProviderClient).UseCustody(custody)
		// Reusable group consumption requires an explicitly authorized binding.
		// Legacy references retain their existing deployment gate.
		credentials.GroupAdapter = applicationVerifier
		if resolution {
			credentials.ApplicationAdapter = applicationVerifier
		}
	}
	executor.SetCredentialRuntime(credentials)
	registerSecretAdministration(apiMux, db, credentials, catalog, executor, resolution, protection, applicationVerifier)
	sender := alerts.NewDeploymentSender(cfg.Alerts.WebhookTargets)
	eventRepo := storage.NewEventRepository(db)
	feed := newEventFeed(eventRepo)
	registerConnectHandlers(mux, db, secure, insights, executor, sender, cfg.Agents.Enabled, eventRepo, feed)
	registerEventStream(apiMux, feed)
	registerHealthResultsREST(apiMux, storage.NewHealthRepository(db))
	registerServiceMonitoringOverview(apiMux, storage.NewServiceRepository(db), storage.NewHealthRepository(db))
	registerHealthChecksREST(apiMux, storage.NewHealthRepository(db))
	registerAlertREST(apiMux, storage.NewAlertRepository(db), alerts.NewEngine(storage.NewAlertRepository(db), sender))
	var httpCookieHost string
	if cfg.Server.TLSModeSetting == servertls.Disabled {
		if ingress, err := servertls.NewIngress(servertls.Disabled, cfg.Server.PublicBaseURL, nil); err == nil {
			httpCookieHost = ingress.HTTPHost()
		}
	}
	secureCookie := !cfg.Server.DevMode || cfg.Server.NativeTLS() || cfg.Server.TLSMode() == servertls.External
	registerAuthREST(apiMux, authHandler{secureCookie: secureCookie, httpCookieHost: httpCookieHost,
		service: authService, repo: authRepo, cookieName: cookieName, audit: auditRepo})
	registerAuditREST(apiMux, auditRepo)
	registerRESTResources(apiMux, db, insights)
	topology := config.DefaultServiceTopology()
	if cfg.ServiceTopology.MaxDepth != 0 {
		topology = cfg.ServiceTopology
	}
	registerPublicContractREST(apiMux, db, insights, tracker, topology, executor, cfg.Auth.RegistryWriters, cfg.Agents.Enabled)
	registerHealthMonitoring(apiMux, db, executor, cfg.Agents.Enabled)
	registerReportedHealth(apiMux, db)
	registerAgents(mux, apiMux, db, cfg, executor, manager)
	registerAdministration(apiMux, db, cfg, executor, operational)
	if operational != nil {
		registerOperationalSettings(apiMux, operational)
	}
	if manager != nil {
		registerServerTLS(apiMux, manager, cfg.Server.TLSOrigins, auditRepo, cookieName)
		registerHTTPAPI(apiMux, db, manager, access, cfg.Server)
	}
	registerServiceStatus(mux, apiMux, db, cfg, operational, manager)
	registerEnvironmentLifecycle(apiMux, db, cfg)

	apiMux.HandleFunc("/api/v1/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	mux.Handle("/api/v1/", secure(apiMux))
	RegisterOpenAPI(mux, secure)
	return nil
}
