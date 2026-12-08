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
			cfg := &appconfig.Config{Health: appconfig.HealthConfig{AllowedDNSNames: v.DNSNames}, Auth: appconfig.AuthConfig{Enabled: true}, NetworkSecurity: appconfig.NetworkSecurityConfig{ManagementMode: health.RuntimeManaged, DeploymentCeiling: &appconfig.NetworkCeilingConfig{Enabled: &enabled, AllowedNetworks: v.Ceiling}}}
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
			var conf struct {
				Version string `json:"policyVersion"`
			}
			call("GET", "/configuration", nil, &conf)
			for i := range v.Authorization.Networks {
				v.Authorization.Networks[i].ID = ""
			}
			call("PUT", "/allowed-networks", map[string]any{"policyVersion": conf.Version, "networks": v.Authorization.Networks, "allowPublicHostnames": v.Authorization.AllowPublicHostnames, "confirmed": true}, nil)
			for _, rule := range v.Rules {
				call("POST", "", rule, nil)
			}
			if v.DefaultAction != "" {
				call("GET", "/configuration", nil, &conf)
				call("PUT", "/configuration", map[string]any{"policyVersion": conf.Version, "defaultAction": v.DefaultAction, "confirmed": true}, nil)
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
			cliConfig = defaultCLIConfig()
			_, err = captureCLI(t, "security", "network-policies", "evaluate", "--file", file, "--server", server.URL, "--config", "", "--token", "invalid-fixture-token")
			if exitCode(err) != 3 {
				t.Fatal("CLI bypassed authentication", err)
			}
		})
	}
}
