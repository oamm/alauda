package api

import (
	"context"
	"net/http"

	registryv1connect "github.com/company/service-registry/gen/go/api/registry/v1/registryv1connect"
	"github.com/company/service-registry/internal/alerts"

	healthsvc "github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

type agentHealthTLSKey struct{}

func registerConnectHandlers(mux *http.ServeMux, db *storage.Database, wrap func(http.Handler) http.Handler, insights insightsOptions, executor *healthsvc.Executor, sender *alerts.Sender, agentsEnabled bool, eventRepo *storage.EventRepository, feed *eventFeed) {
	alertRepo := storage.NewAlertRepository(db)
	alertEngine := alerts.NewEngine(alertRepo, sender)

	path, handler := registryv1connect.NewEnvironmentServiceHandler(&environmentHandler{repo: storage.NewEnvironmentRepository(db)})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewCatalogServiceHandler(&catalogHandler{repo: storage.NewServiceRepository(db), db: db, insights: insights})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewDeploymentServiceHandler(&deploymentHandler{repo: storage.NewDeploymentRepository(db)})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewInstanceServiceHandler(&instanceHandler{
		repo:        storage.NewInstanceRepository(db),
		runtimeRepo: storage.NewRuntimeRepository(db),
	})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewEndpointServiceHandler(&endpointHandler{repo: storage.NewEndpointRepository(db)})
	mux.Handle(path, wrap(handler))

	healthRepo := storage.NewHealthRepositoryWithAlerts(db, alertEngine)
	path, handler = registryv1connect.NewHealthServiceHandler(&healthHandler{
		repo:             healthRepo,
		availabilityRepo: storage.NewAvailabilityRepository(db),
		executor:         executor,
		agentsEnabled:    agentsEnabled,
	})
	healthAPI := wrap(handler)
	mux.Handle(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		healthAPI.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentHealthTLSKey{}, r.TLS != nil)))
	}))

	path, handler = registryv1connect.NewIncidentServiceHandler(&incidentHandler{
		repo:       storage.NewIncidentRepositoryWithAlerts(db, alertEngine),
		healthRepo: healthRepo,
		executor:   executor,
	})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewAlertServiceHandler(&alertHandler{repo: alertRepo, engine: alertEngine})
	mux.Handle(path, wrap(handler))

	path, handler = registryv1connect.NewEventServiceHandler(&eventHandler{repo: eventRepo, feed: feed})
	mux.Handle(path, wrap(handler))

}

type environmentHandler struct {
	registryv1connect.UnimplementedEnvironmentServiceHandler
	repo *storage.EnvironmentRepository
}

type catalogHandler struct {
	registryv1connect.UnimplementedCatalogServiceHandler
	repo     *storage.ServiceRepository
	db       *storage.Database
	insights insightsOptions
}

type deploymentHandler struct {
	registryv1connect.UnimplementedDeploymentServiceHandler
	repo *storage.DeploymentRepository
}

type instanceHandler struct {
	registryv1connect.UnimplementedInstanceServiceHandler
	repo        *storage.InstanceRepository
	runtimeRepo *storage.RuntimeRepository
}

type endpointHandler struct {
	registryv1connect.UnimplementedEndpointServiceHandler
	repo *storage.EndpointRepository
}

type healthHandler struct {
	registryv1connect.UnimplementedHealthServiceHandler
	repo             *storage.HealthRepository
	availabilityRepo *storage.AvailabilityRepository
	executor         *healthsvc.Executor
	agentsEnabled    bool
}

type incidentHandler struct {
	registryv1connect.UnimplementedIncidentServiceHandler
	repo       *storage.IncidentRepository
	healthRepo *storage.HealthRepository
	executor   *healthsvc.Executor
}

type alertHandler struct {
	registryv1connect.UnimplementedAlertServiceHandler
	repo   *storage.AlertRepository
	engine *alerts.Engine
}

type eventHandler struct {
	registryv1connect.UnimplementedEventServiceHandler
	repo *storage.EventRepository
	feed *eventFeed
}
