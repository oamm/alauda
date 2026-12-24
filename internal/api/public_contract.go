package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/company/service-registry/internal/address"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/contract"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/problem"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
)

// Public registration is deliberately expressed in Service/Environment terms.
// The persistence layer may continue to use deployments internally.
type publicRegistrationRequest = contract.Registration

func validPublicKey(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type publicInstanceRequest = contract.InstancePatch
type publicEndpointRequest = contract.EndpointPatch

type publicRegistrationResponse struct {
	Service     string           `json:"service"`
	Environment string           `json:"environment"`
	Instance    publicInstance   `json:"instance"`
	Endpoints   []publicEndpoint `json:"endpoints"`
}

type publicInstance struct {
	ID             string            `json:"id,omitempty"`
	EnvironmentIDs []string          `json:"environmentIds"`
	Name           string            `json:"name"`
	Address        string            `json:"address"`
	Description    string            `json:"description,omitempty"`
	Enabled        bool              `json:"enabled"`
	Primary        bool              `json:"primary"`
	Healthy        bool              `json:"healthy"`
	HealthState    string            `json:"healthState"`
	Endpoints      []publicEndpoint  `json:"endpoints,omitempty"`
	Tags           map[string]string `json:"tags,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

type publicEndpoint struct {
	ID       string            `json:"id,omitempty"`
	Name     string            `json:"name"`
	Kind     string            `json:"kind"`
	Port     int32             `json:"port"`
	Path     string            `json:"path,omitempty"`
	Primary  bool              `json:"primary"`
	Enabled  bool              `json:"enabled"`
	Address  string            `json:"address,omitempty"`
	Tags     map[string]string `json:"tags,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

type publicDiscoveryResponse struct {
	Service     string              `json:"service"`
	Environment string              `json:"environment"`
	Instances   []publicInstance    `json:"instances"`
	Selection   *discoverySelection `json:"selection,omitempty"`
}

type discoverySelection struct {
	InstanceID string `json:"instanceId,omitempty"`
	EndpointID string `json:"endpointId,omitempty"`
	ErrorCode  string `json:"errorCode,omitempty"`
}

type publicResolveInstance struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	HealthState string `json:"healthState,omitempty"`
	Primary     bool   `json:"primary"`
}

type publicResolveEndpoint struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Port    int32  `json:"port"`
	Path    string `json:"path,omitempty"`
	Primary bool   `json:"primary"`
	Enabled bool   `json:"enabled"`
}

type publicResolveResponse struct {
	Service       string                `json:"service"`
	Environment   string                `json:"environment"`
	Instance      publicResolveInstance `json:"instance"`
	Endpoint      publicResolveEndpoint `json:"endpoint"`
	ResolvedValue string                `json:"resolvedValue,omitempty"`
}

func registerPublicContractREST(mux *http.ServeMux, db *storage.Database, insights insightsOptions, tracker *discovery.Tracker, limits config.ServiceTopologyConfig, executor *health.Executor, writers []config.RegistryWriter, agentsEnabled bool) {
	api := &publicContractAPI{registryWriters: writers, db: db, runtime: storage.NewRuntimeRepository(db), services: storage.NewServiceRepository(db), environments: storage.NewEnvironmentRepository(db), insights: insights, tracker: tracker, topologyLimits: limits, healthExecutor: executor, agentsEnabled: agentsEnabled}
	mux.HandleFunc("/api/v1/services", api.servicesList)
	mux.HandleFunc("/api/v1/services/", api.serviceResource)
	mux.HandleFunc("/api/v1/service-categories", api.serviceCategories)
	mux.HandleFunc("/api/v1/service-categories/", api.serviceCategories)
	mux.HandleFunc("/api/v1/discovery/", api.discovery)
	mux.HandleFunc("/api/v1/health/status", api.healthStatus)
}

type publicContractAPI struct {
	registryWriters []config.RegistryWriter
	db              *storage.Database
	runtime         *storage.RuntimeRepository
	services        *storage.ServiceRepository
	environments    *storage.EnvironmentRepository
	insights        insightsOptions
	tracker         *discovery.Tracker
	topologyLimits  config.ServiceTopologyConfig
	healthExecutor  *health.Executor
	agentsEnabled   bool
}

