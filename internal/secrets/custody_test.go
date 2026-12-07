package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func directFixture(endpoint, method string) (Profile, Provider) {
	profile := Profile{Direct: true, ID: "lab", Type: "Infisical", Method: method, Endpoint: endpoint, Environments: []string{"dev"},
		Projects: []string{"p"}, ProviderEnvironments: []string{"test"}, Paths: []string{"/monitoring"}}
	provider := Provider{ID: "provider", Name: "Monitoring", Profile: profile.ID, Endpoint: profile.Endpoint, Type: profile.Type,
		Method: method, CredentialSource: "Direct", Environment: "dev", Project: "p", ProviderEnvironment: "test",
		Path: "/monitoring", Source: "Core", Enabled: true, Timeout: 2}
	return profile, provider
}

func TestDirectCustodyBindsOriginScopeAndProvider(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{12}, 32))
	store := NewCustody(key)
	profile, provider := directFixture("https://infisical.example", "UniversalAuth")
	input := Credentials{ClientID: "sample-id", ClientSecret: "sample-secret-canary"}
	envelope, err := store.Seal(provider, profile, input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Seal(provider, profile, input)
	if err != nil || second == envelope {
		t.Fatal("encryption must use a fresh nonce")
	}
	provider.CredentialEnvelope = envelope
	if got, err := NewCustody(key).Open(provider, profile); err != nil || got != input {
		t.Fatal("credentials lost after restart")
	}
	for _, mutate := range []func(*Provider, *Profile){
		func(p *Provider, profile *Profile) { p.ID = "other" },
		func(p *Provider, profile *Profile) { p.Path += "/other" },
		func(p *Provider, profile *Profile) {
			p.Endpoint = "https://other.example"
			profile.Endpoint = p.Endpoint
		},
		func(p *Provider, profile *Profile) { p.CredentialEnvelope = second[:len(second)-3] + "Zm9" },
	} {
		changed, policy := provider, profile
		mutate(&changed, &policy)
		if _, err := store.Open(changed, policy); err == nil {
			t.Fatal("tampered document opened")
		}
	}
	other := NewCustody(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32)))
	for _, custody := range []*Custody{other, NewCustody("invalid"), NewCustody("")} {
		if _, err := custody.Open(provider, profile); err == nil {
			t.Fatal("invalid key opened credentials")
		}
	}
	body, _ := json.Marshal(provider)
	if bytes.Contains(body, []byte(envelope)) || bytes.Contains(body, []byte(input.ClientSecret)) {
		t.Fatal("response contains custody material")
	}
}

func TestCiphertextBoundToExplicitMappingPairs(t *testing.T) {
	profile, p := directFixture("https://infisical.example", "TokenAuth")
	profile.Environments = append(profile.Environments, "qa")
	profile.ProviderEnvironments = append(profile.ProviderEnvironments, "stage")
	p.Mappings = []EnvironmentMapping{{Environment: "dev", Remote: "test"}, {Environment: "qa", Remote: "stage"}}
	p.NormalizeMappings()
	vault := NewCustody(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)))
	var err error
	p.CredentialEnvelope, err = vault.Seal(p, profile, Credentials{AccessToken: "fixture-token"})
	if err != nil {
		t.Fatal(err)
	}
	p.Mappings[0].Remote, p.Mappings[1].Remote = p.Mappings[1].Remote, p.Mappings[0].Remote
	p.NormalizeMappings()
	if !p.Valid(profile) {
		t.Fatal("fixture should permit either upstream environment")
	}
	if _, err = vault.Open(p, profile); err == nil {
		t.Fatal("swapped mapping pairs retained access to ciphertext")
	}
	p.Mappings[1].Environment = p.Mappings[0].Environment
	if p.Valid(profile) {
		t.Fatal("duplicate local environment accepted")
	}
}

