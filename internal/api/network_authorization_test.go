package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
)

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
