package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
)

func TestRuntimeNetworksThroughHTTP(t *testing.T) {
	f := newPublicFixture(t)
	disabled := false
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{AllowedNetworks: []string{"192.168.0.109/32"}}, NetworkSecurity: config.NetworkSecurityConfig{ManagementMode: health.RuntimeManaged, DeploymentCeiling: &config.NetworkCeilingConfig{Enabled: &disabled}}}
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	listener := httptest.NewTLSServer(f.mux)
	defer listener.Close()
	call := func(method, path, token string, in, out any, want int) {
		t.Helper()
		raw, _ := json.Marshal(in)
		r, err := http.NewRequestWithContext(t.Context(), method, listener.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := listener.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, response.StatusCode, want, data)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var view networkConfigurationView
	read := func() { call("GET", networkAPI+"/configuration", f.token, nil, &view, 200) }
	read()
	if !view.CanManageNetworks || view.ManagementMode != health.RuntimeManaged || len(view.NetworkAuthorization.Networks) != 1 || view.NetworkAuthorization.AllowPublicHostnames {
		t.Fatalf("migration configuration: %+v", view)
	}
	input := func(public, confirmed bool) networkAuthorizationInput {
		return networkAuthorizationInput{PolicyVersion: view.PolicyVersion, Networks: view.NetworkAuthorization.Networks, AllowPublicHostnames: public, Confirmed: confirmed}
	}
	call("PUT", networkAPI+"/allowed-networks", "", input(true, true), nil, 401)
	repo := auth.NewRepository(f.db)
	u, err := repo.CreateUser(t.Context(), auth.CreateUserInput{Username: "limited-network-admin", Password: "isolated-fixture-password", Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
	limited, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: u.ID, Name: "limited", Scopes: []auth.Scope{"security.policies.read", "security.policies.update"}})
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", networkAPI+"/allowed-networks", limited.Secret, input(true, true), nil, 403)
	scoped, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: u.ID, Name: "scoped", Scopes: []auth.Scope{auth.ScopeAdmin}, EnvironmentIDs: []string{f.environmentID}})
	if err != nil {
		t.Fatal(err)
	}
	call("PUT", networkAPI+"/allowed-networks", scoped.Secret, input(true, true), nil, 403)
	initialVersion := view.PolicyVersion
	call("PUT", networkAPI+"/allowed-networks", f.token, input(true, false), nil, 400)
	read()
	if view.PolicyVersion != initialVersion {
		t.Fatal("unconfirmed expansion persisted")
	}
	var rule health.NetworkRule
	call("POST", networkAPI, f.token, health.NetworkRule{Name: "Infisical", Justification: "Isolated HTTP runtime networking fixture", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: health.All, ServiceID: health.All, Source: "Core", Enabled: true}, &rule, 201)
	read()
	stale := input(true, true)
	call("PUT", networkAPI+"/allowed-networks", f.token, stale, &view, 200)
	call("PUT", networkAPI+"/allowed-networks", f.token, stale, nil, 409)
	if !view.NetworkAuthorization.AllowPublicHostnames {
		t.Fatal("public eligibility not persisted")
	}
	scope := health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: rule.Destination, Port: 443, Protocol: rule.Protocol}, EnvironmentID: health.All, Source: "Core"}
	var decision health.NetworkDecision
	call("POST", networkAPI+"/evaluate", f.token, scope, &decision, 200)
	if decision.Decision != "Indeterminate" || decision.CandidateRuleID != rule.ID || decision.Connectivity != "NotTested" {
		t.Fatalf("static candidate: %+v", decision)
	}
	invalid := input(false, false)
	invalid.Networks = []health.ManagedNetwork{{Network: "not-a-network", Enabled: true}}
	call("PUT", networkAPI+"/allowed-networks", f.token, invalid, nil, 400)
	call("PUT", networkAPI+"/allowed-networks", f.token, map[string]any{"policyVersion": view.PolicyVersion, "allowPublicHostnames": true}, nil, 400)
	clear := input(false, false)
	clear.Networks = []health.ManagedNetwork{}
	call("PUT", networkAPI+"/allowed-networks", f.token, clear, &view, 200)
	call("POST", networkAPI+"/evaluate", f.token, scope, &decision, 200)
	if decision.ReasonCode != "PublicHostnameAuthorizationDisabled" {
		t.Fatal("revoked public eligibility retained authorization", decision)
	}
	// Re-registering consumers (as on restart) must not re-import bootstrap CIDRs.
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	restarted := httptest.NewTLSServer(f.mux)
	defer restarted.Close()
	listener.Close()
	listener = restarted
	version := view.PolicyVersion
	read()
	if view.PolicyVersion != version || len(view.NetworkAuthorization.Networks) != 0 {
		t.Fatal("restart restored removed networks")
	}
	call("PUT", networkAPI+"/allowed-networks", f.token, input(true, true), &view, 200)
	deny := rule
	deny.ID = ""
	deny.Name = "Infisical deny"
	deny.Action = "Deny"
	deny.Protocol = "https"
	call("POST", networkAPI, f.token, deny, &deny, 201)
	call("POST", networkAPI+"/evaluate", f.token, scope, &decision, 200)
	if decision.ReasonCode != "ExplicitDenyRule" || decision.MatchedRuleID != deny.ID {
		t.Fatalf("Deny did not win: %+v", decision)
	}
	// Unavailable persisted configuration cannot be read as unrestricted or mutated.
	var recorded string
	if err := f.db.QueryRow(t.Context(), "SELECT authorization_document FROM network_policy_revision WHERE id=1").Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(t.Context(), "UPDATE network_policy_revision SET authorization_document=? WHERE id=1", "{malformed"); err != nil {
		t.Fatal(err)
	}
	call("GET", networkAPI+"/configuration", f.token, nil, nil, 503)
	call("PUT", networkAPI+"/allowed-networks", f.token, input(true, true), nil, 503)
	if _, err := f.db.Exec(t.Context(), "UPDATE network_policy_revision SET authorization_document=? WHERE id=1", recorded); err != nil {
		t.Fatal(err)
	}
	// Global runtime management does not become editable in deployment mode.
	cfg.NetworkSecurity.ManagementMode = health.DeploymentManaged
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	deployment := httptest.NewTLSServer(f.mux)
	defer deployment.Close()
	listener = deployment
	call("PUT", networkAPI+"/allowed-networks", f.token, input(true, true), nil, 409)
}
