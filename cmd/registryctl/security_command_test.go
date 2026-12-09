package main

import (
	"encoding/json"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/api"
	"github.com/company/service-registry/internal/auth"
	appconfig "github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecurityCLIAPIConformance(t *testing.T) {
	data, err := os.ReadFile("../../tests/fixtures/network-policy-conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []json.RawMessage
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	previous := cliConfig
	defer func() { cliConfig = previous }()
	for _, raw := range cases {
		var name struct{ Name string }
		json.Unmarshal(raw, &name)
		t.Run(name.Name, func(t *testing.T) {
			db, err := storage.NewDatabase(t.Context(), ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.GetDB().SetMaxOpenConns(1)
			if err = storage.RunMigrations(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			env, err := storage.NewEnvironmentRepository(db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "fixture", Name: "Fixture"})
			if err != nil {
				t.Fatal(err)
			}
			svc, err := storage.NewServiceRepository(db).Create(t.Context(), &v1.CreateServiceRequest{Name: "Fixture"})
			if err != nil {
				t.Fatal(err)
			}
			raw = json.RawMessage(strings.ReplaceAll(strings.ReplaceAll(string(raw), "{{service}}", svc.Id), "{{environment}}", env.Id))
			var v struct {
				DNSNames                      []string
				Name                          string
				Context                       health.ConnectionScope
				Rules                         []health.NetworkRule
				Authorization                 health.NetworkAuthorization
				Ceiling                       []string
				DefaultAction, Static, Reason string
			}
			if err = json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			user, err := auth.NewRepository(db).CreateUser(t.Context(), auth.CreateUserInput{Username: "fixture", Password: "fixture-only-password", Role: auth.RoleAdministrator})
			if err != nil {
				t.Fatal(err)
			}
			key, err := auth.NewRepository(db).CreateToken(t.Context(), auth.CreateTokenInput{UserID: user.ID, Name: "fixture", Scopes: []auth.Scope{auth.ScopeAdmin}})
			if err != nil {
				t.Fatal(err)
			}
			enabled := v.Ceiling != nil
			cfg := &appconfig.Config{Health: appconfig.HealthConfig{AllowedDNSNames: v.DNSNames}, Auth: appconfig.AuthConfig{Enabled: true}, NetworkSecurity: appconfig.NetworkSecurityConfig{ManagementMode: health.PolicyOnly, DeploymentCeiling: &appconfig.NetworkCeilingConfig{Enabled: &enabled, AllowedNetworks: v.Ceiling}}}
			mux := http.NewServeMux()
			api.RegisterRoutesWithConfig(mux, db, cfg)
			server := httptest.NewServer(mux)
			defer server.Close()
			t.Setenv("ALAUDA_TOKEN", key.Secret)
			t.Setenv("ALAUDA_URL", server.URL)
			cliConfig = defaultCLIConfig()
			cliConfig.ServerURL = server.URL
			const base = "/api/v1/security/network-policies"
			call := func(method, path string, in, out any) {
				t.Helper()
				var body *strings.Reader
				if in == nil {
					body = strings.NewReader("")
				} else {
					data, _ := json.Marshal(in)
					body = strings.NewReader(string(data))
				}
				if err := doJSON(method, base+path, body, out); err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
			}
			for _, rule := range v.Rules {
				call("POST", "", rule, nil)
			}
			var direct health.NetworkDecision
			call("POST", "/evaluate", v.Context, &direct)
			file := filepath.Join(t.TempDir(), "connection.json")
			body, _ := json.Marshal(v.Context)
			if err = os.WriteFile(file, body, 0600); err != nil {
				t.Fatal(err)
			}
			cliConfig = defaultCLIConfig()
			output, err := captureCLI(t, "security", "network-policies", "evaluate", "--file", file, "--server", server.URL, "--config", "", "--output", "json")
			if err != nil {
				t.Fatal(err)
			}
			var result health.NetworkDecision
			if err = json.Unmarshal([]byte(output), &result); err != nil {
				t.Fatal(err)
			}
			if result.DiagnosticPolicy != direct.DiagnosticPolicy || result.Decision != v.Static || result.ReasonCode != v.Reason || result.Phase != "Static" || result.Connectivity != "NotTested" || result.Resolution != direct.Resolution || strings.Contains(output, key.Secret) {
				t.Fatalf("CLI/API mismatch: %+v / %+v", result, direct)
			}
			if _, parseErr := netip.ParseAddr(v.Context.Host); parseErr == nil && health.SupportsDestinationValidation(v.Context) {
				validation := struct {
					health.ConnectionScope
					Mode string `json:"mode"`
				}{v.Context, health.DestinationValidationMode}
				body, _ = json.Marshal(validation)
				if err = os.WriteFile(file, body, 0600); err != nil {
					t.Fatal(err)
				}
				output, err = captureCLI(t, "security", "network-policies", "evaluate", "--file", file, "--server", server.URL, "--config", "", "--output", "json")
				var validated health.NetworkDecision
				if err != nil || json.Unmarshal([]byte(output), &validated) != nil || validated.Mode != health.DestinationValidationMode ||
					validated.DNSStatus != "Not applicable" || validated.Connectivity != "NotTested" || validated.Decision != direct.Decision || strings.Contains(output, key.Secret) {
					t.Fatal("CLI did not return the server's address validation", validated, err)
				}
			}
			cliConfig = defaultCLIConfig()
			_, err = captureCLI(t, "security", "network-policies", "evaluate", "--file", file, "--server", server.URL, "--config", "", "--token", "invalid-fixture-token")
			if exitCode(err) != 3 {
				t.Fatal("CLI bypassed authentication", err)
			}
		})
	}
}

func TestSecurityCLIRuleLifecycleWithoutJustification(t *testing.T) {
	previous := cliConfig
	defer func() { cliConfig = previous }()
	db, err := storage.NewDatabase(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.GetDB().SetMaxOpenConns(1)
	if err = storage.RunMigrations(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	user, err := auth.NewRepository(db).CreateUser(t.Context(), auth.CreateUserInput{Username: "admin", Password: "fixture-only-password", Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.NewRepository(db).CreateToken(t.Context(), auth.CreateTokenInput{UserID: user.ID, Name: "fixture", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALAUDA_TOKEN", key.Secret)
	mux := http.NewServeMux()
	api.RegisterRoutesWithConfig(mux, db, &appconfig.Config{Auth: appconfig.AuthConfig{Enabled: true}})
	server := httptest.NewServer(mux)
	defer server.Close()
	file := filepath.Join(t.TempDir(), "rule.json")
	rule := health.NetworkRule{Name: "Reviewed CLI rule", Action: "Allow", DestinationType: "Hostname", Destination: "creative-sunfish-19514.upstash.io", Ports: "6379", Protocol: "redis", EnvironmentID: "*", ServiceID: "*", Source: "Core", Enabled: true}
	run := func(operation string, input any, id string) string {
		t.Helper()
		data, _ := json.Marshal(input)
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		args := []string{"security", "network-policies", operation}
		if id != "" {
			args = append(args, id)
		}
		if operation != "show" {
			args = append(args, "--file", file)
		}
		args = append(args, "--server", server.URL, "--config", "", "--output", "json")
		cliConfig = defaultCLIConfig()
		output, err := captureCLI(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output, key.Secret) {
			t.Fatal("credential in output")
		}
		return output
	}
	if err = json.Unmarshal([]byte(run("create", rule, "")), &rule); err != nil {
		t.Fatal(err)
	}
	var shown health.NetworkRule
	if err = json.Unmarshal([]byte(run("show", nil, rule.ID)), &shown); err != nil || shown.ID != rule.ID {
		t.Fatal("show mismatch", err)
	}
	scope := health.ConnectionScope{DiagnosticTarget: health.DiagnosticTarget{Host: rule.Destination, Port: 6379, Protocol: "redis"}, EnvironmentID: rule.EnvironmentID, ServiceID: rule.ServiceID, Source: "Core"}
	evaluate := func(reason string) {
		t.Helper()
		var decision health.NetworkDecision
		if err := json.Unmarshal([]byte(run("evaluate", scope, "")), &decision); err != nil || decision.ReasonCode != reason || decision.Connectivity != "NotTested" {
			t.Fatalf("CLI evaluation: %+v %v", decision, err)
		}
	}
	evaluate("ResolutionRequired")
	env, err := storage.NewEnvironmentRepository(db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "evaluation", Name: "Evaluation"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := storage.NewServiceRepository(db).Create(t.Context(), &v1.CreateServiceRequest{Name: "Redis"})
	if err != nil {
		t.Fatal(err)
	}
	candidate := rule
	candidate.Action = "Deny"
	draft := struct {
		health.ConnectionScope
		Candidate health.NetworkRule `json:"candidateRule"`
		ReplaceID string             `json:"replaceRuleId"`
	}{scope, candidate, rule.ID}
	draft.EnvironmentID, draft.ServiceID = env.Id, svc.Id
	var proposed health.NetworkDecision
	if err = json.Unmarshal([]byte(run("evaluate", draft, "")), &proposed); err != nil ||
		!proposed.Hypothetical || !proposed.DraftMatched || proposed.MatchedRuleID != rule.ID ||
		proposed.StaticOutcome != "ExplicitDeny" || proposed.Connectivity != "NotTested" {
		t.Fatalf("CLI draft evaluation: %+v %v", proposed, err)
	}
	evaluate("ResolutionRequired")
	rule.Enabled = false
	if err = json.Unmarshal([]byte(run("update", rule, rule.ID)), &rule); err != nil || rule.Enabled {
		t.Fatal("disable failed", err)
	}
	evaluate("NoMatchingAllowRule")
	rule.Enabled = true
	if err = json.Unmarshal([]byte(run("update", rule, rule.ID)), &rule); err != nil || !rule.Enabled {
		t.Fatal("enable failed", err)
	}
	evaluate("ResolutionRequired")
	run("delete", map[string]any{"version": rule.Version}, rule.ID)
	evaluate("NoMatchingAllowRule")
	var count int
	if err = db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE resource_id=? AND actor=?", rule.ID, "admin").Scan(&count); err != nil || count != 4 {
		t.Fatal("missing lifecycle audits", count, err)
	}
	_, err = db.NetworkPolicy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"configuration", "list", "blocked"} {
		cliConfig = defaultCLIConfig()
		output, err := captureCLI(t, "security", "network-policies", op, "--server", server.URL, "--config", "", "--output", "json")
		if err != nil || !json.Valid([]byte(output)) || strings.Contains(output, key.Secret) {
			t.Fatal(op, err)
		}
	}
	t.Setenv("ALAUDA_TOKEN", "invalid-fixture-token")
	cliConfig = defaultCLIConfig()
	_, err = captureCLI(t, "security", "network-policies", "create", "--file", file, "--server", server.URL, "--config", "")
	if exitCode(err) != 3 {
		t.Fatal("unauthenticated mutation admitted", err)
	}
}