func (a *publicContractAPI) servicesList(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		a.createService(w, r)
		return
	}
	if r.Method != http.MethodGet {
		publicError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only GET is supported.", nil)
		return
	}
	environment := r.URL.Query().Get("environment")
	environmentID := ""
	if environment != "" {
		env, err := a.environments.GetByKey(r.Context(), environment)
		if err != nil {
			publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
			return
		}
		environmentID = env.GetId()
		if !environmentAllowed(r, environmentID) {
			publicError(w, http.StatusForbidden, "permission_denied", "Application key is not authorized for this environment.", nil)
			return
		}
	}
	readServiceCatalog(w, r, a.db, a.insights, environmentID, false)
}

func (a *publicContractAPI) serviceResource(w http.ResponseWriter, r *http.Request) {
	parts := resourcePathParts(r.URL.Path, "/api/v1/services/")
	if len(parts) == 0 {
		publicError(w, http.StatusBadRequest, "validation_failed", "Service key is required.", map[string][]string{"service": {"Service key is required."}})
		return
	}
	serviceKey := parts[0]
	if !validPublicKey(serviceKey) {
		publicError(w, http.StatusBadRequest, "validation_failed", "Service key is invalid.", nil)
		return
	}
	if len(parts) == 2 && parts[1] == "category" {
		a.assignServiceCategory(w, r, serviceKey)
		return
	}
	if len(parts) >= 4 && parts[1] == "instances" && parts[3] == "health-checks" {
		a.healthResource(w, r, parts)
		return
	}
	if len(parts) == 2 && parts[1] == "health-results" {
		a.healthResults(w, r, parts[0])
		return
	}
	if len(parts) == 2 && (parts[1] == "consumers" || parts[1] == "dependencies") {
		a.relationships(w, r, serviceKey, parts[1] == "dependencies")
		return
	}
	if len(parts) == 2 && parts[1] == "topology" {
		a.serviceTopology(w, r, serviceKey)
		return
	}
	if len(parts) == 2 && parts[1] == "health-observations" {
		a.reportedHealth(w, r, serviceKey)
		return
	}
	if len(parts) == 2 && parts[1] == "health-policies" {
		a.healthPolicy(w, r, serviceKey)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		a.management(w, r, parts)
		return
	}
	if len(parts) < 2 || parts[1] != "instances" {
		publicError(w, http.StatusNotFound, "resource_not_found", "Resource not found.", nil)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		a.register(w, r, serviceKey)
		return
	}
	if len(parts) == 3 && r.Method == http.MethodDelete {
		a.deregister(w, r, serviceKey, parts[2])
		return
	}
	if r.Method == http.MethodGet {
		a.management(w, r, parts)
		return
	}
	publicError(w, http.StatusMethodNotAllowed, "method_not_allowed", "The requested method is not supported for this resource.", nil)
}

