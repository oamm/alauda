package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/secrets"
)

func TestDirectProviderRequiresTrustedIngressAndPersistsOnlyCiphertext(t *testing.T) {
	f := newPublicFixture(t)
	profile := secrets.Profile{Direct: true, ID: "fixture", Type: "Infisical", Method: "UniversalAuth",
		Endpoint: "https://192.0.2.12", Projects: []string{"project"}, Environments: []string{f.environmentID},
		ProviderEnvironments: []string{"lab"}, Paths: []string{"/monitoring"}}
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.DevMode = true
	cfg.Server.TLSCert, cfg.Server.TLSKey = "fixture.crt", "fixture.key"
	cfg.Health.AllowedNetworks = []string{"192.0.2.12/32"}
	cfg.SecretProviders.EnableDevelopmentResolution = true
	cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{profile}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{14}, 32))
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", key)
	restart := func() {
		f.mux = http.NewServeMux()
		RegisterRoutesWithConfig(f.mux, f.db, cfg)
	}
	restart()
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
	require(request("POST", providersPath, p, true), 400)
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
	require(request("DELETE", target, saved, true), 200)
}
