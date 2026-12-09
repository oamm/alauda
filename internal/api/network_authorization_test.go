package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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