func (a *publicContractAPI) register(w http.ResponseWriter, r *http.Request, serviceKey string) {
	var input publicRegistrationRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		publicError(w, 400, "validation_failed", "Request must contain one valid registration JSON object with known fields.", nil)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		publicError(w, 400, "validation_failed", "Trailing JSON is not allowed.", nil)
		return
	}
	fields := map[string][]string{}
	if input.Environment == "" && len(input.Environments) > 0 {
		input.Environment = input.Environments[0]
	}
	if input.Environments != nil && (len(input.Environments) == 0 || len(input.Environments) > 256) {
		fields["environments"] = []string{"Select 1–256 environments."}
	}
	if strings.TrimSpace(input.Environment) == "" {
		fields["environment"] = []string{"Environment key is required."}
	}
	if !validPublicKey(input.Environment) {
		fields["environment"] = []string{"Use 1..128 letters, digits, dot, underscore or hyphen."}
	}
	if !validPublicKey(input.Instance.Name) {
		fields["instance.name"] = []string{"Use 1..128 letters, digits, dot, underscore or hyphen."}
	}
	if strings.TrimSpace(input.Instance.Name) == "" {
		fields["instance.name"] = []string{"Instance name is required."}
	}
	if input.Instance.PrimaryAllEnvironments && input.Instance.Primary == nil {
		fields["instance.primaryAllEnvironments"] = []string{"Supply primary when applying it to every environment."}
	}
	if input.Instance.Address != nil && strings.TrimSpace(*input.Instance.Address) == "" {
		fields["instance.address"] = []string{"Address must not be empty."}
	}
	if input.Instance.Address != nil {
		normalized, err := address.NormalizeHost(*input.Instance.Address)
		if err != nil {
			fields["instance.address"] = []string{err.Error()}
		} else {
			input.Instance.Address = &normalized
		}
	}
	if input.Mode != "" && input.Mode != "upsert" {
		fields["mode"] = []string{"Only upsert registration is supported."}
	}
	seen := map[string]bool{}
	primaries := 0
	for i := range input.Endpoints {
		ep := &input.Endpoints[i]
		key := fmt.Sprintf("endpoints[%d]", i)
		if strings.TrimSpace(ep.Name) == "" {
			fields[key+".name"] = []string{"Endpoint name is required."}
		}
		if !validPublicKey(ep.Name) {
			fields[key+".name"] = []string{"Use 1..128 letters, digits, dot, underscore or hyphen."}
		}
		if seen[ep.Name] {
			fields[key+".name"] = []string{"Endpoint name is duplicated."}
		}
		seen[ep.Name] = true
		if ep.Kind != nil {
			if _, ok := publicKind(*ep.Kind); !ok {
				fields[key+".kind"] = []string{"Kind must be http, https, grpc, postgres, redis, amqp, amqps, tcp, udp or custom."}
			}
		}
		if ep.Port != nil && (*ep.Port < 1 || *ep.Port > 65535) {
			fields[key+".port"] = []string{"Port must be between 1 and 65535."}
		}
		if ep.Path != nil {
			if err := address.ValidatePath(*ep.Path); err != nil {
				fields[key+".path"] = []string{err.Error()}
			}
			if ep.Kind != nil {
				if err := address.ValidateEndpointPath(*ep.Kind, *ep.Path); err != nil {
					fields[key+".path"] = []string{err.Error()}
				}
			}
		}
		if ep.Primary != nil && *ep.Primary {
			primaries++
		}
	}
	if primaries > 1 {
		fields["endpoints"] = []string{"At most one endpoint may be explicitly Primary."}
	}
	if len(fields) > 0 {
		publicError(w, 400, "validation_failed", "Registration validation failed.", fields)
		return
	}
	service, err := a.services.GetByName(r.Context(), serviceKey)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist.")
		return
	}
	env, err := a.environments.GetByKey(r.Context(), input.Environment)
	if err != nil {
		publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
		return
	}
	if !environmentAllowed(r, env.Id) {
		publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
		return
	}
	if !a.authorizeRegistryWriter(w, r, service.Id, env.Id) {
		return
	}
	if !env.Enabled {
		publicError(w, 409, "environment_disabled", "Environment is disabled.", nil)
		return
	}
	ctx := r.Context()
	if input.Instance.Primary != nil {
		actor, allowed := instancePrimaryActor(ctx)
		if !allowed {
			publicStorageError(w, storage.ErrAdminPermission)
			return
		}
		ctx = storage.WithRegistryActor(ctx, actor)
	}
	principal, _ := auth.PrincipalFromContext(ctx)
	machine := principal != nil && (principal.ApplicationKeyID != "" || principal.Role == auth.RoleAutomation)
	if machine {
		ctx = storage.WithEnvironmentAccess(ctx, []string{env.Id})
	}
	if input.Environments != nil {
		input.EnvironmentIDs = make([]string, 0, len(input.Environments))
		for _, key := range input.Environments {
			member, err := a.environments.GetByKey(ctx, key)
			if err != nil {
				publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
				return
			}
			if !environmentAllowed(r, member.Id) || machine && member.Id != env.Id {
				publicStorageError(w, storage.ErrAdminPermission)
				return
			}
			if !member.Enabled {
				publicError(w, 409, "environment_disabled", "Environment is disabled.", nil)
				return
			}
			input.EnvironmentIDs = append(input.EnvironmentIDs, member.Id)
		}
	}
	result, err := a.runtime.RegisterPublicRuntime(ctx, service.Id, env.Id, input)
	if err != nil {
		var fields *storage.PublicRegistrationValidationError
		if errors.As(err, &fields) {
			publicError(w, 400, "validation_failed", "Registration validation failed.", fields.Fields)
		} else if errors.Is(err, storage.ErrInvalidRuntimeRegistration) {
			publicError(w, 400, "validation_failed", "New resources require an address, endpoint kind and valid port.", nil)
		} else {
			publicStorageError(w, err)
		}
		return
	}
	response := publicRegistrationResponse{Service: serviceKey, Environment: input.Environment, Instance: publicInstance{ID: result.Instance.Id, Name: result.Instance.Name, Address: result.Instance.Address, Description: result.Instance.Description, Enabled: result.Instance.Enabled, Tags: result.Instance.Tags, Metadata: result.Instance.Metadata}}
	response.Instance.EnvironmentIDs = visibleEnvironmentIDs(r, result.Instance.EnvironmentIds)
	response.Instance.Primary = slices.Contains(result.Instance.PrimaryEnvironmentIds, env.Id)
	response.Instance.HealthState, err = a.effectiveHealth(r, result.Instance.Id, env.Id, result.Instance.Enabled)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	response.Instance.Healthy = response.Instance.HealthState == "Healthy"
	for _, item := range result.Endpoints {
		kind := kindFromDB(item.Kind.String())
		response.Endpoints = append(response.Endpoints, publicEndpoint{ID: item.Id, Name: item.Name, Kind: strings.ToUpper(kind), Port: item.Port, Path: address.PublicPath(kind, item.Path), Primary: item.Primary, Enabled: item.Enabled, Address: result.Instance.Address, Tags: item.Tags, Metadata: item.Metadata})
	}
	writeJSON(w, 200, response)
}

