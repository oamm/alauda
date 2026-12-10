package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

const networkAPI = "/api/v1/security/network-policies"
const settingsAPI = "/api/v1/settings"
const maintenanceAPI = settingsAPI + "/maintenance"

type networkConfigurationView struct {
	MigratedLegacy        bool                   `json:"migratedLegacy"`
	DefaultAction         string                 `json:"defaultAction"`
	PolicyVersion         string                 `json:"policyVersion"`
	DeploymentBoundary    health.NetworkBoundary `json:"deploymentBoundary"`
	ProtectedDestinations string                 `json:"protectedDestinations"`
}

type administration struct {
	db          *storage.Database
	executor    *health.Executor
	cfg         *config.Config
	mu          sync.Mutex
	metrics     storage.StorageSnapshot
	evaluator   *rateLimiter
	validations chan struct{}
	operational *storage.OperationalSettings
}

func registerAdministration(mux *http.ServeMux, db *storage.Database, cfg *config.Config, executor *health.Executor, settings ...*storage.OperationalSettings) {
	a := administration{db: db, executor: executor, cfg: cfg, evaluator: &rateLimiter{clients: map[string]*rateBucket{}, rate: 0.5, burst: 10, now: time.Now}, validations: make(chan struct{}, 4)}
	if len(settings) > 0 {
		a.operational = settings[0]
	}
	mux.HandleFunc("GET "+networkAPI, a.listNetwork)
	mux.HandleFunc("POST "+networkAPI, a.saveNetwork)
	mux.HandleFunc("GET "+networkAPI+"/{id}", a.networkDetail)
	mux.HandleFunc("PUT "+networkAPI+"/{id}", a.saveNetwork)
	mux.HandleFunc("DELETE "+networkAPI+"/{id}", a.saveNetwork)
	mux.HandleFunc("POST "+networkAPI+"/evaluate", a.evaluate)
	mux.HandleFunc("POST "+networkAPI+"/preview", a.previewNetwork)
	mux.HandleFunc("GET "+networkAPI+"/configuration", a.networkConfiguration)
	mux.HandleFunc("GET /api/v1/security/blocked-destinations", a.blocked)
	mux.HandleFunc("GET /api/v1/security/blocked-destinations/attempts", a.blockedAttempts)
	mux.HandleFunc("GET /api/v1/security/audit", a.audit)
	mux.HandleFunc("GET /api/v1/security/audit/{id}", a.audit)
	mux.HandleFunc("GET "+settingsAPI, a.general)
	mux.HandleFunc("GET "+settingsAPI+"/retention", a.retention)
	mux.HandleFunc("GET "+settingsAPI+"/retention/{dataset}", a.retention)
	mux.HandleFunc("PUT "+settingsAPI+"/retention/{dataset}", a.retention)
	mux.HandleFunc("POST "+settingsAPI+"/retention/preview", a.retentionPreview)
	mux.HandleFunc("GET "+maintenanceAPI+"/schedule", a.schedule)
	mux.HandleFunc("PUT "+maintenanceAPI+"/schedule", a.schedule)
	mux.HandleFunc("GET "+maintenanceAPI+"/status", a.maintenanceStatus)
	mux.HandleFunc("GET "+maintenanceAPI+"/storage", a.storageMetrics)
	mux.HandleFunc("POST "+maintenanceAPI+"/cleanup", a.queueCleanup)
	mux.HandleFunc("GET "+maintenanceAPI+"/history", a.history)
	mux.HandleFunc("GET "+maintenanceAPI+"/history/{id}", a.history)
}

func adminActor(r *http.Request) storage.AdminActor {
	actor := storage.AdminActor{Name: "local-development", CorrelationID: auth.AdministrationCorrelationID(r.Context())}
	if actor.CorrelationID == "" {
		actor.CorrelationID = uuid.NewString()
	}
	if p, ok := auth.PrincipalFromContext(r.Context()); ok {
		actor.Name, actor.ID = p.Username, p.UserID
		if actor.ID == "" {
			actor.ID = p.TokenID
		}
		if actor.ID == "" {
			actor.ID = p.ApplicationKeyID
		}
		if actor.Name == "" {
			actor.Name = "application-key"
		}
	}
	return actor
}

