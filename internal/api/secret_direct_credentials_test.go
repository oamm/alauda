package api

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func TestDirectProviderRequiresTrustedIngressAndPersistsOnlyCiphertext(t *testing.T) {
	f := newPublicFixture(t)
	inf := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input secrets.Credentials
		if r.URL.Path != "/api/v1/auth/universal-auth/login" || json.NewDecoder(r.Body).Decode(&input) != nil || input.ClientSecret == "test-rejected-secret" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"accessToken":"test-provider-session","expiresIn":600,"tokenType":"Bearer"}`))
	}))
	defer inf.Close()
	profile := secrets.Profile{Direct: true, ID: "fixture", Type: "Infisical", Method: "UniversalAuth",
		Endpoint: inf.URL, Projects: []string{"project"}, Environments: []string{f.environmentID},
		ProviderEnvironments: []string{"lab"}, Paths: []string{"/monitoring"}}
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.DevMode = true
	cfg.Server.TLSCert, cfg.Server.TLSKey = "fixture.crt", "fixture.key"
	cfg.SecretProviders.EnableDevelopmentResolution = true
	cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{profile}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{14}, 32))
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", key)
	restart := func() {
		f.mux = http.NewServeMux()
		roots := x509.NewCertPool()
		roots.AddCert(inf.Certificate())
		executor := health.NewPolicyExecutor(health.TargetPolicy{Provider: f.db, Networks: []string{"127.0.0.1/32"}, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly}, TrustedRoots: roots})
		RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil, executor)
	}
	restart()
	allowFixtureConnection(t, f, "secret-provider-https", strings.TrimPrefix(inf.URL, "https://127.0.0.1:"))
	const marker = "synthetic-client-secret-do-not-log"
	p := secrets.Provider{CredentialSource: "Direct", Method: profile.Method, Profile: profile.ID, Endpoint: profile.Endpoint,
		Name: "Direct fixture", Environment: f.environmentID, Project: "project", ProviderEnvironment: "lab", Path: "/monitoring",
		Source: "Core", Enabled: true, Timeout: 2}
	in := providerInput{Provider: p, Credentials: &secrets.Credentials{ClientID: "synthetic-id", ClientSecret: marker}}
	request := func(method, path string, value any, secure bool) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if value != nil {
			body, _ = json.Marshal(value)
		}
		origin := "http://core.example"
		if secure {
			origin = "https://core.example"
		}
		r := httptest.NewRequest(method, origin+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+f.token)
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), marker) || strings.Contains(w.Body.String(), "credentialEnvelope") {
			t.Fatal("credential leaked through response")
		}
		return w
	}
	require := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("status %d, expected %d: %s", w.Code, code, w.Body.String())
		}
	}
	require(request("POST", providersPath, in, false), 403)
	require(request("POST", providersPath+"/test", in, false), 403)
	require(request("PUT", credentialManagementPath, map[string]any{"allowRegistration": false, "revision": 1}, false), 403)
	modified := in
	modified.Endpoint = "https://unapproved.example"
	require(request("POST", providersPath, modified, true), 400)
	w := request("POST", providersPath, in, true)
	require(w, 200)
	var saved secrets.Provider
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || saved.ID == "" {
		t.Fatal("missing provider identity")
	}
	var document string
	if err := f.db.QueryRow(t.Context(), "SELECT document FROM secret_providers WHERE id=?", saved.ID).Scan(&document); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(document, marker) || strings.Contains(document, "synthetic-id") || !strings.Contains(document, "credentialEnvelope") {
		t.Fatal("provider document must store only encrypted custody material")
	}
	var auditLeaks int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE changes LIKE ?", "%"+marker+"%").Scan(&auditLeaks); err != nil || auditLeaks != 0 {
		t.Fatal("audit log contains credential input")
	}
	target := providersPath + "/" + saved.ID
	require(request("DELETE", target+"/credentials", map[string]any{"revision": saved.Revision, "confirmed": true}, true), 409)
	require(request("PUT", credentialManagementPath, map[string]any{"allowRegistration": false, "revision": 1}, true), 200)
	require(request("POST", providersPath+"/test", in, true), 403)
	require(request("POST", target+"/test", map[string]any{"revision": saved.Revision}, true), 200)
	require(request("PUT", credentialManagementPath, map[string]any{"allowRegistration": true, "revision": 2}, true), 200)
	restart()
	require(request("GET", providersPath, nil, true), 200)
	saved.Path += "/new"
	require(request("PUT", target, saved, true), 422)
	saved.Path = p.Path
	saved.Name = "Renamed after restart"
	w = request("PUT", target, saved, true)
	require(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	in.Provider = saved
	in.Credentials.ClientSecret = "test-rejected-secret"
	require(request("PUT", target, in, true), 422)
	if live, err := f.db.SecretProvider(t.Context(), saved.ID); err != nil || live.Revision != saved.Revision {
		t.Fatal("failed replacement changed the existing credentials")
	}
	in.Credentials.ClientSecret = "replacement-fixture-secret"
	w = request("PUT", target, in, true)
	require(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	var replacement string
	if err := f.db.QueryRow(t.Context(), "SELECT document FROM secret_providers WHERE id=?", saved.ID).Scan(&replacement); err != nil {
		t.Fatal(err)
	}
	if replacement == document || strings.Contains(replacement, in.Credentials.ClientSecret) {
		t.Fatal("replacement must store only ciphertext")
	}
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", "invalid")
	restart()
	require(request("POST", providersPath, p, true), 422)
	w = request("GET", providersPath+"/profiles", nil, true)
	require(w, 200)
	if !strings.Contains(w.Body.String(), "CustodyUnavailable") {
		t.Fatal("missing custody diagnostic")
	}
	saved.Enabled = false
	w = request("PUT", target, saved, true)
	require(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	w = request("DELETE", target+"/credentials", map[string]any{"revision": saved.Revision, "confirmed": true}, true)
	require(w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	require(request("DELETE", target, saved, true), 200)
}

func TestRuntimeProviderRegistrationWithoutProfiles(t *testing.T) {
	f := newPublicFixture(t)
	const original, replacement = "fixture-original-credential", "fixture-replacement-credential"
	var requests atomic.Int32
	var received atomic.Value
	inf := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var in secrets.Credentials
		if r.URL.Path != "/api/v1/auth/universal-auth/login" || json.NewDecoder(r.Body).Decode(&in) != nil ||
			in.ClientSecret != original && in.ClientSecret != replacement {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		received.Store(in.ClientSecret)
		w.Write([]byte(`{"accessToken":"fixture-universal-session","expiresIn":600,"tokenType":"Bearer"}`))
	}))
	defer inf.Close()
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Health.AllowedNetworks = []string{"127.0.0.1/32"}
	disabledCeiling := false
	cfg.NetworkSecurity = config.NetworkSecurityConfig{ManagementMode: health.PolicyOnly, DeploymentCeiling: &config.NetworkCeilingConfig{Enabled: &disabledCeiling}}
	cfg.Server.TLSModeSetting = "auto"
	cfg.Storage.Path = filepath.Join(t.TempDir(), "registry.db")
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", "")
	roots := x509.NewCertPool()
	roots.AddCert(inf.Certificate())
	restart := func() *health.Executor {
		f.mux = http.NewServeMux()
		policy := cfg.CorePolicy(f.db)
		policy.TrustedRoots = roots
		executor := health.NewPolicyExecutor(policy)
		RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil, executor)
		return executor
	}
	if !restart().SupportsCredentials() {
		t.Fatal("production Core did not advertise explicitly bound group execution")
	}
	request := func(method, path, token string, value, out any, want int) {
		t.Helper()
		var body []byte
		if value != nil {
			body, _ = json.Marshal(value)
		}
		r := httptest.NewRequest(method, "https://core.example"+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), original) || strings.Contains(w.Body.String(), replacement) ||
			strings.Contains(w.Body.String(), "fixture-universal-session") || strings.Contains(w.Body.String(), "credentialEnvelope") {
			t.Fatal("credential leaked through the API")
		}
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var profileView struct {
		Items, DirectProfiles, Profiles []deploymentProfile
		CredentialManagement            credentialCapabilities
	}
	request("GET", providersPath+"/profiles", f.token, nil, &profileView, 200)
	if len(profileView.Items)+len(profileView.DirectProfiles)+len(profileView.Profiles) != 0 ||
		!profileView.CredentialManagement.RuntimeDirect || !profileView.CredentialManagement.RegistrationAvailable {
		t.Fatal("profileless configuration did not expose runtime registration")
	}
	input := providerInput{
		Provider: secrets.Provider{CredentialSource: "Direct", Method: "UniversalAuth", Endpoint: inf.URL,
			Name: "Runtime fixture", Environment: f.environmentID, Project: "project", ProviderEnvironment: "lab",
			Path: "/monitoring", Source: "Core", Enabled: true, Timeout: 3},
		Credentials: &secrets.Credentials{ClientID: "fixture-id", ClientSecret: original},
	}
	request("POST", providersPath, "", input, nil, 401)
	request("POST", providersPath, f.token, input, nil, 403)
	if requests.Load() != 0 {
		t.Fatal("unapproved origin received traffic")
	}
	rule, err := f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, "", health.NetworkRule{
		Name: "Infisical origin", Justification: "Isolated integration fixture", Action: "Allow", DestinationType: "IP",
		Destination: "127.0.0.1", Ports: strings.TrimPrefix(inf.URL, "https://127.0.0.1:"),
		Protocol: "secret-provider-https", EnvironmentID: f.environmentID, ServiceID: health.All, Source: "Core", Enabled: true,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	var saved providerView
	request("POST", providersPath, f.token, input, &saved, 200)
	if saved.Profile != secrets.RuntimeProfileID || saved.Verification != "Connected" || saved.CredentialStatus != "Configured" {
		t.Fatal("registration did not persist a verified, encrypted provider")
	}
	path := providersPath + "/" + saved.ID
	input.Provider = saved.Provider
	restart()
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, nil, 200)
	input.Credentials.ClientSecret = "fixture-denied-replacement"
	request("PUT", path, f.token, input, nil, 422)
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, nil, 200)
	if received.Load() != original {
		t.Fatal("failed validation replaced the original credential")
	}
	input.Credentials.ClientSecret = replacement
	request("PUT", path, f.token, input, &saved, 200)
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, nil, 200)
	if received.Load() != replacement {
		t.Fatal("provider test did not use the replacement immediately")
	}
	var document string
	if err := f.db.QueryRow(t.Context(), "SELECT document FROM secret_providers WHERE id=?", saved.ID).Scan(&document); err != nil ||
		!strings.Contains(document, "credentialEnvelope") || strings.Contains(document, original) || strings.Contains(document, replacement) {
		t.Fatal("provider storage did not contain encrypted material only", err)
	}
	// Add a second explicit mapping without registering credentials a second time.
	other, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "second", Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	input = providerInput{Provider: saved.Provider}
	input.Mappings = append(input.Mappings, secrets.EnvironmentMapping{Environment: other.Id, Remote: "stage"})
	input.Path = "" // Omitted by the new editor. Preserve the legacy path boundary.
	countBefore := requests.Load()
	var denied struct {
		Errors map[string][]string `json:"errors"`
	}
	request("PUT", path, f.token, input, &denied, 403)
	if ids := denied.Errors["blockedEnvironmentIds"]; len(ids) != 1 || ids[0] != other.Id {
		t.Fatal("expected only the unapproved mapping in the policy diagnostic")
	}
	if requests.Load() != countBefore {
		t.Fatal("unapproved mapping caused network access")
	}
	otherRule := rule
	otherRule.ID = ""
	otherRule.EnvironmentID = other.Id
	if otherRule, err = f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, "", otherRule, false); err != nil {
		t.Fatal(err)
	}
	request("PUT", path, f.token, input, &saved, 200)
	if len(saved.Mappings) != 2 || saved.Path != "/monitoring" || saved.CredentialStatus != "Configured" {
		t.Fatal("scope change lost mapped environments, custody or legacy path")
	}
	restart()
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, nil, 200)
	if received.Load() != replacement {
		t.Fatal("scope change did not retain accepted credentials")
	}
	rule.Enabled = false
	if _, err := f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, rule.ID, rule, false); err != nil {
		t.Fatal(err)
	}
	count := requests.Load()
	var tested secrets.ConnectionTest
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, &tested, 200)
	if tested.Result != "SecretBindingDenied" || len(tested.BlockedEnvironments) != 1 || tested.BlockedEnvironments[0] != f.environmentID || requests.Load() != count {
		t.Fatal("revoked network authorization did not block provider egress")
	}
	otherRule.Enabled = false
	if _, err := f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, otherRule.ID, otherRule, false); err != nil {
		t.Fatal(err)
	}
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, &tested, 200)
	if len(tested.BlockedEnvironments) != 2 || !slices.Contains(tested.BlockedEnvironments, f.environmentID) || !slices.Contains(tested.BlockedEnvironments, other.Id) || requests.Load() != count {
		t.Fatal("expected both denied mappings without contacting the provider")
	}
	// A single explicit Global purpose grant authorizes both mapped environments.
	global := rule
	global.ID, global.EnvironmentID, global.ServiceID, global.Enabled = "", health.All, health.All, true
	if _, err := f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, "", global, false); err != nil {
		t.Fatal(err)
	}
	tested = secrets.ConnectionTest{}
	request("POST", path+"/test", f.token, map[string]any{"revision": saved.Revision}, &tested, 200)
	if tested.Result != "Passed" || len(tested.BlockedEnvironments) != 0 {
		t.Fatalf("global provider grant failed: %+v", tested)
	}
	var evaluated health.NetworkDecision
	port, _ := strconv.Atoi(global.Ports)
	request("POST", networkAPI+"/evaluate", f.token, map[string]any{
		"host": "127.0.0.1", "port": port, "protocol": "secret-provider-https", "environmentId": f.environmentID, "executionSource": "Core",
	}, &evaluated, 200)
	if evaluated.Decision != "Allowed" || evaluated.ServiceID != "" {
		t.Fatalf("public evaluator diverged: %+v", evaluated)
	}
	keyFile := filepath.Join(filepath.Dir(cfg.Storage.Path), "security", "infisical-custody.key")
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	restart()
	var state credentialCapabilities
	request("GET", credentialManagementPath, f.token, nil, &state, 200)
	if state.RegistrationAvailable || state.KeyStatus != "Recovery required" {
		t.Fatal("Core did not report missing key recovery")
	}
	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatal("Core regenerated a missing custody key")
	}
}
