package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/company/service-registry/internal/health"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/secrets"
)

func TestDeploymentProfileCatalogueSeparatesAvailabilityFromConfiguration(t *testing.T) {
	f := newPublicFixture(t)
	var logs bytes.Buffer
	previousLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLog) })
	ready := secrets.Profile{
		ID: "ready", Name: "Lab", Type: "Infisical", Method: "UniversalAuth",
		Endpoint: "https://us.infisical.com", ClientIDEnv: "ALAUDA_INFISICAL_READY_ID",
		ClientSecretEnv: "ALAUDA_INFISICAL_READY_SECRET", Projects: []string{"project"},
		Environments: []string{f.environmentID}, ProviderEnvironments: []string{"dev"},
		Paths: []string{"/monitoring"},
	}
	t.Setenv(ready.ClientIDEnv, "client-value-canary")
	t.Setenv(ready.ClientSecretEnv, "secret-value-canary")
	disabled := ready
	disabled.ID, disabled.Disabled = "disabled", true
	missing := ready
	missing.ID, missing.ClientIDEnv = "missing", "ALAUDA_INFISICAL_MISSING_ID"
	t.Setenv(missing.ClientIDEnv, "")
	invalid := ready
	invalid.ID, invalid.Endpoint = "invalid", "https://embedded-canary@inventory.example"
	duplicate := ready
	duplicate.ID = "duplicate"
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.DevMode = true

	for _, tc := range []struct {
		name                    string
		enabled                 bool
		declared                []secrets.Profile
		status                  string
		wantUsable, wantCatalog int
	}{
		{"empty", true, nil, "Not configured", 0, 0},
		{"disabled switch", false, []secrets.Profile{ready}, "Disabled", 0, 1},
		{"missing environment credential", true, []secrets.Profile{missing}, "Unavailable", 0, 1},
		{"duplicate IDs", true, []secrets.Profile{duplicate, duplicate}, "Invalid configuration", 0, 2},
		{"mixed", true, []secrets.Profile{ready, disabled, invalid, missing}, "Configured", 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.SecretProviders.EnableDevelopmentResolution = tc.enabled
			cfg.SecretProviders.AuthenticationProfiles = tc.declared
			f.mux = http.NewServeMux()
			RegisterRoutesWithConfig(f.mux, f.db, cfg)
			w := f.request("GET", providersPath+"/profiles", "")
			var data struct {
				Items, Profiles      []deploymentProfile
				Status               string
				ProviderCapabilities map[string]secrets.Capabilities
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil {
				t.Fatalf("profile endpoint status: %d", w.Code)
			}
			if data.Items == nil || data.Profiles == nil || data.Status != tc.status ||
				len(data.Items) != tc.wantUsable || len(data.Profiles) != tc.wantCatalog ||
				len(data.ProviderCapabilities) != tc.wantUsable {
				t.Fatalf("unexpected catalog: %+v", data)
			}
			if strings.Contains(w.Body.String(), "canary") || strings.Contains(w.Body.String(), "ALAUDA_INFISICAL") {
				t.Fatal("credential material or deployment variable names leaked")
			}
			if tc.wantUsable > 0 {
				item := data.Items[0]
				if !item.Usable || item.Endpoint != ready.Endpoint || len(item.Paths) != 1 || item.Paths[0] != "/monitoring" {
					t.Fatal("authorized scope is missing")
				}
			}
		})
	}
	if !strings.Contains(logs.String(), "InvalidOrDuplicateProfile") ||
		strings.Contains(logs.String(), "canary") || strings.Contains(logs.String(), "ALAUDA_INFISICAL") {
		t.Fatal("invalid profiles must be logged without configuration values")
	}
}

