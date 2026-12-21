package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/alerts"
	"github.com/company/service-registry/internal/api"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/httpaccess"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/telemetry/perf"
)

// Server represents the registry HTTP server
type Server struct {
	db               *storage.Database
	cfg              *config.Config
	webFS            fs.FS
	server           *http.Server
	httpServer       *http.Server
	listen           net.Listener
	monitor          *health.Monitor
	discoveryTracker *discovery.Tracker
	logLevel         *slog.LevelVar
}

// New creates a new registry server
func New(db *storage.Database, cfg *config.Config, webFS fs.FS) *Server {
	return &Server{
		db:    db,
		cfg:   cfg,
		webFS: webFS,
	}
}

func (s *Server) SetLogLevel(level *slog.LevelVar) { s.logLevel = level }

// Start starts the server
func (s *Server) Start() error {
	initCtx, cancelInit := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelInit()
	operational, err := storage.OpenOperationalSettings(initCtx, s.db, s.cfg)
	if err != nil {
		return fmt.Errorf("initialize Core operational settings: %w", err)
	}
	cfg := *s.cfg
	cfg.Health.WorkerCount = operational.WorkerCount()
	cfg.DiscoveryInsights.Enabled = operational.DiscoveryEnabled()
	cfg.DiscoveryInsights.FlushInterval = operational.StartupDuration(config.DiscoveryFlushProperty)
	cfg.Server.ReadTimeout = operational.StartupDuration(config.ReadTimeoutProperty)
	cfg.Server.WriteTimeout = operational.StartupDuration(config.WriteTimeoutProperty)
	if cfg.DiscoveryInsights.Enabled {
		s.discoveryTracker = discovery.NewTracker(s.db, cfg.DiscoveryInsights.FlushInterval, cfg.DiscoveryInsights.ConsumerTracking)
	}
	options, err := s.cfg.ServerTLS()
	if err != nil {
		return err
	}
	audit := storage.NewAuditRepository(s.db)
	record := func(action string, failure error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		entry := storage.AuditLog{Actor: "deployment", Action: "tls.server." + action, ResourceType: "server-tls", ResourceID: "core"}
		if failure != nil {
			entry.Status = "failure"
			entry.ErrorMessage = failure.Error()
			slog.Error("Server TLS lifecycle operation failed", "operation", action, "reason", failure.Error())
		}
		if _, err := audit.Create(ctx, entry); err != nil {
			slog.Warn("Unable to record server TLS lifecycle audit event", "operation", action)
		}
	}
	tlsManager, event, err := servertls.Open(options, time.Now())
	if err != nil {
		record("startup", err)
		return err
	}
	defer tlsManager.Close()
	options.ApplicationManaged = tlsManager.ApplicationManaged()
	if event != "" {
		record(event, nil)
	}
	// Persist bootstrap exactly once; invalid persisted configuration stops startup.
	if err := s.db.InitializeHTTPAPI(initCtx, s.cfg.Server.API); err != nil {
		return fmt.Errorf("initialize HTTP API policy: %w", err)
	}
	resolver, err := httpaccess.NewSourceResolver(s.cfg.Server.TrustedProxies)
	if err != nil {
		return err
	}
	capability := api.HTTPAPIListener{Limitation: "The compatibility listener is disabled. Configure server.httpPort and publish that port through your deployment."}
	var httpListener net.Listener
	var compatibilityAvailable atomic.Bool
	capability.Current = compatibilityAvailable.Load
	if s.cfg.Server.HTTPPort > 0 && s.cfg.Server.HTTPPort == s.cfg.Server.Port {
		capability.Limitation = "The HTTP compatibility port conflicts with the primary listener. Configure a distinct server.httpPort in the deployment."
	}
	if s.cfg.Server.HTTPPort > 0 && s.cfg.Server.HTTPPort != s.cfg.Server.Port {
		httpListener, err = net.Listen("tcp", net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.HTTPPort)))
		if err != nil {
			capability.Limitation = "The configured server.httpPort could not be bound. Check the bind address and port availability in the deployment."
			slog.Warn("HTTP compatibility listener unavailable")
		} else {
			defer httpListener.Close()
			capability.Available = true
			compatibilityAvailable.Store(true)
			capability.Address = httpListener.Addr().String()
			capability.Limitation = ""
		}
	}
	// Create HTTP mux
	mux := http.NewServeMux()

	// Register health endpoints
	mux.HandleFunc("/healthz", s.healthz)
	mux.HandleFunc("/readyz", s.readyz)
	authRepo := auth.NewRepository(s.db)
	authService := auth.NewService(authRepo, s.cfg.Auth.TokenTTL)
	cookieName := s.cfg.Auth.SessionCookieName
	if cookieName == "" {
		cookieName = "alauda_session"
	}
	protectInfrastructure := auth.MiddlewareWithCookieName(true, authService, cookieName, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := auth.PrincipalFromContext(r.Context()); !ok || len(p.EnvironmentIDs) > 0 && r.URL.Path == "/metrics" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.URL.Path == "/version" {
			s.version(w, r)
			return
		}
		s.metrics(w, r)
	}))
	mux.Handle("/version", protectInfrastructure)
	mux.Handle("/metrics", protectInfrastructure)

	if s.webFS != nil {
		mux.Handle("/", frontendHandler(s.webFS, func(ctx context.Context) (bool, error) {
			settings, err := s.db.PublicStatusSettings(ctx)
			return settings.Enabled, err
		}))
	}

	// API routes.
	executor := health.NewPolicyExecutor(cfg.CorePolicy(s.db))
	legacyHours := 0
	if s.cfg.Health.ResultRetentionExplicit {
		legacyHours = s.cfg.Health.ResultRetentionHours
	}
	if err := s.db.InitializeRetention(initCtx, legacyHours); err != nil {
		return fmt.Errorf("initialize retention: %w", err)
	}
	if err := api.RegisterServerRoutes(mux, s.db, &cfg, s.discoveryTracker, tlsManager, executor, &capability, operational); err != nil {
		return fmt.Errorf("initialize network policy: %w", err)
	}

	// Create HTTP server
	s.server = &http.Server{
		Addr:           net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port)),
		Handler:        mux,
		ReadTimeout:    cfg.Server.ReadTimeout,
		WriteTimeout:   cfg.Server.WriteTimeout,
		MaxHeaderBytes: 1 << 20, // 1MB
	}

	if options.NativeTLS() || options.ApplicationManaged {
		s.server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: tlsManager.GetCertificate, SessionTicketsDisabled: true}
	}
	if options.Mode == servertls.External {
		s.server.Handler = options.Ingress.Wrap(mux)
	}
	if s.server.TLSConfig != nil && s.cfg.Agents.Enabled && s.cfg.Agents.Certificates.Enabled() {
		// Enrollment needs server-authenticated TLS before an agent has a key.
		// Agent handlers validate the actual client certificate and current authorization.
		s.server.TLSConfig.ClientAuth = tls.RequestClientCert
	}

	// Listen
	listener, err := net.Listen("tcp", s.server.Addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.server.Addr, err)
	}
	s.listen = listener
	if s.server.TLSConfig != nil {
		s.server.ConnContext = servertls.TLSConnectionContext
		listener = tlsManager.ActivationListener(listener, func(event servertls.ActivationEvent) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			actor, actorID := "deployment", ""
			if event.Actor != "deployment" {
				actor, actorID = "administrator", event.Actor
			}
			entry := storage.AuditLog{Actor: actor, ActorID: actorID, Action: "tls.activation." + event.State,
				ResourceType: "server-tls", ResourceID: event.ID, ChangeDescription: event.Reason}
			if event.State == "recovery_failed" {
				entry.Status = "failure"
				slog.Error("TLS activation recovery failed", "transaction", event.ID, "reason", event.Reason)
			}
			if _, err := audit.Create(ctx, entry); err != nil {
				slog.Warn("Unable to record TLS activation event", "transaction", event.ID)
			}
		})
	}
	s.discoveryTracker.Start()

	alertEngine := alerts.NewEngine(storage.NewAlertRepository(s.db), alerts.NewDeploymentSender(s.cfg.Alerts.WebhookTargets))
	healthRepo := storage.NewHealthRepositoryWithAlerts(s.db, alertEngine)
	s.monitor = health.NewMonitor(healthStore{repo: healthRepo}, executor, health.MonitorConfig{
		WorkerCount:   cfg.Health.WorkerCount,
		CheckInterval: s.cfg.Health.CheckInterval,
		QueueCapacity: s.cfg.Health.CheckQueueCapacity,
		BatchSize:     s.cfg.Health.CheckQueueCapacity,
	})
	operational.SetLiveConsumer(func(level slog.Level, interval time.Duration, perDestination int) {
		if s.logLevel != nil {
			s.logLevel.Set(level)
		}
		s.monitor.SetCheckInterval(interval)
		executor.SetPerDestinationLimit(perDestination)
	})
	s.monitor.Start(context.Background())
	defer s.monitor.Stop()
	cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
	cleanupDone := make(chan struct{})
	go func() { defer close(cleanupDone); s.db.RunRetention(cleanupCtx) }()
	defer func() { cancelCleanup(); <-cleanupDone }()
	operationalDone := make(chan struct{})
	go func() { defer close(operationalDone); operational.Run(cleanupCtx) }()
	defer func() { cancelCleanup(); <-operationalDone }()
	renewalDone := make(chan struct{})
	go func() {
		defer close(renewalDone)
		tlsManager.Run(cleanupCtx, func(err error) { record("renewed", err) })
	}()
	defer func() { cancelCleanup(); <-renewalDone }()

	// A dedicated HTTP listener never serves the UI or privileged operations,
	// even when the primary listener is deliberately configured HTTP-only.
	if httpListener != nil {
		var lastDenial atomic.Int64
		denied := func(source netip.Addr, revision int64, reason string) {
			now := time.Now().Unix()
			prior := lastDenial.Load()
			if now-prior < 60 || !lastDenial.CompareAndSwap(prior, now) {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, _ = audit.Create(ctx, storage.AuditLog{Actor: "http-client", Action: "transport.http-api.denied",
				ResourceType: "http-api", ResourceID: "core", Status: "failure",
				Metadata: map[string]string{"source": source.String(), "revision": strconv.FormatInt(revision, 10), "reason": reason, "sampling": "at most one denial per minute per Core"}})
		}
		s.httpServer = &http.Server{Handler: resolver.Wrap(mux, s.db.HTTPAPI, denied),
			ReadTimeout: cfg.Server.ReadTimeout, WriteTimeout: cfg.Server.WriteTimeout, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
		defer s.httpServer.Close()
		go func() {
			defer compatibilityAvailable.Store(false)
			if err := s.httpServer.Serve(httpListener); err != nil && err != http.ErrServerClosed && !errors.Is(err, net.ErrClosed) {
				// A serving failure cannot authorize traffic; close admission, report failure.
				slog.Error("HTTP compatibility listener stopped")
			}
		}()
	}
	// Start server (blocks until shutdown)
	serve := s.server.Serve
	protocol, source := "http", "none"
	if s.server.TLSConfig != nil {
		protocol, source = "https", "administrator-provided PEM"
		serve = func(l net.Listener) error { return s.server.ServeTLS(l, "", "") }
	}
	if options.ApplicationManaged {
		s.server.TLSConfig.NextProtos = []string{"h2", "http/1.1"}
		cfgTLS := s.server.TLSConfig.Clone()
		listener = tlsManager.TransportListener(listener, cfgTLS)
		s.server.Handler = tlsManager.TransportHandler(mux)
		serve = s.server.Serve
	}
	if options.Mode == servertls.Auto {
		source = "managed directory"
	}
	state := tlsManager.Status(time.Now())
	if !state.HTTPS {
		protocol, source = "http", "none"
	} else if state.CertificateSource != "" {
		source = state.CertificateSource
	}
	build := buildinfo.Current()
	fields := []any{"address", listener.Addr().String(), "protocol", protocol, "tlsMode", state.Mode, "certificateSource", source, "version", build.Version, "revision", build.Commit}
	if cert := state.Certificate; cert != nil {
		fields = append(fields, "certificateExpiresAt", time.Unix(cert.ExpiresAt, 0).UTC(), "dnsSans", cert.DNSNames, "ipSans", cert.IPAddresses)
	}
	slog.Info("Server listening", fields...)
	if err := serve(listener); err != nil && err != http.ErrServerClosed {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.discoveryTracker.Stop(ctx)
		return err
	}

	return nil
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	if s.monitor != nil {
		s.monitor.Stop()
	}
	if s.server == nil {
		return nil
	}
	slog.Info("Shutting down server...")
	var httpErr error
	if s.httpServer != nil {
		httpErr = s.httpServer.Shutdown(ctx)
	}
	err := errors.Join(s.server.Shutdown(ctx), httpErr)
	s.discoveryTracker.Stop(ctx)
	return err
}

// healthz returns 200 if the server is alive
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `{"status":"ok","timestamp":"%s"}`, time.Now().UTC().Format(time.RFC3339))
}

