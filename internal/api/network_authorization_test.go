package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

func TestDestinationValidationHTTPAdmission(t *testing.T) {
	f := newPublicFixtureWithHealth(t, config.HealthConfig{})
	rule := health.NetworkRule{Name: "Fixture", Action: "Allow", DestinationType: "IP", Destination: "10.1.2.3",
		Protocol: "tcp", Ports: "6379", EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core", Enabled: true}
	var saved health.NetworkRule
	adminCall(t, f, "POST", networkAPI, rule, 201, &saved)
	input := map[string]any{"host": rule.Destination, "port": 6379, "protocol": "tcp", "environmentId": f.environmentID, "serviceId": f.serviceID, "executionSource": "Core"}
	var result health.NetworkDecision
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 200, &result)
	if result.Mode != health.PolicyEvaluationMode || result.AddressStatus != "Not evaluated" || len(result.Addresses) != 0 {
		t.Fatal("static request returned runtime evidence", result)
	}
	input["mode"] = health.DestinationValidationMode
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 200, &result)
	if result.Mode != health.DestinationValidationMode || result.AddressStatus != "Passed" || result.DNSStatus != "Not applicable" || len(result.Addresses) != 1 || result.Connectivity != "NotTested" || result.MatchedRuleID != saved.ID {
		t.Fatal("incorrect validation evidence", result)
	}
	input["executionSource"] = "Agent"
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 400, nil)
	input["executionSource"], input["candidateRule"] = "Core", rule
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 400, nil)
	delete(input, "candidateRule")
	var blocked struct{ Items []json.RawMessage }
	adminCall(t, f, "GET", "/api/v1/security/blocked-destinations", nil, 200, &blocked)
	if len(blocked.Items) != 0 {
		t.Fatal("validation wrote blocked-destination history")
	}
	entries, _, err := storage.NewAuditRepository(f.db).List(t.Context(), storage.AuditFilters{Action: "network.destination.validate"}, 10, "")
	if err != nil || len(entries) != 1 || strings.Contains(entries[0].Changes, rule.Destination) || strings.Contains(entries[0].ChangeDescription, rule.Destination) {
		t.Fatal("destination validation audit missing or contains its input", err)
	}
	evaluator, err := auth.NewRepository(f.db).CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "offline evaluator", Scopes: []auth.Scope{"security.policies.evaluate"}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = evaluator.Secret
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 403, nil)
	f.token = ""
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 401, nil)
}

func TestDestinationValidationRejectsExcessConcurrentRequests(t *testing.T) {
	f := newPublicFixture(t)
	a := administration{db: f.db, evaluator: &rateLimiter{clients: map[string]*rateBucket{}, rate: 0.5, burst: 10, now: time.Now}, validations: make(chan struct{}, 1)}
	a.validations <- struct{}{}
	request := httptest.NewRequest("POST", networkAPI+"/evaluate", strings.NewReader(`{"host":"redis.example.test","port":6379,"protocol":"redis","environmentId":"*","serviceId":"*","executionSource":"Core","mode":"validate-destination"}`))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(auth.WithPrincipal(request.Context(), &auth.Principal{UserID: "admin", Role: auth.RoleAdministrator, Scopes: []auth.Scope{auth.ScopeAdmin}}))
	response := httptest.NewRecorder()
	a.evaluate(response, request)
	if response.Code != 429 || response.Header().Get("Retry-After") == "" {
		t.Fatalf("overload was not bounded: %d", response.Code)
	}
}

