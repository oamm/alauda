package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/config"
)

func TestCredentialManagementOnTrustedHTTPS(t *testing.T) {
	f := newPublicFixture(t)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	denied := false
	cfg.SecretProviders.ApplicationCredentials.AllowRegistration = &denied
	f.mux = http.NewServeMux()
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	server := httptest.NewTLSServer(f.mux)
	defer server.Close()
	request := func(method, token string, input []byte, status int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, server.URL+credentialManagementPath, bytes.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("API returned %d, expected %d", resp.StatusCode, status)
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"credentialEnvelope", "ciphertext", "nonce", "accessToken", "clientSecret"} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatal("administration response includes private credential fields")
			}
		}
		return raw
	}
	request(http.MethodGet, "", nil, 401)
	var state credentialCapabilities
	if err := json.Unmarshal(request(http.MethodGet, f.token, nil, 200), &state); err != nil {
		t.Fatal(err)
	}
	if state.Reason != "DeploymentRestriction" || state.PolicyEditable || state.AllowRegistration || state.RegistrationAvailable {
		t.Fatal("deployment restriction not reflected in effective credential policy")
	}
	request(http.MethodPut, f.token, []byte(`{"allowRegistration":true,"revision":1}`), 403)
}