func TestDirectInfisicalAuthenticatesWithReplacementAndToken(t *testing.T) {
	for _, method := range []string{"UniversalAuth", "TokenAuth"} {
		t.Run(method, func(t *testing.T) {
			var calls []string
			var rejected bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Path)
				switch r.URL.Path {
				case "/api/status":
					if r.Header.Get("Authorization") != "" {
						t.Error("status check received a credential")
					}
					fmt.Fprint(w, "{}")
				case "/api/v1/auth/universal-auth/login":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body["clientSecret"] != "first-secret" && body["clientSecret"] != "replacement-secret" {
						t.Error("incorrect client credential")
					}
					fmt.Fprintf(w, `{"accessToken":%q,"expiresIn":5,"tokenType":"Bearer"}`, body["clientSecret"])
				case "/api/v4/secrets/VALUE":
					if rejected {
						w.WriteHeader(401)
						return
					}
					want := "Bearer access-token"
					if method == "UniversalAuth" {
						want = "Bearer replacement-secret"
					}
					if r.Header.Get("Authorization") != want {
						t.Error("incorrect bearer token")
					}
					fmt.Fprint(w, `{"secret":{"workspace":"p","environment":"test","secretPath":"/monitoring","secretKey":"VALUE","secretValue":"fixture-value","type":"shared"}}`)
				default:
					t.Error("unexpected upstream operation")
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			profile, p := directFixture(srv.URL, method)
			key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{42}, 32))
			store := NewCustody(key)
			adapter := NewInfisical(profile, func(context.Context, Provider) *http.Client { return srv.Client() }).UseCustody(store)
			input := Credentials{ClientID: "fixture-id", ClientSecret: "first-secret"}
			if method == "TokenAuth" {
				input = Credentials{AccessToken: "access-token"}
			}
			if err := adapter.Verify(WithDraftCredentials(context.Background(), input), p, profile); method == "UniversalAuth" && err != nil || method == "TokenAuth" && err != Code("ProviderAuthenticationNotVerified") {
				t.Fatal(err)
			}
			if len(calls) != 1 || strings.Contains(calls[0], "/secrets/") {
				t.Fatal("connection test performed a secret read")
			}
			if method == "UniversalAuth" {
				input.ClientSecret = "replacement-secret"
			}
			p.CredentialEnvelope, _ = store.Seal(p, profile, input)
			dest := Destination{Service: "svc", Environment: "dev", Source: "Core", Host: "redis.example", Protocol: "redis", Port: 6379, Operation: "RedisPing"}
			entry := Entry{Provider: p, Reference: Reference{Name: "Reference", ProviderID: p.ID, Enabled: true,
				Project: "p", ProviderEnvironment: "test", Path: "/monitoring", Key: "VALUE", Role: "credential", Destination: dest}}
			entry.Reference.Approval = entry.Stamp(profile)
			if value, err := adapter.Resolve(context.Background(), entry, profile); err != nil || string(value) != "fixture-value" {
				t.Fatal(err)
			}
			rejected = true
			if method == "TokenAuth" {
				if _, err := adapter.Resolve(context.Background(), entry, profile); err != Code("SecretProviderAuthenticationFailed") {
					t.Fatal(err)
				}
				if calls[len(calls)-2] != calls[len(calls)-1] {
					t.Fatal("token auth attempted a refresh")
				}
			}
		})
	}
}

func TestManagedTokenAuthUsesOnlyItsAuthorizedDeploymentVariable(t *testing.T) {
	profile, provider := directFixture("https://infisical.example", "TokenAuth")
	profile.Direct = false
	profile.AccessTokenEnv = "ALAUDA_INFISICAL_TEST_ACCESS_TOKEN"
	provider.CredentialSource = "Deployment"
	t.Setenv(profile.AccessTokenEnv, "test-machine-token")
	if !provider.Valid(profile) || !profile.CredentialsConfigured() {
		t.Fatal("valid managed Token Auth rejected")
	}
	adapter := NewInfisical(profile, nil)
	if token, err := adapter.login(context.Background(), provider, profile, false); err != nil || token != "test-machine-token" {
		t.Fatal("managed token unavailable")
	}
	profile.ClientIDEnv = "ALAUDA_INFISICAL_TEST_CLIENT_ID"
	if profile.Valid() {
		t.Fatal("ambiguous credential configuration accepted")
	}
	t.Setenv(adapter.profile.AccessTokenEnv, "")
	if _, err := adapter.login(context.Background(), provider, profile, false); err != Code("AuthenticationProfileUnavailable") {
		t.Fatal(err)
	}
}