func TestDestinationValidationSavedCheckUsesServerOwnedContext(t *testing.T) {
	f := newPublicFixture(t)
	ctx := t.Context()
	deployment, err := storage.NewDeploymentRepository(f.db).Create(ctx, &v1.CreateDeploymentRequest{EnvironmentId: f.environmentID, ServiceId: f.serviceID, HealthEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := storage.NewInstanceRepository(f.db).Create(ctx, &v1.CreateInstanceRequest{DeploymentId: deployment.Id, Name: "redis-fixture", Address: "10.1.2.3", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := storage.NewEndpointRepository(f.db).Create(ctx, &v1.CreateEndpointRequest{InstanceId: instance.Id, Name: "redis", Kind: v1.EndpointKind_ENDPOINT_KIND_REDIS, Port: 6379, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	check, err := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		Name: "saved target", InstanceId: instance.Id, EndpointId: endpoint.Id,
		Type: health.ParseProviderType("redis"), Enabled: true, IntervalSeconds: 60, TimeoutSeconds: 5,
		Metadata: map[string]string{"operation": "redis-ping", "portOverride": "6380", "tlsMode": "disable"},
	})
	if err != nil {
		t.Fatal(err)
	}
	allow := health.NetworkRule{Name: "Saved destination", Action: "Allow", DestinationType: "IP", Destination: "10.1.2.3",
		Protocol: "redis", Ports: "6380", EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core", Enabled: true}
	adminCall(t, f, "POST", networkAPI, allow, 201, nil)
	request := map[string]any{"healthCheckId": check.Id, "mode": health.DestinationValidationMode}
	var result health.NetworkDecision
	adminCall(t, f, "POST", networkAPI+"/evaluate", request, 200, &result)
	if result.Destination.Host != "10.1.2.3" || result.Destination.Port != 6380 || result.Destination.Protocol != "redis" ||
		result.EnvironmentID != f.environmentID || result.ServiceID != f.serviceID || result.Source != "Core" || result.AddressStatus != "Passed" || !result.CanRunSaved {
		t.Fatal("saved context did not preserve its target and overrides", result)
	}
	request["host"] = "10.1.2.4"
	adminCall(t, f, "POST", networkAPI+"/evaluate", request, 400, nil)
}

func TestPolicyOnlyPreviewAndEvaluationThroughHTTP(t *testing.T) {
	f := newPublicFixtureWithHealth(t, config.HealthConfig{})
	rule := health.NetworkRule{Name: "Dev Redis", Action: "Allow", DestinationType: "Hostname",
		Destination: "creative-sunfish-19514.upstash.io", Protocol: "redis", Ports: "6379",
		EnvironmentID: f.environmentID, ServiceID: health.All, Source: "Core", Enabled: true}
	body, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	w := f.request(http.MethodPost, networkAPI+"/preview", string(body))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"warnings":[]`) {
		t.Fatalf("scoped preview: %d %s", w.Code, w.Body.String())
	}
	w = f.request(http.MethodPost, networkAPI, string(body))
	if w.Code != 201 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	evaluation, _ := json.Marshal(health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: rule.Destination, Port: 6379, Protocol: "redis"}, EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core"})
	w = f.request(http.MethodPost, networkAPI+"/evaluate", string(evaluation))
	var decision health.NetworkDecision
	if err = json.Unmarshal(w.Body.Bytes(), &decision); w.Code != 200 || err != nil || decision.CandidateRuleID == "" || decision.ReasonCode != "ResolutionRequired" || decision.Connectivity != "NotTested" {
		t.Fatalf("evaluation: %d %s", w.Code, w.Body.String())
	}
	w = f.request(http.MethodGet, networkAPI+"/configuration", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "canManageNetworks") || strings.Contains(w.Body.String(), "networkAuthorization") {
		t.Fatalf("configuration: %d %s", w.Code, w.Body.String())
	}
}

func TestDraftPolicyEvaluationHTTPIsHypotheticalAndAuthorized(t *testing.T) {
	f := newPublicFixture(t)
	rule := health.NetworkRule{Name: "Database", Action: "Deny", DestinationType: "IP", Destination: "192.168.0.42",
		Protocol: "postgres", Ports: "5432", EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core", Enabled: true}
	var original health.NetworkRule
	adminCall(t, f, "POST", networkAPI, rule, 201, &original)
	var before, after networkConfigurationView
	adminCall(t, f, "GET", networkAPI+"/configuration", nil, 200, &before)

	input := map[string]any{"host": rule.Destination, "port": 5432, "protocol": rule.Protocol,
		"environmentId": f.environmentID, "serviceId": f.serviceID, "executionSource": "Core"}
	original.Action = "Allow"
	input["candidateRule"], input["replaceRuleId"] = original, original.ID
	var result health.NetworkDecision
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 200, &result)
	if !result.Hypothetical || !result.DraftMatched || result.StaticOutcome != "MatchingAllow" || result.Version != before.PolicyVersion ||
		result.MatchedRuleID != original.ID || result.Connectivity != "NotTested" || result.EvaluatedAt == nil {
		t.Fatalf("unexpected hypothetical result: %+v", result)
	}
	adminCall(t, f, "GET", networkAPI+"/configuration", nil, 200, &after)
	var stored health.NetworkRule
	adminCall(t, f, "GET", networkAPI+"/"+original.ID, nil, 200, &stored)
	if before.PolicyVersion != after.PolicyVersion || stored.Action != "Deny" || stored.Version != original.Version {
		t.Fatalf("draft altered current policy: before=%+v after=%+v persisted=%+v", before, after, stored)
	}
	var blocked struct{ Items []json.RawMessage }
	adminCall(t, f, "GET", "/api/v1/security/blocked-destinations", nil, 200, &blocked)
	if len(blocked.Items) != 0 {
		t.Fatal("draft evaluation changed blocked-destination history")
	}
	original.Version++
	input["candidateRule"] = original
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 409, nil)
	input["healthCheckId"] = "unrelated"
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 400, nil)
	delete(input, "healthCheckId")

	rule.Name = "Unrelated saved Deny"
	var other health.NetworkRule
	adminCall(t, f, "POST", networkAPI, rule, 201, &other)
	original.Version = stored.Version
	input["candidateRule"] = original
	result = health.NetworkDecision{}
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 200, &result)
	if !result.Hypothetical || result.DraftMatched || result.StaticOutcome != "ExplicitDeny" ||
		result.MatchedRuleID != other.ID || result.Version == before.PolicyVersion {
		t.Fatalf("draft ignored the current policy revision or unrelated denial: %+v", result)
	}
	activeRevision := result.Version

	repo := auth.NewRepository(f.db)
	evaluator, err := repo.CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{
		Name: "static evaluator", Scopes: []auth.Scope{"security.policies.evaluate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.token = evaluator.Secret
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 403, nil)
	delete(input, "replaceRuleId")
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 403, nil)
	delete(input, "candidateRule")
	result = health.NetworkDecision{}
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 200, &result)
	if result.Hypothetical || result.StaticOutcome != "ExplicitDeny" || result.Version != activeRevision {
		t.Fatalf("unexpected persisted result: %+v", result)
	}
	f.token = ""
	adminCall(t, f, "POST", networkAPI+"/evaluate", input, 401, nil)
}
