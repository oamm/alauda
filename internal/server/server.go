package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/alerts"
	"github.com/company/service-registry/internal/api"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

// Server represents the registry HTTP server
type Server struct {
	db               *storage.Database
	cfg              *config.Config
	webFS            fs.FS
	server           *http.Server
	listen           net.Listener
	monitor          *health.Monitor
	discoveryTracker *discovery.Tracker
}

// New creates a new registry server
func New(db *storage.Database, cfg *config.Config, webFS fs.FS) *Server {
	var tracker *discovery.Tracker
	if cfg.DiscoveryInsights.Enabled {
		tracker = discovery.NewTracker(db, cfg.DiscoveryInsights.FlushInterval, cfg.DiscoveryInsights.ConsumerTracking)
	}
	return &Server{
		db:               db,
		cfg:              cfg,
		webFS:            webFS,
		discoveryTracker: tracker,
	}
}

// Start starts the server
func (s *Server) Start() error {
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
		mux.Handle("/", frontendHandler(s.webFS))
	}

	// API routes.
	executor := health.NewPolicyExecutor(s.cfg.Health.CorePolicy(s.db))
	initCtx, cancelInit := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelInit()
	if err := s.db.RecordNetworkDeployment(initCtx, executor.DeploymentFingerprint(), executor.BuiltinNetworkRules()); err != nil {
		return fmt.Errorf("initialize network policy: %w", err)
	}
	legacyHours := 0
	if s.cfg.Health.ResultRetentionExplicit {
		legacyHours = s.cfg.Health.ResultRetentionHours
	}
	if err := s.db.InitializeRetention(initCtx, legacyHours); err != nil {
		return fmt.Errorf("initialize retention: %w", err)
	}
	api.RegisterRoutesWithDiscovery(mux, s.db, s.cfg, s.discoveryTracker, executor)

	// Create HTTP server
	s.server = &http.Server{
		Addr:           fmt.Sprintf("%s:%d", s.cfg.Server.Address, s.cfg.Server.Port),
		Handler:        mux,
		ReadTimeout:    s.cfg.Server.ReadTimeout,
		WriteTimeout:   s.cfg.Server.WriteTimeout,
		MaxHeaderBytes: 1 << 20, // 1MB
	}

	if s.cfg.Agents.Enabled && s.cfg.Agents.Certificates.Enabled() {
		// Enrollment needs server-authenticated TLS before an agent has a key.
		// Agent handlers validate the actual client certificate and current authorization.
		s.server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	}

	// Listen
	listener, err := net.Listen("tcp", s.server.Addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.server.Addr, err)
	}
	s.listen = listener
	s.discoveryTracker.Start()

	alertEngine := alerts.NewEngine(storage.NewAlertRepository(s.db), alerts.NewDeploymentSender(s.cfg.Alerts.WebhookTargets))
	healthRepo := storage.NewHealthRepositoryWithAlerts(s.db, alertEngine)
	s.monitor = health.NewMonitor(healthStore{repo: healthRepo}, executor, health.MonitorConfig{
		WorkerCount:   s.cfg.Health.WorkerCount,
		CheckInterval: s.cfg.Health.CheckInterval,
		QueueCapacity: s.cfg.Health.CheckQueueCapacity,
		BatchSize:     s.cfg.Health.CheckQueueCapacity,
	})
	s.monitor.Start(context.Background())
	defer s.monitor.Stop()
	cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
	cleanupDone := make(chan struct{})
	go func() { defer close(cleanupDone); s.db.RunRetention(cleanupCtx) }()
	defer func() { cancelCleanup(); <-cleanupDone }()

	slog.Info("Server listening", slog.String("address", s.server.Addr))

	// Start server (blocks until shutdown)
	serve := s.server.Serve
	if s.cfg.Server.TLSCert != "" || s.cfg.Server.TLSKey != "" {
		serve = func(l net.Listener) error { return s.server.ServeTLS(l, s.cfg.Server.TLSCert, s.cfg.Server.TLSKey) }
	}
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
	err := s.server.Shutdown(ctx)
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
}

type healthStore struct {
	repo *storage.HealthRepository
}

func (s healthStore) ClaimHealthCheck(ctx context.Context, check *registryv1.HealthCheck, scheduled bool) (func(), bool, error) {
	return s.repo.ClaimHealthCheck(ctx, check, scheduled)
}

func (s healthStore) ListDueHealthCheckTargets(ctx context.Context, limit int) ([]health.Target, error) {
	if err := s.repo.ReconcileHealthPolicies(ctx); err != nil {
		return nil, err
	}
	targets, err := s.repo.ListDueHealthCheckTargets(ctx, limit)
	if err != nil {
		return nil, err
	}
	mapped := make([]health.Target, 0, len(targets))
	for _, target := range targets {
		mapped = append(mapped, health.Target{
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
