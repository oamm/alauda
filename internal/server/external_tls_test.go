package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/servertls"
)

func TestExternalTLSRealReverseProxy(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.External)
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port))}
	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.SetXForwarded()
	}})
	t.Cleanup(proxy.Close)
	publicHost := strings.TrimPrefix(proxy.URL, "https://")
	s.cfg.Server.PublicBaseURL = proxy.URL
	s.cfg.Server.TrustedProxies = []string{"127.0.0.1/32"}
	startHTTPTransportFixture(t, s)
	proxy.Client().Jar, _ = cookiejar.New(nil)
	proxy.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	// A forged direct request cannot use proxy metadata even from a trusted IP
	// without the required origin and singleton forwarding headers.
	direct := transportRequest(t, http.DefaultClient, http.MethodGet, target.String()+"/api/v1/services", "", map[string]string{
		"X-Forwarded-Proto": "https", "X-Forwarded-Host": "forged.example.test",
	}, http.StatusForbidden)
	direct.Body.Close()
	for _, tc := range []struct {
		path   string
		status int
	}{{"/", 200}, {"/status", 404}, {"/api/v1/services", 401}, {"/api/v1/public/service-status", 404}} {
		res := transportRequest(t, proxy.Client(), http.MethodGet, proxy.URL+tc.path, "", nil, tc.status)
		res.Body.Close()
	}
	const login = `{"username":"transport-admin","password":"fixture-only-password"}`
	res := transportRequest(t, proxy.Client(), http.MethodPost, proxy.URL+"/api/v1/auth/login", login,
		map[string]string{"Origin": "http://" + publicHost}, 403)
	res.Body.Close()
	res = transportRequest(t, proxy.Client(), http.MethodPost, proxy.URL+"/api/v1/auth/login", login, map[string]string{
		"Origin": proxy.URL, "X-Forwarded-Proto": "http", "X-Forwarded-Host": "forged.example.test", "X-Forwarded-For": "203.0.113.4",
	}, 200)
	cookies := res.Cookies()
	res.Body.Close()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("external HTTPS did not preserve secure authentication cookies")
	}
	res = transportRequest(t, proxy.Client(), http.MethodPost, proxy.URL+"/api/v1/services", `{"name":"proxy-fixture"}`,
		map[string]string{"Origin": proxy.URL}, 201)
	res.Body.Close()
	res = transportRequest(t, proxy.Client(), http.MethodGet, proxy.URL+"/api/v1/services", "", nil, 200)
	var services struct{ Services []struct{ Name string } }
	if err := json.NewDecoder(res.Body).Decode(&services); err != nil || len(services.Services) != 1 || services.Services[0].Name != "proxy-fixture" {
		t.Fatal("authenticated discovery through HTTPS ingress failed", err)
	}
	res.Body.Close()
	res = transportRequest(t, proxy.Client(), http.MethodGet, proxy.URL+"/api/v1/settings/tls", "", nil, 200)
	var state servertls.Status
	if err := json.NewDecoder(res.Body).Decode(&state); err != nil || state.Mode != servertls.External || state.HTTPS ||
		state.ConnectionProtocol != "http" || !state.ExternalVerified || state.PublicBaseURL != proxy.URL ||
		state.Certificate != nil || state.Authority != nil || state.CanRenew || state.AutoRenew {
		t.Fatal("incorrect external transport status", err)
	}
	res.Body.Close()
	transportRequest(t, proxy.Client(), "POST", proxy.URL+"/api/v1/settings/tls/activation/prepare", `{"keyPem":"fixture"}`, nil, 403).Body.Close()
	res = transportRequest(t, proxy.Client(), http.MethodPost, proxy.URL+"/api/v1/settings/tls/activation/prepare", "{}",
		map[string]string{"Origin": proxy.URL}, 400)
	res.Body.Close()
	res = transportRequest(t, proxy.Client(), http.MethodGet, proxy.URL+"/api/v1", "", nil, http.StatusTemporaryRedirect)
	if location := res.Header.Get("Location"); location != "/api/v1/" {
		t.Fatalf("redirect did not retain the client origin: %q", location)
	}
	res.Body.Close()
}

func TestExplicitHTTPOnlyRealListener(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	s.cfg.Server.PublicBaseURL = "http://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port))
	startHTTPTransportFixture(t, s)
	client := &http.Client{Timeout: 3 * time.Second}
	res := transportRequest(t, client, http.MethodPost, s.cfg.Server.PublicBaseURL+"/api/v1/auth/login",
		`{"username":"transport-admin","password":"fixture-only-password"}`,
		map[string]string{"X-Forwarded-Proto": "https"}, 200)
	defer res.Body.Close()
	cookies := res.Cookies()
	if len(cookies) != 1 || cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("explicit HTTP origin should allow a private HTTP session")
	}
}

func configureHTTPTransportFixture(t *testing.T, s *Server, mode string) {
	t.Helper()
	s.cfg.Server.Address, s.cfg.Server.Port = "127.0.0.1", freeTCPPort(t)
	s.cfg.Server.TLSModeSetting = mode
	s.cfg.Server.TLSDirectory = filepath.Join(t.TempDir(), "unused-tls")
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "absent-certificate", "absent-private-key"
	s.webFS = fstest.MapFS{"index.html": {Data: []byte("fixture")}}
	_, err := auth.NewRepository(s.db).CreateUser(t.Context(), auth.CreateUserInput{Username: "transport-admin",
		Email: "transport@example.test", Password: "fixture-only-password", Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
}

func startHTTPTransportFixture(t *testing.T, s *Server) {
	t.Helper()
	startTransportFixture(t, s, "http")
	if _, err := os.Stat(s.cfg.Server.TLSDirectory); !os.IsNotExist(err) {
		t.Fatal("HTTP start initialized local certificate storage")
	}
}

func startTransportFixture(t *testing.T, s *Server, scheme string) string {
	t.Helper()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Start() }()
	origin := scheme + "://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port))
	for deadline := time.Now().Add(4 * time.Second); ; {
		if probe, err := Probe(t.Context(), s.cfg); err == nil && probe == origin {
			break
		}
		select {
		case err := <-errCh:
			t.Fatal("Core failed to start", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("Core readiness timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		select {
		case err := <-errCh:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Error("Core shutdown timed out")
		}
	})
	return origin
}

func transportRequest(t *testing.T, client *http.Client, method, url, body string, headers map[string]string, want int) *http.Response {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	res, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != want {
		res.Body.Close()
		t.Fatalf("%s %s: HTTP %d, want %d", method, r.URL.Path, res.StatusCode, want)
	}
	return res
}