func publicLookupError(w http.ResponseWriter, err error, code, detail string) {
	if errors.Is(err, sql.ErrNoRows) {
		publicError(w, 404, code, detail, nil)
	} else {
		publicError(w, 500, "server_error", "The operation could not be completed.", nil)
	}
}
func publicStorageError(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrAdminInvalid) {
		publicError(w, 400, "validation_failed", "Resource fields failed validation.", nil)
		return
	}
	if errors.Is(err, storage.ErrAdminConflict) {
		publicError(w, 409, "resource_conflict", "The requested resource conflicts with existing state.", nil)
		return
	}
	if errors.Is(err, storage.ErrAdminPermission) {
		publicError(w, 403, "permission_denied", "Credential authorization is required.", nil)
		return
	}
	switch storage.ClassifyError(err) {
	case storage.ErrorInvalid:
		publicError(w, 400, "validation_failed", "Resource fields failed validation.", nil)
	case storage.ErrorConflict, storage.ErrorPrecondition:
		publicError(w, 409, "resource_conflict", "The requested resource conflicts with existing state.", nil)
	case storage.ErrorUnavailable:
		publicError(w, 503, "temporarily_unavailable", "Retry the operation.", nil)
	default:
		publicError(w, 500, "server_error", "The operation could not be completed.", nil)
	}
}

func (a *publicContractAPI) deregister(w http.ResponseWriter, r *http.Request, serviceKey, instanceName string) {
	environment := r.URL.Query().Get("environment")
	if environment == "" {
		publicError(w, http.StatusBadRequest, "validation_failed", "environment is required.", nil)
		return
	}
	service, err := a.services.GetByName(r.Context(), serviceKey)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist.")
		return
	}
	env, err := a.environments.GetByKey(r.Context(), environment)
	if err != nil {
		publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
		return
	}
	if !environmentAllowed(r, env.GetId()) {
		publicError(w, http.StatusForbidden, "permission_denied", "Application key is not authorized for this environment.", nil)
		return
	}
	if !a.authorizeRegistryWriter(w, r, service.Id, env.Id) {
		return
	}
	var instanceID string
	err = a.db.QueryRow(r.Context(), `SELECT i.id FROM service_instances i JOIN instance_environment_scope d ON d.instance_id=i.id
		WHERE d.service_id=? AND d.environment_id=? AND i.name=?`, service.Id, env.Id, instanceName).Scan(&instanceID)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err == nil {
		ctx := r.Context()
		// An environment-addressed deregistration cannot delete shared infrastructure.
		err = storage.NewInstanceRepository(a.db).Delete(storage.WithEnvironmentAccess(ctx, []string{env.Id}), instanceID)
	}
	if errors.Is(err, storage.ErrHealthCheckDependency) {
		publicError(w, http.StatusConflict, "health_check_dependency", "Delete or change the targets of associated Health Checks before deregistering this instance.", nil)
		return
	}
	if err != nil {
		publicStorageError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func visibleEnvironmentIDs(r *http.Request, ids []string) []string {
	visible := []string{}
	for _, id := range ids {
		if environmentAllowed(r, id) {
			visible = append(visible, id)
		}
	}
	return visible
}

func (a *publicContractAPI) effectiveHealth(r *http.Request, id, environment string, enabled bool) (string, error) {
	if !enabled {
		return "Disabled", nil
	}
	snapshot, err := storage.NewHealthRepository(a.db).CurrentHealth(r.Context(), environment)
	return healthOrUnknown(snapshot.Instances[id]), err
}

func healthOrUnknown(state string) string {
	if state == "" {
		return "Unknown"
	}
	return state
}

func (a *publicContractAPI) healthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		publicError(w, 405, "method_not_allowed", "Only GET is supported.", nil)
		return
	}
	environmentID := ""
	if key := r.URL.Query().Get("environment"); key != "" {
		env, err := a.environments.GetByKey(r.Context(), key)
		if err != nil {
			publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
			return
		}
		if !environmentAllowed(r, env.Id) {
			publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
			return
		}
		environmentID = env.Id
	}
	snapshot, err := storage.NewHealthRepository(a.db).MonitoringHealth(r.Context(), environmentID)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, snapshot)
}