func adminError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, health.ErrNetworkPolicyUnavailable):
		publicError(w, 503, "policy_unavailable", "Current network authorization is unavailable.", nil)
	case errors.Is(err, storage.ErrAgentPolicy):
		publicError(w, 403, "SecurityPolicyDenied", err.Error(), nil)
	case errors.Is(err, storage.ErrAdminConflict):
		publicError(w, 409, "concurrent_modification", err.Error(), nil)
	case errors.Is(err, storage.ErrAdminPermission):
		publicError(w, 403, "permission_denied", err.Error(), nil)
	case errors.Is(err, storage.ErrAdminProtected):
		publicError(w, 409, "protected_configuration", err.Error(), nil)
	case errors.Is(err, storage.ErrAdminInvalid):
		publicError(w, 400, "validation_failed", err.Error(), nil)
	case errors.Is(err, sql.ErrNoRows):
		publicError(w, 404, "resource_not_found", "The requested resource is unavailable.", nil)
	default:
		publicStorageError(w, err)
	}
	return true
}

func adminPage(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	q := r.URL.Query()
	for _, values := range q {
		for _, v := range values {
			if len(v) > 256 {
				publicError(w, 400, "validation_failed", "The filter exceeds its maximum length.", nil)
				return 0, 0, false
			}
		}
	}
	size, offset := 25, 0
	var err error
	if raw := q.Get("pageSize"); raw != "" {
		size, err = strconv.Atoi(raw)
	}
	if err == nil && q.Get("pageToken") != "" {
		offset, err = strconv.Atoi(q.Get("pageToken"))
	}
	if err != nil || size < 1 || size > 100 || offset < 0 || offset > 1000000 {
		publicError(w, 400, "validation_failed", "Use a page size between 1 and 100 and the returned page token.", nil)
		return 0, 0, false
	}
	return size, offset, true
}

func adminItems[T any](items []T, size, offset int) map[string]any {
	next := ""
	if len(items) > size {
		items = items[:size]
		next = strconv.Itoa(offset + size)
	}
	if items == nil {
		items = []T{}
	}
	return map[string]any{"items": items, "nextPageToken": next}
}

func adminDecode(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	return decodePublic(w, r, out)
}

// Complete revisioned collections need a larger, still bounded request budget.
func adminCollectionDecode(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	return decodePublic(w, r, out)
}

func networkStatus(rule health.NetworkRule, now time.Time) string {
	if !rule.Enabled {
		return "Disabled"
	}
	if rule.ExpiresAt != nil && !rule.ExpiresAt.After(now) {
		return "Expired"
	}
	return "Active"
}

func (a *administration) listNetwork(w http.ResponseWriter, r *http.Request) {
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	s, err := a.executor.CurrentNetworkPolicy(r.Context())
	if adminError(w, err) {
		return
	}
	rules := append(a.executor.BuiltinNetworkRules(), s.Rules...)
	q := r.URL.Query()
	search := strings.ToLower(q.Get("search"))
	items := []health.NetworkRule{}
	allow, deny := 0, 0
	now := time.Now()
	for _, rule := range rules {
		status := networkStatus(rule, now)
		if status == "Active" {
			if rule.Action == "Allow" {
				allow++
			} else if rule.Action == "Deny" {
				deny++
			}
		}
		scopeMatch := func(filter, value string) bool { return q.Get(filter) == "" || q.Get(filter) == value }
		if q.Get("environmentId") != "" && !rule.HasEnvironment(q.Get("environmentId")) || q.Get("source") != "" && !rule.HasExecutionSource(q.Get("source")) || !scopeMatch("action", rule.Action) || !scopeMatch("origin", rule.Origin) || !scopeMatch("status", status) {
			continue
		}
		if !strings.Contains(strings.ToLower(rule.Name+" "+rule.DestinationLabel()), search) && !rule.MatchesDestination(search) {
			continue
		}
		rule.Justification, rule.Description = "", ""
		items = append(items, rule)
	}
	slices.SortFunc(items, func(x, y health.NetworkRule) int {
		if byName := strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); byName != 0 {
			return byName
		}
		return strings.Compare(x.ID, y.ID)
	})
	offset = min(offset, len(items))
	page := adminItems(items[offset:min(len(items), offset+size+1)], size, offset)
	page["allowRules"], page["denyRules"], page["policyVersion"] = allow, deny, s.Version
	page["defaultAction"] = s.DefaultAction
	if q.Get("summary") == "true" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if count, err := a.db.BlockedAttemptCount(ctx, now.Add(-24*time.Hour)); err == nil {
			page["blockedAttempts"] = count
		}
	}
	writeJSON(w, 200, page)
}

