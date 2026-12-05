package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(url string) (Profile, Entry) {
	profile := Profile{ID: "fixture", Type: "Infisical", Method: "UniversalAuth", Endpoint: url, ClientIDEnv: "ALAUDA_INFISICAL_TEST_ID", ClientSecretEnv: "ALAUDA_INFISICAL_TEST_SECRET"}
	p := Provider{ID: "provider", Name: "Provider", Profile: profile.ID, Endpoint: url, Source: "Core", Environment: "prod", Project: "project", Path: "/checks", Enabled: true, Revision: 1, Timeout: 2}
	r := Reference{ID: "ref", Name: "Redis", ProviderID: p.ID, Project: p.Project, ProviderEnvironment: "production", Path: "/checks/redis", Key: "REDIS_PASSWORD", Role: "credential", Revision: 1, Enabled: true, Destination: Destination{Service: "redis", Environment: "prod", Source: "Core", Host: "redis.example.com", Port: 6379, Protocol: "redis", Operation: "RedisPing"}}
	e := Entry{p, r}
	e.Reference.Approval = e.Stamp(profile)
	return profile, e
}
func TestInfisicalContractRotationAndRenewal(t *testing.T) {
	var logins, reads atomic.Int32
	var mode atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/universal-auth/login":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["clientId"] != "fixture-id" || body["clientSecret"] != "fixture-bootstrap" || r.Method != "POST" {
				t.Error("invalid login contract")
			}
			logins.Add(1)
			if mode.Load() == 1 {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"accessToken":"fixture-token","expiresIn":120,"tokenType":"Bearer"}`)
		case "/api/v4/secrets/REDIS_PASSWORD":
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-token" || r.URL.Query().Get("includeImports") != "false" || r.URL.Query().Get("expandSecretReferences") != "false" || r.URL.Query().Get("secretPath") != "/checks/redis" || r.URL.Query().Get("environment") != "production" {
				t.Error("invalid retrieval request")
			}
			switch mode.Load() {
			case 2:
				w.WriteHeader(403)
				return
			case 3:
				w.WriteHeader(404)
				return
			case 4:
				http.Redirect(w, r, "https://forbidden.test", 302)
				return
			}
			n := reads.Add(1)
			fmt.Fprintf(w, `{"secret":{"workspace":"project","environment":"production","secretPath":"/checks/redis","secretKey":"REDIS_PASSWORD","type":"shared","secretValue":"rotated-%d"}}`, n)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	p, e := fixture(server.URL)
	t.Setenv(p.ClientIDEnv, "fixture-id")
	t.Setenv(p.ClientSecretEnv, "fixture-bootstrap")
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	adapter := NewInfisical(p, func(context.Context, Provider) *http.Client { return client })
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := adapter.Resolve(ctx, e, p)
			if err != nil || len(v) == 0 {
				t.Errorf("resolution: %v", err)
			}
			clear(v)
		}()
	}
	wg.Wait()
	if logins.Load() != 1 || reads.Load() != 4 {
		t.Fatalf("login=%d reads=%d", logins.Load(), reads.Load())
	}
	adapter.expiry = time.Now().Add(-time.Minute)
	v, err := adapter.Resolve(ctx, e, p)
	if err != nil || string(v) != "rotated-5" || logins.Load() != 2 {
		t.Fatal("expired token or credential rotation")
	}
	for _, tc := range []struct {
		state int32
		code  Code
	}{{2, "SecretAccessDenied"}, {3, "SecretNotFound"}, {4, "SecretProviderConfigurationInvalid"}} {
		mode.Store(tc.state)
		v, err = adapter.Resolve(ctx, e, p)
		if v != nil || !errors.Is(err, tc.code) {
			t.Fatalf("state %d: %v", tc.state, err)
		}
	}
	mode.Store(1)
	if err = adapter.Verify(ctx, e.Provider, p); !errors.Is(err, Code("SecretProviderAuthenticationFailed")) {
		t.Fatal(err)
	}
}
func TestSecretBindingRestrictions(t *testing.T) {
	p, e := fixture("https://secrets.example.com")
	if err := e.Authorize(p, e.Reference.Destination); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Entry){func(x *Entry) { x.Provider.Endpoint = "https://other.example.com" }, func(x *Entry) { x.Provider.Enabled = false }, func(x *Entry) { x.Reference.Enabled = false }, func(x *Entry) { x.Reference.Path = "/checks-other" }, func(x *Entry) { x.Reference.Path = "/checks/../redis" }, func(x *Entry) { x.Reference.Destination.Source = "Agent" }, func(x *Entry) { x.Reference.Destination.Environment = "other" }, func(x *Entry) { x.Reference.Revision++ }, func(x *Entry) { x.Provider.Revision++ }, func(x *Entry) { x.Reference.Key = "other" }} {
		x := e
		change(&x)
		if x.Authorize(p, e.Reference.Destination) == nil {
			t.Fatal("unauthorized access")
		}
	}
	for _, url := range []string{"http://x", "https://user@x", "https://x/alternate", "https://x?next=foo", "https://x#target"} {
		x := p
		x.Endpoint = url
		if x.Valid() {
			t.Fatalf("accepted invalid endpoint %s", url)
		}
	}
	p.ClientSecretEnv = "PATH"
	if p.Valid() {
		t.Fatal("accepted arbitrary environment variable")
	}
}
