package server

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

func TestDualHTTPHTTPSRuntimePolicy(t *testing.T) {
	s := newHTTPAPITestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Auto)
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "", ""
	s.cfg.Server.TLSHosts = []string{"127.0.0.1"}
	s.cfg.Server.HTTPPort = freeTCPPort(t)
	// Fixture proxy on loopback supplies a controlled original private source.
	// No security exemption for loopback is added to the production policy.
	s.cfg.Server.TrustedProxies = []string{"127.0.0.1/32"}
	origin := startTransportFixture(t, s, "https")
	ca, err := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("missing CA")
	}
	secureTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(secureTransport.CloseIdleConnections)
	client := &http.Client{Transport: secureTransport, Timeout: 5 * time.Second}
	repo := auth.NewRepository(s.db)
	user, err := repo.GetUserByUsername(t.Context(), "transport-admin")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: user.ID, Name: "fixture", Scopes: auth.RoleScopes(user.Role)})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := repo.CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "reader", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	backend, _ := url.Parse("http://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.HTTPPort)))
	var mu sync.Mutex
	source := "192.168.0.42"
	proxy := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(backend)
		// Overwrite attacker-controlled forwarding metadata.
		r.Out.Header.Del("Forwarded")
		r.Out.Header.Del("X-Real-IP")
		mu.Lock()
		original := source
		mu.Unlock()
		r.Out.Header.Set("X-Forwarded-For", original)
		r.Out.Header.Set("X-Forwarded-Proto", "http")
	}})
	t.Cleanup(proxy.Close)
	plainTransport := &http.Transport{MaxConnsPerHost: 1}
	t.Cleanup(plainTransport.CloseIdleConnections)
	plain := &http.Client{Transport: plainTransport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	path := "/api/v1/settings/tls/http-api"
	read := func() map[string]any {
		t.Helper()
		res := transportRequest(t, client, "GET", origin+path, "", map[string]string{"Authorization": "Bearer " + admin.Secret}, 200)
		defer res.Body.Close()
		var out map[string]any
		if json.NewDecoder(res.Body).Decode(&out) != nil {
			t.Fatal("invalid policy")
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable policy")
		}
		return out
	}
	policy := read()
	listener := policy["listener"].(map[string]any)
	if policy["status"] != "Denied" || listener["available"] != true || policy["https"] != true {
		t.Fatal("incorrect initial state", policy)
	}
	mode := ""
	save := func(allow bool, networks []string, confirmed bool, status int) {
		t.Helper()
		payload := map[string]any{"revision": policy["revision"], "allowHttp": allow, "allowedHttpNetworks": networks, "confirmed": confirmed}
		if mode != "" {
			payload["sourceNetworkMode"] = mode
		}
		body, _ := json.Marshal(payload)
		res := transportRequest(t, client, "PUT", origin+path, string(body), map[string]string{"Authorization": "Bearer " + admin.Secret}, status)
		defer res.Body.Close()
		if status == 200 {
			if json.NewDecoder(res.Body).Decode(&policy) != nil {
				t.Fatal("invalid save response")
			}
		}
	}
	request := func(method, path, token string, status int) {
		t.Helper()
		res := transportRequest(t, plain, method, proxy.URL+path, "", map[string]string{"Authorization": "Bearer " + token, "X-Forwarded-For": "192.168.0.1", "X-Forwarded-Proto": "https"}, status)
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.Header.Get("Location") != "" {
			t.Fatal("HTTP compatibility redirected")
		}
	}
	request("GET", "/api/v1/services", reader.Secret, 403)
	save(true, []string{"192.168.0.0/24"}, false, 400)
	save(true, []string{"192.168.0.0/24", "fd00:1234::/64"}, true, 200)
	request("GET", "/api/v1/services", reader.Secret, 200)
	request("GET", "/api/v1/services", "", 401)
	request("POST", "/api/v1/services/api/instances", reader.Secret, 403)
	for _, blocked := range []string{"/", "/status", "/api/v1/settings/tls", "/api/v1/settings/secret-providers", "/api/v1/settings/secret-groups", "/api/v1/security/network-policies", "/api/v1/agents/enrollment", "/registry.v1.RegistryService/GetService"} {
		request("GET", blocked, admin.Secret, 403)
	}
	// HTTPS stays operational throughout the changes.
	transportRequest(t, client, "GET", origin+"/api/v1/services", "", map[string]string{"Authorization": "Bearer " + reader.Secret}, 200).Body.Close()
	mu.Lock()
	source = "192.168.1.42"
	mu.Unlock()
	request("GET", "/api/v1/services", reader.Secret, 403)
	mu.Lock()
	source = "fd00:1234::10"
	mu.Unlock()
	request("GET", "/api/v1/services", reader.Secret, 200)
	save(true, []string{"192.168.0.0/24"}, false, 200)
	request("GET", "/api/v1/services", reader.Secret, 403)
	mu.Lock()
	source = "192.168.0.42"
	mu.Unlock()
	request("GET", "/api/v1/services", reader.Secret, 200)
	save(false, []string{"192.168.0.0/24"}, false, 200)
	request("GET", "/api/v1/services", reader.Secret, 403) // same pooled HTTP connection
	save(true, []string{"192.168.0.0/24"}, true, 200)
	save(true, []string{"0.0.0.0/0"}, true, 400)
	request("GET", "/api/v1/services", reader.Secret, 200) // invalid update left policy intact
	save(true, []string{}, false, 200)
	request("GET", "/api/v1/services", reader.Secret, 403)

	mode = "private-and-shared"
	save(true, []string{"192.168.0.0/24", "100.107.180.164/32"}, true, 200)
	for _, sample := range []struct {
		ip     string
		status int
	}{{"192.168.0.42", 200}, {"100.107.180.164", 200}, {"::ffff:100.107.180.164", 200}, {"100.107.180.165", 403}, {"198.51.100.10", 403}} {
		mu.Lock()
		source = sample.ip
		mu.Unlock()
		request("GET", "/api/v1/services", reader.Secret, sample.status)
	}
	mu.Lock()
	source = "100.107.180.164"
	mu.Unlock()
	request("GET", "/api/v1/services", "invalid-token", 401)
	request("POST", "/api/v1/services/api/instances", reader.Secret, 403)
	request("GET", path, admin.Secret, 403)
	allowed, err := storage.NewEnvironmentRepository(s.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "allowed", Name: "Allowed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.NewEnvironmentRepository(s.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "blocked", Name: "Blocked"}); err != nil {
		t.Fatal(err)
	}
	scoped, err := repo.CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "scoped", Scopes: []auth.Scope{auth.ScopeRead}, EnvironmentIDs: []string{allowed.Id}})
	if err != nil {
		t.Fatal(err)
	}
	request("GET", "/api/v1/environments/allowed", scoped.Secret, 200)
	request("GET", "/api/v1/environments/blocked", scoped.Secret, 403)
	save(true, []string{"100.107.180.0/24"}, true, 200)
	request("GET", "/api/v1/services", reader.Secret, 200)
	mu.Lock()
	source = "100.107.180.165"
	mu.Unlock()
	request("GET", "/api/v1/services", reader.Secret, 200)

	// Hold one actual TCP socket open to the Core compatibility listener across
	// revocation. This does not rely on a proxy deciding to reuse its backend pool.
	pinned, err := net.DialTimeout("tcp", backend.Host, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer pinned.Close()
	pinned.SetDeadline(time.Now().Add(10 * time.Second))
	readerBuffer := bufio.NewReader(pinned)
	rawSource := "100.107.180.164"
	raw := func(want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", backend.String()+"/api/v1/services", nil)
		req.Header.Set("Authorization", "Bearer "+reader.Secret)
		req.Header.Set("X-Forwarded-Proto", "http")
		req.Header.Set("X-Forwarded-For", rawSource)
		if err := req.Write(pinned); err != nil {
			t.Fatal(err)
		}
		res, e := http.ReadResponse(readerBuffer, req)
		if e != nil {
			t.Fatal(e)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal("persistent Core socket used stale policy", res.StatusCode, want)
		}
	}
	raw(200)
	save(true, []string{"192.168.0.0/24"}, true, 200)
	raw(403)
	mode = "private-only"
	rawSource = "192.168.0.42"
	mu.Lock()
	source = rawSource
	mu.Unlock()
	save(true, []string{"192.168.0.0/24"}, true, 200)
	raw(200)
	save(false, []string{"192.168.0.0/24"}, false, 200)
	raw(403)
	save(true, []string{"192.168.0.0/24"}, true, 200)
	raw(200)
	save(true, []string{}, false, 200)
	raw(403)
	// Concurrent admission reads and atomic replacements must yield only complete
	// old/new policies. Requests admitted before a revocation may finish.
	done := make(chan struct{})
	responses := make(chan int, 30)
	go func() {
		defer close(done)
		for i := 0; i < 30; i++ {
			req, _ := http.NewRequest("GET", proxy.URL+"/api/v1/services", nil)
			req.Header.Set("Authorization", "Bearer "+reader.Secret)
			res, e := plain.Do(req)
			if e != nil {
				responses <- 0
				continue
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			responses <- res.StatusCode
		}
	}()
	for i := 0; i < 6; i++ {
		save(i%2 == 0, []string{"192.168.0.0/24"}, true, 200)
	}
	<-done
	close(responses)
	for code := range responses {
		if code != 200 && code != 403 {
			t.Fatal("inconsistent concurrent admission", code)
		}
	}
	request("GET", "/api/v1/services", reader.Secret, 403)
	// A trusted proxy's own address and a spoofed scheme are insufficient.
	direct := transportRequest(t, plain, "GET", backend.String()+"/api/v1/services", "", map[string]string{
		"Authorization": "Bearer " + reader.Secret, "X-Forwarded-Proto": "https", "X-Forwarded-For": "192.168.0.42"}, 403)
	direct.Body.Close()
	// Reader cannot modify policy even through authenticated HTTPS.
	body := `{"revision":1,"allowHttp":true,"allowedHttpNetworks":["10.0.0.1"],"confirmed":true}`
	transportRequest(t, client, "PUT", origin+path, body, map[string]string{"Authorization": "Bearer " + reader.Secret}, 403).Body.Close()
	// No registry browser login is admitted through the HTTP compatibility listener.
	request("POST", "/api/v1/auth/login", admin.Secret, 403)
}

// Verify HTTP-only primary deployments retain their previous behavior while the
// secondary listener remains deny-by-default.
func TestHTTPOnlyPrimaryRemainsCompatible(t *testing.T) {
	s := newHTTPAPITestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	s.cfg.Server.HTTPPort = freeTCPPort(t)
	origin := startTransportFixture(t, s, "http")
	res := transportRequest(t, http.DefaultClient, "GET", origin+"/healthz", "", nil, 200)
	res.Body.Close()
	secondary := "http://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.HTTPPort))
	res = transportRequest(t, http.DefaultClient, "GET", secondary+"/healthz", "", nil, 403)
	res.Body.Close()
}

func TestHTTPListenerInfrastructureFailureReported(t *testing.T) {
	s := newHTTPAPITestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s.cfg.Server.HTTPPort = busy.Addr().(*net.TCPAddr).Port
	origin := startTransportFixture(t, s, "http")
	res := transportRequest(t, http.DefaultClient, "GET", origin+"/healthz", "", nil, 200)
	res.Body.Close()
	// Primary availability is preserved; compatibility remains unavailable.
	if s.httpServer != nil {
		t.Fatal("failed listener reported available")
	}
}

func newHTTPAPITestServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := storage.NewDatabase(t.Context(), filepath.Join(t.TempDir(), "transport.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.RunMigrations(t.Context(), db); err != nil {
		db.Close()
		t.Fatal(err)
	}
	s.db = db
	return s
}
func TestHTTPPortCollisionPreservesPrimary(t *testing.T) {
	s := newHTTPAPITestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	s.cfg.Server.HTTPPort = s.cfg.Server.Port
	origin := startTransportFixture(t, s, "http")
	transportRequest(t, http.DefaultClient, "GET", origin+"/healthz", "", nil, 200).Body.Close()
	if s.httpServer != nil {
		t.Fatal("compatibility stole the primary socket")
	}
}
