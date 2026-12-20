package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func TestMachineRegistryWriterRequiresDeployedServiceAndEnvironmentBinding(t *testing.T) {
	f := newPublicFixture(t)
	key, err := auth.NewRepository(f.db).CreateApplicationKey(context.Background(), auth.CreateApplicationKeyInput{Name: "writer", Scopes: []auth.Scope{auth.ScopeRegistryWrite}, EnvironmentIDs: []string{f.environmentID}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = key.Secret
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	for _, tc := range []struct {
		svc, env string
		allowed  bool
	}{{"other", f.environmentID, false}, {f.serviceID, "other", false}, {f.serviceID, f.environmentID, true}} {
		cfg.Auth.RegistryWriters = []config.RegistryWriter{{ApplicationKeyID: key.Key.ID, ServiceID: tc.svc, EnvironmentID: tc.env}}
		f.mux = http.NewServeMux()
		RegisterRoutesWithConfig(f.mux, f.db, cfg)
		w := f.request("POST", registerRoute, initialRegistration)
		if tc.allowed {
			requireRegistration(t, w)
		} else if w.Code != 403 {
			t.Fatalf("write outside grant returned %d", w.Code)
		}
	}
	var entries int
	if err := f.db.QueryRow(context.Background(), "SELECT COUNT(*) FROM audit_logs WHERE actor_id=? AND action='registry.registration' AND status='success'", key.Key.ID).Scan(&entries); err != nil || entries != 1 {
		t.Fatalf("writer change evidence %d, %v", entries, err)
	}
	if w := f.request("POST", "/registry.v1.EndpointService/UpdateEndpoint", `{}`); w.Code != 403 {
		t.Fatal("machine admitted to an unbound registry mutation", w.Code)
	}
	if w := f.request("POST", registerRoute, strings.Replace(initialRegistration, `"address"`, `"primary":true,"address"`, 1)); w.Code != 403 {
		t.Fatal("runtime writer changed the primary designation", w.Code)
	}
}

func TestProductionRegistersNoSecretAdapters(t *testing.T) {
	f := newPublicFixture(t)
	p := secrets.Profile{ID: "fixture-profile", Type: "Infisical", Method: "UniversalAuth", Endpoint: "https://infisical.example", ClientIDEnv: "ALAUDA_INFISICAL_FIXTURE_ID", ClientSecretEnv: "ALAUDA_INFISICAL_FIXTURE_SECRET"}
	t.Setenv(p.ClientIDEnv, "test-client")
	t.Setenv(p.ClientSecretEnv, "test-secret")
	if !p.Valid() {
		t.Fatal("invalid test profile")
	}
	for _, tc := range []struct{ dev, enabled, want bool }{{false, false, false}, {false, true, false}, {true, false, false}, {true, true, true}} {
		cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
		cfg.Server.DevMode = tc.dev
		cfg.SecretProviders.EnableDevelopmentResolution = tc.enabled
		cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{p}
		f.mux = http.NewServeMux()
		RegisterRoutesWithConfig(f.mux, f.db, cfg)
		w := f.request("GET", providersPath+"/profiles", "")
		var response struct{ Items, Profiles []deploymentProfile }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || (len(response.Items) == 1) != tc.want || len(response.Profiles) != 1 || response.Profiles[0].Usable != tc.want {
			t.Fatalf("mode %v result %d %s", tc, w.Code, w.Body)
		}
		req := httptest.NewRequest("GET", "/api/v1/services", nil)
		w = httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatal("anonymous access", w.Code)
		}
	}
}

func TestEndpointRevisionProtectsConcurrentUpdate(t *testing.T) {
	f := newPublicFixture(t)
	reg := requireRegistration(t, f.request("POST", registerRoute, initialRegistration))
	repo := storage.NewEndpointRepository(f.db)
	item, revision, err := repo.GetWithRevision(context.Background(), reg.Endpoints[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	change := &v1.UpdateEndpointRequest{Id: item.Id, Name: new(item.Name), Port: 8555, Enabled: new(true)}
	tag := "\"" + revision + "\""
	if _, err = repo.UpdateIfMatch(context.Background(), change, tag); err != nil {
		t.Fatal(err)
	}
	change.Port = 8999
	if _, err = repo.UpdateIfMatch(context.Background(), change, tag); err != storage.ErrAdminConflict {
		t.Fatal("obsolete revision", err)
	}
	current, err := repo.Get(context.Background(), item.Id)
	if err != nil || current.Port != 8555 {
		t.Fatal("stale update modified endpoint")
	}
}