func TestProviderRegistrationChecksScopeAndNetworkWithoutConnecting(t *testing.T) {
	f := newPublicFixture(t)
	p := secrets.Profile{ID: "lab", Type: "Infisical", Method: "UniversalAuth",
		Endpoint: "https://192.0.2.12", ClientIDEnv: "ALAUDA_INFISICAL_RBAC_ID", ClientSecretEnv: "ALAUDA_INFISICAL_RBAC_SECRET",
		Projects: []string{"project"}, Environments: []string{f.environmentID},
		ProviderEnvironments: []string{"lab"}, Paths: []string{"/monitoring"}}
	t.Setenv(p.ClientIDEnv, "id-canary")
	t.Setenv(p.ClientSecretEnv, "secret-canary")
	base := secrets.Provider{Name: "Provider", Endpoint: p.Endpoint, Profile: p.ID, Project: "project",
		ProviderEnvironment: "lab", Path: "/monitoring", Source: "Core", Environment: f.environmentID, Enabled: true, Timeout: 2}
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.DevMode = true
	cfg.SecretProviders.EnableDevelopmentResolution = true
	cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{p}

	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	policy := fmt.Sprintf(`{"name":"Fixture provider","action":"Allow","destinationType":"IP","destination":"192.0.2.12","ports":"443","protocol":"secret-provider-https","environmentId":"%s","serviceId":"*","executionSource":"Core","enabled":true}`, f.environmentID)
	var grant health.NetworkRule
	if w := f.request(http.MethodPost, networkAPI, policy); w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &grant) != nil {
		t.Fatalf("fixture policy: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		name   string
		mutate func(*secrets.Provider)
		code   int
	}{
		{"unknown profile", func(p *secrets.Provider) { p.Profile = "other" }, 400},
		{"other project", func(p *secrets.Provider) { p.Project = "other" }, 400},
		{"other provider environment", func(p *secrets.Provider) { p.ProviderEnvironment = "other" }, 400},
		{"other local environment", func(p *secrets.Provider) { p.Environment = "other" }, 400},
		{"wrong path", func(p *secrets.Provider) { p.Path = "/monitoring-other" }, 400},
		{"manipulated origin", func(p *secrets.Provider) { p.Endpoint = "https://other.invalid" }, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := base
			tc.mutate(&request)
			raw, _ := json.Marshal(request)
			if w := f.request("POST", providersPath, string(raw)); w.Code != tc.code {
				t.Fatalf("registration status %d: %s", w.Code, w.Body.String())
			}
		})
	}
	raw, _ := json.Marshal(base)
	w := f.request("POST", providersPath, string(raw))
	var registered secrets.Provider
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &registered) != nil ||
		registered.ProviderEnvironment != "lab" {
		t.Fatalf("valid provider registration failed %d", w.Code)
	}

	cfg.SecretProviders.AuthenticationProfiles = nil
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	w = f.request("POST", providersPath+"/"+registered.ID+"/test", `{"revision":1}`)
	var result secrets.ConnectionTest
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
		result.Result != "AuthenticationProfileUnavailable" || len(result.Stages) != 7 ||
		result.Stages[6].Status != "Not executed" {
		t.Fatal("removed profile cannot be tested")
	}
	registered.Enabled = false
	registered.Endpoint = "https://tampered.invalid"
	raw, _ = json.Marshal(registered)
	w = f.request("PUT", providersPath+"/"+registered.ID, string(raw))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &registered) != nil ||
		registered.Enabled || registered.Endpoint != p.Endpoint {
		t.Fatal("cannot safely disable an orphaned provider")
	}
	obsolete, _ := json.Marshal(map[string]int64{"version": grant.Version})
	if w := f.request(http.MethodDelete, networkAPI+"/"+grant.ID, string(obsolete)); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{p}
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	raw, _ = json.Marshal(base)
	if w = f.request("POST", providersPath, string(raw)); w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized destination saved: %d", w.Code)
	}
	w = f.request("POST", providersPath+"/test", string(raw))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
		result.Result != "SecretBindingDenied" || result.Stages[1].Status != "Blocked" ||
		result.Stages[3].Status != "Not executed" || result.Stages[5].Status != "Not executed" {
		t.Fatalf("blocked connection diagnostics: %s", w.Body.String())
	}
}