func (a *publicContractAPI) discovery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	parts := resourcePathParts(r.URL.Path, "/api/v1/discovery/")
	if len(parts) < 1 || len(parts) > 2 || len(parts) == 2 && parts[1] != "resolve" {
		publicError(w, 404, "resource_not_found", "Resource does not exist.", nil)
		return
	}
	if r.Method != http.MethodGet {
		publicError(w, 405, "method_not_allowed", "Only GET is supported.", nil)
		return
	}
	serviceKey := parts[0]
	queryValues, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		publicError(w, 400, "validation_failed", "Invalid discovery query parameters.", nil)
		return
	}
	environment := queryValues.Get("environment")
	if environment == "" {
		publicError(w, 400, "validation_failed", "Environment key is required.", map[string][]string{"environment": {"Environment key is required."}})
		return
	}
	policy := queryValues.Get("health")
	if policy == "" {
		policy = "usable"
	}
	if policy != "usable" && policy != "healthy" && policy != "all" {
		publicError(w, 400, "validation_failed", "Unsupported health policy.", map[string][]string{"health": {"Use usable, healthy or all."}})
		return
	}
	resolve := len(parts) == 2
	instanceName := queryValues.Get("instance")
	if queryValues.Has("instance") && (len(queryValues["instance"]) != 1 || !validPublicKey(instanceName)) {
		publicError(w, 400, "validation_failed", "Instance must be a single valid instance key.", nil)
		return
	}
	endpointName := queryValues.Get("endpoint")
	env, err := a.environments.GetByKey(r.Context(), environment)
	if err != nil {
		publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
		return
	}
	if !environmentAllowed(r, env.Id) {
		publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
		return
	}
	if !env.Enabled {
		publicError(w, 409, "environment_disabled", "Environment is disabled.", nil)
		return
	}
	service, err := a.services.GetByName(r.Context(), serviceKey)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist.")
		return
	}
	// Read the designation and eligible endpoint rows together so a reassignment
	// cannot race selection. Keep a retired primary visible only to the resolver.
	query := `SELECT si.id,si.name,si.address,COALESCE(si.description,''),si.enabled,si.deleted_at IS NULL,
		COALESCE(m.primary_deployment_id=d.id,FALSE),COALESCE(e.id,''),COALESCE(e.name,''),
		COALESCE(e.kind,0),COALESCE(e.port,0),COALESCE(e.path,''),COALESCE(e.primary_endpoint,FALSE)
		FROM service_deployments d
		JOIN instance_environments m ON m.environment_id=d.environment_id
		JOIN service_instances si ON si.id=m.instance_id
		JOIN service_deployments owner ON owner.id=si.deployment_id AND owner.service_id=d.service_id
		LEFT JOIN endpoints e ON e.instance_id=si.id AND e.deleted_at IS NULL AND e.enabled=TRUE AND si.enabled=TRUE
		WHERE d.environment_id=? AND d.service_id=? AND d.deleted_at IS NULL
		AND (si.deleted_at IS NULL OR (? AND m.primary_deployment_id=d.id))
		AND (?='' OR si.name=?) ORDER BY si.name,e.name`
	snapshot, err := storage.NewHealthRepository(a.db).CurrentHealthForServices(r.Context(), env.Id, []string{service.Id})
	if err != nil {
		publicStorageError(w, err)
		return
	}
	rows, err := a.db.Query(r.Context(), query, env.Id, service.Id, instanceName == "", instanceName, instanceName)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	defer rows.Close()

	response := publicDiscoveryResponse{Service: serviceKey, Environment: environment, Instances: []publicInstance{}}
	indices := map[string]int{}
	requested := map[string]struct{}{}
	namedExists := false
	primaryID := ""
	for rows.Next() {
		var id, name, host, description, eid, ename, kind, path string
		var port int32
		var enabled, live, primaryInstance, primaryEndpoint bool
		if err := rows.Scan(&id, &name, &host, &description, &enabled, &live, &primaryInstance, &eid, &ename, &kind, &port, &path, &primaryEndpoint); err != nil {
			publicStorageError(w, err)
			return
		}
		if primaryInstance {
			primaryID = id
		}
		if instanceName != "" && live {
			requested[id] = struct{}{}
		}
		if !live || !enabled || eid == "" {
			continue
		}
		if endpointName != "" {
			if ename != endpointName {
				continue
			}
			namedExists = true
		}
		state := healthOrUnknown(snapshot.Instances[id])
		if policy == "healthy" && state != "Healthy" || policy == "usable" && (state == "Unhealthy" || state == "Disabled") {
			continue
		}
		p := kindFromDB(kind)
		if _, err := address.FormatValue(p, host, port, path); err != nil {
			continue
		}
		idx, ok := indices[id]
		if !ok {
			idx = len(response.Instances)
			indices[id] = idx
			response.Instances = append(response.Instances, publicInstance{
				ID: id, EnvironmentIDs: []string{env.Id}, Name: name, Address: host, Description: description,
				Enabled: true, Primary: primaryInstance, Healthy: state == "Healthy", HealthState: state,
			})
		}
		response.Instances[idx].Endpoints = append(response.Instances[idx].Endpoints, publicEndpoint{
			ID: eid, Name: ename, Kind: strings.ToUpper(p), Port: port, Path: address.PublicPath(p, path),
			Primary: primaryEndpoint, Enabled: true, Address: host,
		})
	}
	if err := rows.Err(); err != nil {
		publicStorageError(w, err)
		return
	}

	if instanceName != "" {
		switch len(requested) {
		case 0:
			publicError(w, 404, "instance_not_found", "Named instance does not exist in this environment.", nil)
			return
		case 1:
		default:
			publicError(w, 409, "ambiguous_instance", "Multiple instances have the requested name in this environment.", nil)
			return
		}
	}
	key := discovery.Key{ServiceID: service.Id, EnvironmentID: env.Id}
	if instanceName == "" && primaryID != "" {
		if _, eligible := indices[primaryID]; !eligible {
			if !resolve && len(response.Instances) > 0 {
				response.Selection = &discoverySelection{ErrorCode: "primary_instance_unavailable"}
			} else {
				publicError(w, 404, "primary_instance_unavailable", "The primary instance has no eligible endpoint under the requested filters.", nil)
				return
			}
		}
	}
	if len(response.Instances) == 0 {
		if endpointName != "" && !namedExists {
			publicError(w, 404, "endpoint_not_found", "Named endpoint does not exist or is disabled.", nil)
		} else if instanceName != "" {
			publicError(w, 404, "instance_unavailable", "The named instance has no eligible endpoint under the requested filters.", nil)
		} else {
			publicError(w, 404, "no_healthy_instance", "No eligible discovery candidate was found.", nil)
		}
		return
	}
	sort.SliceStable(response.Instances, func(i, j int) bool {
		a, b := response.Instances[i], response.Instances[j]
		if a.Healthy != b.Healthy {
			return a.Healthy
		}
		return a.Name < b.Name
	})
	if response.Selection == nil {
		instance := response.Instances[0]
		for _, candidate := range response.Instances {
			if instanceName == "" && (primaryID != "" && candidate.ID == primaryID || primaryID == "" && candidate.Name == "default") {
				instance = candidate
				break
			}
		}
		endpoint := instance.Endpoints[0]
		if endpointName == "" {
			for _, candidate := range instance.Endpoints {
				if candidate.Primary {
					endpoint = candidate
					break
				}
			}
		}
		if resolve {
			a.resolveDiscovery(w, r, response, instance, endpoint, key)
			return
		}
		response.Selection = &discoverySelection{InstanceID: instance.ID, EndpointID: endpoint.ID}
	}
	a.writeDiscovery(w, r, response, key)
}