func (a *administration) networkDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, rule := range a.executor.BuiltinNetworkRules() {
		if rule.ID == id {
			writeJSON(w, 200, rule)
			return
		}
	}
	rule, err := a.db.NetworkRule(r.Context(), id)
	if !adminError(w, err) {
		writeJSON(w, 200, rule)
	}
}

func (a *administration) saveNetwork(w http.ResponseWriter, r *http.Request) {
	if _, err := a.executor.CurrentNetworkPolicy(r.Context()); adminError(w, err) {
		return
	}
	var rule health.NetworkRule
	if !adminDecode(w, r, &rule) {
		return
	}
	item, err := a.db.SaveNetworkRule(r.Context(), adminActor(r), r.PathValue("id"), rule, r.Method == "DELETE")
	if adminError(w, err) {
		return
	}
	if r.Method == "DELETE" {
		writeJSON(w, 200, map[string]bool{"deleted": true})
		return
	}
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	writeJSON(w, status, item)
}

func (a *administration) evaluate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.evaluator.allow(adminActor(r).ID + "@" + clientAddress(r)) {
		w.Header().Set("Retry-After", "2")
		publicError(w, 429, "rate_limited", "Policy evaluation is temporarily rate limited.", nil)
		return
	}
	var input struct {
		health.ConnectionScope
		CheckID   string              `json:"healthCheckId,omitempty"`
		Candidate *health.NetworkRule `json:"candidateRule,omitempty"`
		ReplaceID string              `json:"replaceRuleId,omitempty"`
		Mode      string              `json:"mode,omitempty"`
	}
	if !adminDecode(w, r, &input) {
		return
	}
	validate := input.Mode == health.DestinationValidationMode
	if input.Mode != "" && input.Mode != health.PolicyEvaluationMode && !validate || validate && input.Candidate != nil {
		publicError(w, 400, "evaluation_unavailable", "Select Policy only or Validate destination. Draft rules support Policy only.", nil)
		return
	}
	principal, _ := auth.PrincipalFromContext(r.Context())
	if validate && (principal.UserID == "" || principal.ApplicationKeyID != "" || principal.Role != auth.RoleAdministrator || len(principal.EnvironmentIDs) != 0 || !auth.HasScope(principal.Scopes, auth.ScopeAdmin)) {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	var savedTarget *health.Target
	var assignedAgent string
	scope := input.ConnectionScope
	if input.ReplaceID != "" && input.Candidate == nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	if input.Candidate != nil {
		required := auth.Scope("security.policies.create")
		if input.ReplaceID != "" {
			required = "security.policies.update"
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || !auth.HasScope(principal.Scopes, required) {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		if input.CheckID != "" {
			publicError(w, 400, "evaluation_unavailable", "A draft rule requires an explicit connection context.", nil)
			return
		}
		if err := a.db.ValidateNetworkRuleScope(r.Context(), *input.Candidate); adminError(w, err) {
			return
		}
	}
	if input.CheckID != "" {
		if scope != (health.ConnectionScope{}) {
			publicError(w, 400, "evaluation_unavailable", "A saved check cannot be combined with connection overrides.", nil)
			return
		}
		target, err := storage.NewHealthRepository(a.db).CredentialConfigurationTarget(r.Context(), input.CheckID)
		if adminError(w, err) {
			return
		}
		var errAgent error
		assignedAgent, errAgent = a.db.CheckAgent(r.Context(), input.CheckID)
		if adminError(w, errAgent) {
			return
		}
		source := "Core"
		if assignedAgent != "" {
			source = "Agent"
		}
		targetContext := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Source: source, AgentID: assignedAgent}
		savedTarget = &targetContext
		scope, err = health.HealthConnectionScope(targetContext)
		if err != nil {
			publicError(w, 400, "evaluation_unavailable", err.Error(), nil)
			return
		}
	}
	service := scope.ServiceID
	if service == "" && (scope.Protocol == "secret-provider-https" || savedTarget != nil && savedTarget.Check.DirectTarget != nil) {
		service = health.All
	}
	if err := a.db.ValidateNetworkScope(r.Context(), scope.EnvironmentID, service); adminError(w, err) {
		return
	}
	if scope.AgentID != "" {
		agent, err := a.db.Agent(r.Context(), scope.AgentID)
		if adminError(w, err) {
			return
		}
		if scope.Source != "Agent" || !slices.Contains(agent.Environments, scope.EnvironmentID) {
			publicError(w, 400, "AgentEnvironmentUnauthorized", "Select an Agent authorized for the environment.", nil)
			return
		}
	}
	var result health.NetworkDecision
	var err error
	if validate {
		if scope.Source == "Agent" {
			publicError(w, 400, "AgentAssignedCheckRequired", "Run the saved check through its assigned Agent. Core has not resolved or contacted this destination.", nil)
			return
		}
		if !health.SupportsDestinationValidation(scope) {
			publicError(w, 400, "evaluation_unavailable", health.ErrDestinationValidationUnsupported.Error(), nil)
			return
		}
		select {
		case a.validations <- struct{}{}:
			defer func() { <-a.validations }()
		default:
			w.Header().Set("Retry-After", "2")
			publicError(w, 429, "rate_limited", "Destination validation is temporarily at capacity.", nil)
			return
		}
		actor := adminActor(r)
		_, auditErr := storage.NewAuditRepository(a.db).Create(r.Context(), storage.AuditLog{Actor: actor.Name, ActorID: actor.ID,
			Action: "network.destination.validate", ResourceType: "network_policy", ResourceID: input.CheckID,
			ChangeDescription: "Destination validation requested", Metadata: map[string]string{"correlationId": actor.CorrelationID}})
		if adminError(w, auditErr) {
			return
		}
		if savedTarget != nil {
			result, err = a.executor.ValidateHealthDestination(r.Context(), *savedTarget)
		} else {
			result, err = a.executor.ValidateDestination(r.Context(), scope)
		}
	} else if savedTarget != nil {
		result, err = a.executor.ExplainHealthPolicy(r.Context(), *savedTarget)
	} else if input.Candidate != nil {
		result, err = a.executor.ExplainDraftPolicy(r.Context(), scope, health.NetworkRuleDraft{Rule: *input.Candidate, ReplaceID: input.ReplaceID})
	} else {
		result, err = a.executor.ExplainPolicy(r.Context(), scope)
	}
	if errors.Is(err, health.ErrNetworkPolicyUnavailable) {
		publicError(w, 503, "policy_unavailable", err.Error(), nil)
		return
	}
	if errors.Is(err, health.ErrAgentDestinationUnsupported) {
		publicError(w, 400, "AgentDestinationUnsupported", err.Error(), nil)
		return
	}
	if errors.Is(err, health.ErrDraftRuleChanged) {
		publicError(w, 409, "concurrent_modification", err.Error(), nil)
		return
	}
	if err != nil {
		publicError(w, 400, "evaluation_unavailable", err.Error(), nil)
		return
	}
	result.CanRunSaved = savedTarget != nil && scope.Source == "Core" && savedTarget.Check.GetEnabled() && auth.HasScope(principal.Scopes, auth.ScopeHealthExecute) && canRunCheck(r.Context(), savedTarget.Check)
	if assignedAgent != "" && principal.UserID != "" && principal.ApplicationKeyID == "" && principal.Role != auth.RoleAutomation && auth.HasScope(principal.Scopes, "agents.read") {
		agent, err := a.db.Agent(r.Context(), assignedAgent)
		if err == nil && slices.Contains(agent.AssignedChecks, input.CheckID) {
			context := &health.AgentExecution{ID: agent.ID, Name: agent.Name, Hostname: agent.Host, Connectivity: agent.Connectivity, Readiness: agent.Readiness, Reason: agent.ReadinessReason}
			result.AssignedAgent = context
			if r.TLS != nil && a.cfg.Agents.Enabled && auth.HasScope(principal.Scopes, "agents.assign") && savedTarget.Check.GetEnabled() && agent.Connectivity == "Online" && agent.Readiness == "Ready" {
				_, err := a.db.AgentCheck(r.Context(), a.executor, agent.ID, input.CheckID)
				if err != nil {
					context.Reason = storage.AgentCheckRejection(err)
					if context.Reason == "" {
						context.Reason = "AgentCheckConfigurationUnavailable"
					}
				} else {
					context.Reason = "AgentMonitorSynchronizationRequired"
					if monitors, err := a.db.AgentMonitorSynchronization(r.Context(), agent.ID); err == nil {
						for _, monitor := range monitors {
							if monitor.ID == input.CheckID && monitor.Status == "Synchronized" {
								result.CanRunSaved, context.Reason = true, ""
								break
							}
						}
					}
				}
			}
		}
	}
	writeJSON(w, 200, result)
}

func (a *administration) networkConfiguration(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	snapshot, err := a.executor.CurrentNetworkPolicy(r.Context())
	if adminError(w, err) {
		return
	}
	writeJSON(w, 200, networkConfigurationView{
		MigratedLegacy: snapshot.Authorization != nil && snapshot.Authorization.LegacyImported,
		DefaultAction:  "Deny", PolicyVersion: snapshot.Version,
		DeploymentBoundary: a.executor.NetworkBoundary(), ProtectedDestinations: "Enforced",
	})
}

func (a *administration) previewNetwork(w http.ResponseWriter, r *http.Request) {
	if !a.evaluator.allow(adminActor(r).ID + "@" + clientAddress(r)) {
		publicError(w, 429, "rate_limited", "Policy preview is temporarily rate limited.", nil)
		return
	}
	var rule health.NetworkRule
	if !adminDecode(w, r, &rule) {
		return
	}
	if err := health.NormalizeNetworkRule(&rule); err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	if err := a.db.ValidateNetworkRuleScope(r.Context(), rule); adminError(w, err) {
		return
	}
	messages, err := a.executor.PreviewNetworkRule(r.Context(), rule)
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"warnings": messages})
	}
}