// readyz returns 200 if the server is ready to serve traffic
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	// Check database connectivity
	ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
	defer cancel()

	err := s.db.Ready(ctx)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"status":"not_ready","reason":"database_unavailable"}`)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `{"status":"ready"}`)
}

// version returns version information
func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(buildinfo.Current())
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	dbUp := 1
	if err := s.db.Ready(ctx); err != nil {
		dbUp = 0
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# HELP registry_up Registry process liveness.\n")
	fmt.Fprintf(w, "# TYPE registry_up gauge\n")
	fmt.Fprintf(w, "registry_up 1\n")
	fmt.Fprintf(w, "# HELP registry_database_up Registry database readiness.\n")
	fmt.Fprintf(w, "# TYPE registry_database_up gauge\n")
	fmt.Fprintf(w, "registry_database_up %d\n", dbUp)
	fmt.Fprintf(w, "# HELP registry_health_worker_count Configured health check worker count.\n")
	fmt.Fprintf(w, "# TYPE registry_health_worker_count gauge\n")
	fmt.Fprintf(w, "registry_health_worker_count %d\n", s.cfg.Health.WorkerCount)
	auth.WriteRejectionMetrics(w)
	secrets.Metrics.Write(w)
	pool := s.db.GetDB().Stats()
	fmt.Fprintf(w, "registry_database_pool_open %d\nregistry_database_pool_in_use %d\nregistry_database_pool_idle %d\nregistry_database_pool_wait_total %d\nregistry_database_pool_wait_seconds_total %.9f\n",
		pool.OpenConnections, pool.InUse, pool.Idle, pool.WaitCount, pool.WaitDuration.Seconds())
	fmt.Fprintf(w, "# TYPE registry_database_pool_idle_limit_closed_total counter\nregistry_database_pool_idle_limit_closed_total %d\n"+
		"# TYPE registry_database_pool_idle_timeout_closed_total counter\nregistry_database_pool_idle_timeout_closed_total %d\n",
		pool.MaxIdleClosed, pool.MaxIdleTimeClosed)
	if depth, oldest, err := s.db.PendingExecutionStats(ctx, time.Now()); err == nil {
		fmt.Fprintf(w, "registry_queue_depth{queue=\"agent_execution\"} %d\nregistry_queue_oldest_seconds{queue=\"agent_execution\"} %.3f\n", depth, oldest.Seconds())
	}
	perf.WritePerformance(w)
}

type healthStore struct {
	repo *storage.HealthRepository
}

func (s healthStore) ClaimHealthCheck(ctx context.Context, check *registryv1.HealthCheck, scheduled bool) (func(), bool, error) {
	return s.repo.ClaimHealthCheck(ctx, check, scheduled)
}

func (s healthStore) ListDueHealthCheckTargets(ctx context.Context, limit int) ([]health.Target, error) {
	return s.ListHealthCheckSchedule(ctx, time.Now().UTC(), limit)
}

func (s healthStore) ListHealthCheckSchedule(ctx context.Context, through time.Time, limit int) ([]health.Target, error) {
	if err := s.repo.ReconcileHealthPolicies(ctx); err != nil {
		return nil, err
	}
	targets, err := s.repo.ListHealthCheckSchedule(ctx, through, limit)
	if err != nil {
		return nil, err
	}
	mapped := make([]health.Target, 0, len(targets))
	for _, target := range targets {
		mapped = append(mapped, health.Target{
			DueAt:     target.DueAt,
			ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID,
			Check:   target.Check,
			Address: target.Address,
			Port:    target.Port,
			Path:    target.Path,
		})
	}
	return mapped, nil
}

func (s healthStore) RecordHealthResult(ctx context.Context, check *registryv1.HealthCheck, result *registryv1.HealthResult) (*registryv1.HealthStateView, error) {
	return s.repo.RecordHealthResult(ctx, check, result)
}