func (a *publicContractAPI) writeDiscovery(w http.ResponseWriter, r *http.Request, response any, key discovery.Key) {
	if err := writeJSON(w, http.StatusOK, response); err == nil && a.tracker != nil {
		a.tracker.RecordConsumer(key, time.Now().UTC(), discovery.ConsumerFromHeaders(r.Header, a.insights.ConsumerTracking))
	}
}

func (a *publicContractAPI) resolveDiscovery(w http.ResponseWriter, r *http.Request, response publicDiscoveryResponse, instance publicInstance, selected publicEndpoint, key discovery.Key) {
	resolvedValue, err := address.FormatValue(selected.Kind, instance.Address, selected.Port, selected.Path)
	if err != nil {
		publicError(w, http.StatusInternalServerError, "server_error", "Resolved endpoint could not be formatted.", nil)
		return
	}
	a.writeDiscovery(w, r, publicResolveResponse{
		Service:     response.Service,
		Environment: response.Environment,
		Instance: publicResolveInstance{
			Name:        instance.Name,
			Address:     instance.Address,
			HealthState: instance.HealthState,
			Primary:     instance.Primary,
		},
		Endpoint: publicResolveEndpoint{
			Name:    selected.Name,
			Kind:    selected.Kind,
			Port:    selected.Port,
			Path:    selected.Path,
			Primary: selected.Primary,
			Enabled: selected.Enabled,
		},
		ResolvedValue: resolvedValue,
	}, key)
}

