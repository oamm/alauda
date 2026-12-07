package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
)

func TestAdministrativePolicyREST(t *testing.T) {
	f := newPublicFixture(t)
	// An explicit deployment ceiling exercises authorization by the managed rule.
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{AllowedNetworks: []string{"192.168.0.109/32"}, AllowedNetworksAsBoundary: true}})
	ctx := context.Background()
	if err := f.db.InitializeRetention(ctx, 24); err != nil {
		t.Fatal(err)
	}
	build := func() health.NetworkRule {
		return health.NetworkRule{
			Name: "PostgreSQL development", Action: "Allow", DestinationType: "IP", Destination: "192.168.0.109",
			Ports: "5432", Protocol: "postgres", EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core",
			Enabled: true, Justification: "Verify the database handshake from Core",
		}
	}
	request := func(code int, method, path string, value any) *httptest.ResponseRecorder {
		t.Helper()
		raw := ""
		if value != nil {
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(data)
		}
		r := f.request(method, path, raw)
		if r.Code != code {
			t.Fatalf("%s %s status=%d body=%s", method, path, r.Code, r.Body)
		}
		return r
	}
	scope := health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: "192.168.0.109", Port: 5432, Protocol: "postgres"},
		EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core"}
	r := request(200, "POST", networkAPI+"/evaluate", scope)
	if !strings.Contains(r.Body.String(), "NoMatchingAllowRule") {
		t.Fatal(r.Body)
	}
	r = request(201, "POST", networkAPI, build())
	var rule health.NetworkRule
	if err := json.Unmarshal(r.Body.Bytes(), &rule); err != nil {
		t.Fatal(err)
	}
	r = request(200, "POST", networkAPI+"/evaluate", scope)
	if !strings.Contains(r.Body.String(), `"decision":"Allowed"`) || !strings.Contains(r.Body.String(), "NotTested") {
		t.Fatal(r.Body)
	}
	scope.Port++
	r = request(200, "POST", networkAPI+"/evaluate", scope)
	if !strings.Contains(r.Body.String(), `"decision":"Denied"`) {
		t.Fatal(r.Body)
	}
	stale := rule
	rule.Enabled = false
	request(200, "PUT", networkAPI+"/"+rule.ID, rule)
	request(409, "PUT", networkAPI+"/"+rule.ID, stale)
	request(200, "GET", "/api/v1/security/audit?resourceType=network_policy&pageSize=1", nil)
	request(200, "GET", "/api/v1/security/blocked-destinations", nil)
	request(200, "GET", settingsAPI+"/retention", nil)
	r = request(200, "POST", settingsAPI+"/retention/preview", map[string]any{"datasetKey": "health-executions", "retentionHours": 24, "version": 1})
	if !strings.Contains(r.Body.String(), "eligibleRecords") {
		t.Fatal(r.Body)
	}
	request(409, "POST", maintenanceAPI+"/cleanup", map[string]any{
		"datasets":        []map[string]any{{"datasetKey": "health-executions", "version": 1}},
		"scheduleVersion": 1, "confirmed": true, "reason": "Must remain disabled",
	})
	repo := auth.NewRepository(f.db)
	read, err := repo.CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "reader", Scopes: []auth.Scope{"security.policies.read", "maintenance.read"}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = read.Secret
	request(200, "GET", networkAPI, nil)
	request(403, "POST", networkAPI, build())
	request(403, "POST", networkAPI+"/evaluate", scope)
	request(403, "POST", maintenanceAPI+"/cleanup", map[string]any{})
	request(200, "GET", maintenanceAPI+"/status", nil)
	scoped, err := repo.CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "scoped", Scopes: []auth.Scope{"security.policies.read"}, EnvironmentIDs: []string{f.environmentID}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = scoped.Secret
	request(403, "GET", networkAPI, nil)
}