func (a *administration) blocked(w http.ResponseWriter, r *http.Request) {
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	since, ok := blockedSince(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	filters := storage.BlockedFilters{Since: since, Search: q.Get("search"), Environment: q.Get("environmentId"), Source: q.Get("source"), Reason: q.Get("reason")}
	items, err := a.db.BlockedDestinations(ctx, filters, size+1, offset)
	if !adminError(w, err) {
		writeJSON(w, 200, adminItems(items, size, offset))
	}
}

func blockedSince(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	hours := 24
	if value := r.URL.Query().Get("hours"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 168 {
			publicError(w, 400, "validation_failed", "Select a time window from 1 to 168 hours.", nil)
			return time.Time{}, false
		}
		hours = parsed
	}
	return time.Now().Add(-time.Duration(hours) * time.Hour), true
}

func (a *administration) blockedAttempts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	since, ok := blockedSince(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	key := storage.BlockedDestination{Host: q.Get("host"), Port: port, Protocol: q.Get("protocol"),
		ServiceID: q.Get("serviceId"), EnvironmentID: q.Get("environmentId"), Source: q.Get("source"), Reason: q.Get("reason")}
	if err != nil || port < 0 || port > 65535 || key.Host == "" || key.ServiceID == "" || key.EnvironmentID == "" || key.Source == "" {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	items, err := a.db.BlockedAttempts(ctx, key, since, size+1, offset)
	if !adminError(w, err) {
		writeJSON(w, 200, adminItems(items, size, offset))
	}
}

func (a *administration) audit(w http.ResponseWriter, r *http.Request) {
	repo := storage.NewAuditRepository(a.db)
	if id := r.PathValue("id"); id != "" {
		item, err := repo.Get(r.Context(), id)
		if !adminError(w, err) {
			writeJSON(w, 200, item)
		}
		return
	}
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	for _, key := range []string{"from", "to"} {
		if date := q.Get(key); date != "" {
			if _, err := time.Parse(time.RFC3339, date); err != nil {
				publicError(w, 400, "validation_failed", "Use RFC 3339 dates.", nil)
				return
			}
		}
	}
	items, _, err := repo.List(r.Context(), storage.AuditFilters{Actor: q.Get("actor"), Action: q.Get("action"), ResourceID: q.Get("resourceId"), ResourceType: q.Get("resourceType"), Status: q.Get("status"), From: q.Get("from"), To: q.Get("to")}, size+1, strconv.Itoa(offset))
	if adminError(w, err) {
		return
	}
	for _, item := range items {
		item.Changes = ""
		item.Metadata = nil
	}
	writeJSON(w, 200, adminItems(items, size, offset))
}

func (a *administration) general(w http.ResponseWriter, r *http.Request) {
	values := []map[string]any{{"name": "Storage provider", "value": a.db.Provider(), "origin": "Deployment", "requiresRestart": true}}
	protocol := "HTTP"
	if r.TLS != nil {
		protocol = "HTTPS"
	}
	values = append(values, map[string]any{"name": "Core listener", "value": protocol, "origin": "Current connection"})
	if a.operational != nil {
		names := map[string]string{config.WorkerCountProperty: "Core health workers", config.CheckIntervalProperty: "Health scheduling interval", config.PerDestinationProperty: "Per-destination concurrency", config.DiscoveryEnabledProperty: "Discovery insights"}
		for _, item := range a.operational.View().Items {
			name := names[item.Key]
			if name == "" {
				continue
			}
			var value any
			switch item.Key {
			case config.CheckIntervalProperty:
				t, _ := time.ParseDuration(item.Effective + "s")
				value = t.String()
			case config.DiscoveryEnabledProperty:
				value = item.Effective == "true"
			default:
				value, _ = strconv.Atoi(item.Effective)
			}
			values = append(values, map[string]any{"name": name, "value": value, "origin": item.Source, "requiresRestart": item.Behavior == "restart"})
		}
	} else if a.cfg != nil {
		values = append(values, map[string]any{"name": "Core health workers", "value": a.cfg.Health.WorkerCount, "origin": "Deployment", "requiresRestart": true},
			map[string]any{"name": "Health scheduling interval", "value": a.cfg.Health.CheckInterval.String(), "origin": "Deployment", "requiresRestart": true},
			map[string]any{"name": "Per-destination concurrency", "value": a.cfg.Health.PerDestination, "origin": "Deployment", "requiresRestart": true},
			map[string]any{"name": "Discovery insights", "value": a.cfg.DiscoveryInsights.Enabled, "origin": "Deployment", "requiresRestart": true})
	}
	writeJSON(w, 200, map[string]any{"items": values, "hasOperationalSettings": a.operational != nil})
}

func (a *administration) retention(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("dataset")
	if key == "" {
		items, err := a.db.ListRetention(r.Context())
		if !adminError(w, err) {
			writeJSON(w, 200, map[string]any{"items": items})
		}
		return
	}
	if r.Method == http.MethodGet {
		item, err := a.db.Retention(r.Context(), key)
		if !adminError(w, err) {
			writeJSON(w, 200, item)
		}
		return
	}
	var change storage.RetentionChange
	if !adminDecode(w, r, &change) {
		return
	}
	principal, ok := auth.PrincipalFromContext(r.Context())
	item, err := a.db.SaveRetention(r.Context(), adminActor(r), key, change, ok && auth.HasScope(principal.Scopes, "retention.activate"))
	if !adminError(w, err) {
		writeJSON(w, 200, item)
	}
}

func (a *administration) retentionPreview(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Dataset string `json:"datasetKey"`
		storage.RetentionChange
	}
	if !adminDecode(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	impact, err := a.db.PreviewRetention(ctx, input.Dataset, input.RetentionChange)
	if err == nil && impact.Current.Enabled && input.Version == impact.Current.Version && input.Hours == impact.Current.Hours && input.Hours > 0 {
		impact.Receipt, err = a.db.RetentionPreviewReceipt(ctx, adminActor(r), impact.Current, impact.CalculatedAt)
	}
	if !adminError(w, err) {
		writeJSON(w, 200, impact)
	}
}

func (a *administration) schedule(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		item, err := a.db.CleanupSchedule(r.Context())
		if !adminError(w, err) {
			writeJSON(w, 200, item)
		}
		return
	}
	var input storage.ScheduleChange
	if !adminDecode(w, r, &input) {
		return
	}
	item, err := a.db.SaveCleanupSchedule(r.Context(), adminActor(r), input)
	if !adminError(w, err) {
		writeJSON(w, 200, item)
	}
}

func (a *administration) maintenanceStatus(w http.ResponseWriter, r *http.Request) {
	status, latest, err := a.db.CleanupStatus(r.Context())
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"status": status, "lastExecution": latest})
	}
}

func (a *administration) storageMetrics(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(a.metrics.MeasuredAt) > 5*time.Minute {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		a.metrics = a.db.StorageSnapshot(ctx)
	}
	writeJSON(w, 200, a.metrics)
}

func (a *administration) queueCleanup(w http.ResponseWriter, r *http.Request) {
	if p, ok := auth.PrincipalFromContext(r.Context()); !ok || !auth.HasScope(p.Scopes, "retention.execute") {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	var input storage.CleanupRequest
	if !adminDecode(w, r, &input) {
		return
	}
	items, err := a.db.QueueCleanup(r.Context(), adminActor(r), input)
	if !adminError(w, err) {
		writeJSON(w, 202, map[string]any{"items": items})
	}
}

func (a *administration) history(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); id != "" {
		item, err := a.db.CleanupExecution(r.Context(), id)
		if !adminError(w, err) {
			writeJSON(w, 200, item)
		}
		return
	}
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	items, err := a.db.CleanupHistory(r.Context(), size+1, offset)
	if !adminError(w, err) {
		writeJSON(w, 200, adminItems(items, size, offset))
	}
}