func publicKind(value string) (registryv1.EndpointKind, bool) {
	switch strings.ToLower(value) {
	case "http":
		return registryv1.EndpointKind_ENDPOINT_KIND_HTTP, true
	case "https":
		return registryv1.EndpointKind_ENDPOINT_KIND_HTTPS, true
	case "grpc":
		return registryv1.EndpointKind_ENDPOINT_KIND_GRPC, true
	case "tcp":
		return registryv1.EndpointKind_ENDPOINT_KIND_TCP, true
	case "udp":
		return registryv1.EndpointKind_ENDPOINT_KIND_UDP, true
	case "postgres", "postgresql":
		return registryv1.EndpointKind_ENDPOINT_KIND_POSTGRES, true
	case "redis":
		return registryv1.EndpointKind_ENDPOINT_KIND_REDIS, true
	case "amqp":
		return registryv1.EndpointKind_ENDPOINT_KIND_AMQP, true
	case "amqps":
		return registryv1.EndpointKind_ENDPOINT_KIND_AMQPS, true
	case "custom":
		return registryv1.EndpointKind_ENDPOINT_KIND_CUSTOM, true
	}
	return registryv1.EndpointKind_ENDPOINT_KIND_UNSPECIFIED, false
}
func kindFromDB(value string) string {
	switch value {
	case "1", "ENDPOINT_KIND_HTTP":
		return "http"
	case "2", "ENDPOINT_KIND_HTTPS":
		return "https"
	case "3", "ENDPOINT_KIND_GRPC":
		return "grpc"
	case "4", "ENDPOINT_KIND_TCP":
		return "tcp"
	case "5", "ENDPOINT_KIND_UDP":
		return "udp"
	case "6", "ENDPOINT_KIND_POSTGRES":
		return "postgres"
	case "7", "ENDPOINT_KIND_REDIS":
		return "redis"
	case "8", "ENDPOINT_KIND_CUSTOM":
		return "custom"
	case "9", "ENDPOINT_KIND_AMQP":
		return "amqp"
	case "10", "ENDPOINT_KIND_AMQPS":
		return "amqps"
	}
	return strings.ToLower(strings.TrimPrefix(value, "ENDPOINT_KIND_"))
}
func publicAddress(kind, path, host string, port int32) string {
	value, _ := address.FormatValue(kind, host, port, path)
	return value
}
func endpointAddress(kind registryv1.EndpointKind, path, host string, port int32) string {
	return publicAddress(kindFromDB(kind.String()), path, host, port)
}
func publicError(w http.ResponseWriter, status int, code, detail string, fields map[string][]string) {
	problem.Write(w, status, code, detail, fields)
}