func TestNetworkDefaultRequiresAdminConfirmationAndPersists(t *testing.T) {
	f := newPublicFixture(t)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{
		AllowedNetworks: []string{"192.0.2.0/24"}, AllowedNetworksAsBoundary: true}}
	start := func() {
		f.mux = http.NewServeMux()
		RegisterRoutesWithConfig(f.mux, f.db, cfg)
	}
	start()
	path := networkAPI + "/configuration"
	var state networkConfigurationView
	adminCall(t, f, "GET", path, nil, 200, &state)
	if state.DefaultAction != "Deny" || !state.CanConfigure || len(state.DeploymentBoundary.Networks) != 1 {
		t.Fatalf("unexpected default or network limits: %+v", state)
	}
	input := networkDefaultInput{Action: "Allow", Version: state.PolicyVersion}
	adminCall(t, f, "PUT", path, input, 400, nil)
	input.Confirmed = true
	adminToken := f.token
	operator, err := auth.NewRepository(f.db).CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{
		Name: "network-rule-operator", Scopes: []auth.Scope{"security.policies.read", "security.policies.update"}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = operator.Secret
	var readOnly networkConfigurationView
	adminCall(t, f, "GET", path, nil, 200, &readOnly)
	if readOnly.CanConfigure {
		t.Fatal("rule management granted control over default policy")
	}
	adminCall(t, f, "PUT", path, input, 403, nil)
	f.token = adminToken
	adminCall(t, f, "PUT", path, input, 200, &state)
	if state.DefaultAction != "Allow" || state.PolicyVersion == input.Version {
		t.Fatal("saved default did not advance the revision")
	}
	adminCall(t, f, "PUT", path, input, 409, nil)
	start()
	var decision health.NetworkDecision
	scope := health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: "192.0.2.10", Port: 443, Protocol: "https"}, EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core"}
	adminCall(t, f, "POST", networkAPI+"/evaluate", scope, 200, &decision)
	if decision.ReasonCode != "DefaultAllow" || len(decision.Trace) == 0 {
		t.Fatalf("persisted default was not applied: %+v", decision)
	}
	var events int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE resource_id='default' AND action='default.update'").Scan(&events); err != nil || events != 1 {
		t.Fatalf("expected one successful policy change audit, got %d, %v", events, err)
	}
}

func TestPostgresHealthPolicyEndToEnd(t *testing.T) {
	dsn := os.Getenv("ALAUDA_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("ALAUDA_TEST_POSTGRES_URL is not set")
	}
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid PostgreSQL fixture URL")
	}
	ip, err := netip.ParseAddr(address.Hostname())
	if err != nil || !ip.IsLoopback() {
		t.Skip("The live health probe requires an isolated loopback PostgreSQL fixture")
	}
	port, err := strconv.Atoi(address.Port())
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("invalid PostgreSQL fixture port")
	}

	f := newPublicFixture(t)
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, &config.Config{
		Auth:   config.AuthConfig{Enabled: true},
		Health: config.HealthConfig{AllowedNetworks: []string{netip.PrefixFrom(ip, ip.BitLen()).String()}, AllowedNetworksAsBoundary: true, AllowedPorts: []int{port}},
	})
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(
		`{"environment":"stg","instance":{"name":"policy-contract","address":%q},"endpoints":[{"name":"postgres","kind":"postgres","port":%d}]}`,
		ip.String(), port)))
	input := fmt.Sprintf(`{"instanceId":%q,"endpointId":%q,"type":"postgres","timeoutSeconds":4}`, reg.Instance.ID, reg.Endpoints[0].ID)
	check := func() health.Diagnostic {
		t.Helper()
		res := f.request("POST", "/api/v1/health/test/run", input)
		var body struct{ Diagnostics health.Diagnostic }
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != 200 {
			t.Fatalf("health preview: %d %s", res.Code, res.Body.String())
		}
		return body.Diagnostics
	}
	blocked := check()
	if blocked.Policy == nil || blocked.Policy.ReasonCode != "NoMatchingAllowRule" || blocked.NetworkReachability != "NotVerified" {
		t.Fatalf("before authorization: %+v", blocked)
	}
	raw, err := json.Marshal(health.NetworkRule{Name: "Fixture PostgreSQL", Action: "Allow", DestinationType: "IP", Destination: ip.String(), Ports: strconv.Itoa(port),
		Protocol: "postgres", EnvironmentID: f.environmentID, ServiceID: f.serviceID, Source: "Core", Enabled: true, Justification: "Verify scoped PostgreSQL authorization"})
	if err != nil {
		t.Fatal(err)
	}
	res := f.request("POST", networkAPI, string(raw))
	if res.Code != 201 {
		t.Fatalf("create rule: %d %s", res.Code, res.Body.String())
	}
	var rule health.NetworkRule
	if err = json.Unmarshal(res.Body.Bytes(), &rule); err != nil {
		t.Fatal(err)
	}
	allowed := check()
	if allowed.Policy == nil || allowed.Policy.MatchedRuleID != rule.ID || allowed.NetworkReachability != "Reachable" || allowed.VerificationLevel != "Protocol" || allowed.ExecutionStatus != "Passed" {
		t.Fatalf("actual PostgreSQL response: %+v", allowed)
	}
	res = f.request("DELETE", networkAPI+"/"+rule.ID, fmt.Sprintf(`{"version":%d,"justification":"Remove the fixture authorization"}`, rule.Version))
	if res.Code != 200 {
		t.Fatalf("delete rule: %d %s", res.Code, res.Body.String())
	}
	blocked = check()
	if blocked.Policy == nil || blocked.Policy.ReasonCode != "NoMatchingAllowRule" || blocked.NetworkReachability != "NotVerified" {
		t.Fatalf("after revocation: %+v", blocked)
	}
}
