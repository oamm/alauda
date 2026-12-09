package health

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

type credentialFixtureStore struct {
	binding secrets.Binding
	entry   secrets.Entry
	events  []secrets.Event
}

type scheduledCredentialResult struct {
	Store
	result *v1.HealthResult
}

func (s *scheduledCredentialResult) RecordHealthResult(_ context.Context, _ *v1.HealthCheck, result *v1.HealthResult) (*v1.HealthStateView, error) {
	s.result = result
	return nil, nil
}

func TestProviderRejectsUntrustedTLSAndMixedResolution(t *testing.T) {
	var requests, dials atomic.Int32
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer endpoint.Close()
	e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, Provider: &testPolicyProvider{}})
	profile := secrets.Profile{ID: "probe", Type: "Infisical", Method: "UniversalAuth", Endpoint: endpoint.URL, ClientIDEnv: "ALAUDA_INFISICAL_PROBE_ID", ClientSecretEnv: "ALAUDA_INFISICAL_PROBE_SECRET"}
	t.Setenv(profile.ClientIDEnv, "test-only")
	t.Setenv(profile.ClientSecretEnv, "fixture-bootstrap")
	p := secrets.Provider{Profile: profile.ID, Endpoint: endpoint.URL, Name: "Probe", Source: "Core", Enabled: true, Environment: "dev", Project: "infra", Path: "/", Timeout: 2}
	if err := secrets.NewInfisical(profile, e.ProviderClient).Verify(context.Background(), p, profile); !errors.Is(err, secrets.Code("SecretProviderTlsInvalid")) || requests.Load() != 0 {
		t.Fatal("provider received credentials before TLS verification", err)
	}
	profile.Endpoint = "https://infisical.example.test"
	p.Endpoint = profile.Endpoint
	e.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("169.254.169.254")}}
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("unexpected dial")
	}
	if err := secrets.NewInfisical(profile, e.ProviderClient).Verify(context.Background(), p, profile); !errors.Is(err, secrets.Code("SecretBindingDenied")) || dials.Load() != 0 {
		t.Fatal("mixed provider DNS resolution permitted a dial", err)
	}
}

func TestProviderDoesNotFollowRedirects(t *testing.T) {
	var redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
	}))
	defer other.Close()
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, Provider: &testPolicyProvider{}, TrustedRoots: roots})
	profile := secrets.Profile{ID: "probe", Type: "Infisical", Method: "UniversalAuth",
		Endpoint: fixture.URL, ClientIDEnv: "ALAUDA_INFISICAL_REDIRECT_ID", ClientSecretEnv: "ALAUDA_INFISICAL_REDIRECT_SECRET"}
	t.Setenv(profile.ClientIDEnv, "client-canary")
	t.Setenv(profile.ClientSecretEnv, "secret-canary")
	p := secrets.Provider{Profile: profile.ID, Endpoint: profile.Endpoint, Name: "Probe", Source: "Core",
		Enabled: true, Environment: "dev", Project: "infra", Path: "/monitoring", Timeout: 2}
	ctx, trace := secrets.NewConnectionTrace(t.Context())
	err := secrets.NewInfisical(profile, e.ProviderClient).Verify(ctx, p, profile)
	stages := trace.Stages()
	if !errors.Is(err, secrets.Code("SecretProviderConfigurationInvalid")) || redirected.Load() != 0 ||
		stages[4].Status != "Passed" || stages[5].Status != "Not executed" {
		t.Fatalf("redirect was not blocked: %v, %+v", err, stages)
	}
}

func (s *credentialFixtureStore) ValidateCredentialTarget(context.Context, secrets.RegisteredTarget) error {
	return nil
}
func (s *credentialFixtureStore) SecretBinding(context.Context, string) (secrets.Binding, error) {
	return s.binding, nil
}
func (s *credentialFixtureStore) SecretEntry(context.Context, string) (secrets.Entry, error) {
	return s.entry, nil
}
func (s *credentialFixtureStore) SecretEvent(_ context.Context, e secrets.Event) error {
	s.events = append(s.events, e)
	return nil
}
func TestAuthenticatedRedisWithExternalProvider(t *testing.T) {
	const canary = "redis-test-only-canary"
	var mode, logins, reads, auths atomic.Int32
	inf := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/v1/auth/universal-auth/login" {
			logins.Add(1)
			fmt.Fprint(w, `{"accessToken":"fixture-session-token","expiresIn":120,"tokenType":"Bearer"}`)
			return
		}
		if r.Method != "GET" || r.URL.Path != "/api/v4/secrets/MONITOR" || r.Header.Get("Authorization") != "Bearer fixture-session-token" {
			t.Error("invalid readiness request")
			w.WriteHeader(400)
			return
		}
		reads.Add(1)
		if mode.Load() == 1 {
			http.Error(w, canary, 503)
			return
		}
		fmt.Fprintf(w, `{"secret":{"workspace":"project","environment":"prod","secretPath":"/checks","secretKey":"MONITOR","secretValue":"%s","type":"shared"}}`, canary)
	}))
	defer inf.Close()
	serveRedis := func(c net.Conn) {
		reader := bufio.NewReader(c)
		first, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		if first != "*2\r\n" {
			return
		}
		rest := fmt.Sprintf("$4\r\nAUTH\r\n$%d\r\n%s\r\n", len(canary), canary)
		buf := make([]byte, len(rest))
		if _, err = io.ReadFull(reader, buf); err != nil || string(buf) != rest {
			t.Error("Redis received unexpected AUTH")
			return
		}
		auths.Add(1)
		if mode.Load() == 2 {
			fmt.Fprintf(c, "-WRONGPASS %s\r\n", canary)
			return
		}
		io.WriteString(c, "+OK\r\n")
		var ping [14]byte
		if _, err = io.ReadFull(reader, ping[:]); err != nil || string(ping[:]) != "*1\r\n$4\r\nPING\r\n" {
			t.Error("expected fixed PING")
			return
		}
		if mode.Load() == 3 {
			io.WriteString(c, "-LOADING fixture\r\n")
			return
		}
		io.WriteString(c, "+PONG\r\n")
	}
	addr := evidenceListener(t, &tls.Config{Certificates: inf.TLS.Certificates}, serveRedis)
	host, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)
	policy := &testPolicyProvider{}
	e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, Provider: policy})
	e.tlsRoots = x509.NewCertPool()
	e.tlsRoots.AddCert(inf.Certificate())
	p := secrets.Profile{ID: "profile", Type: "Infisical", Method: "UniversalAuth", Endpoint: inf.URL, ClientIDEnv: "ALAUDA_INFISICAL_TEST_ID", ClientSecretEnv: "ALAUDA_INFISICAL_TEST_SECRET"}
	t.Setenv(p.ClientIDEnv, "fixture-id")
	t.Setenv(p.ClientSecretEnv, "fixture-bootstrap")
	target := Target{Check: &v1.HealthCheck{Id: "check", InstanceId: "instance", Type: ParseProviderType("redis"), TimeoutSeconds: 2, Metadata: map[string]string{"authenticationMode": "ExternalSecretProvider"}}, Address: host, Port: int32(n), EnvironmentID: "environment", ServiceID: "service"}
	entry := secrets.Entry{Provider: secrets.Provider{ID: "provider", Name: "Fixture", Profile: p.ID, Endpoint: inf.URL, Environment: "environment", Project: "project", ProviderEnvironment: "prod", Path: "/checks", Source: "Core", Enabled: true, Timeout: 2, Revision: 1}, Reference: secrets.Reference{ID: "ref", Name: "Redis", Role: "credential", ProviderID: "provider", Key: "MONITOR", Path: "/checks", ProviderEnvironment: "prod", Project: "project", Enabled: true, Revision: 1, Destination: secrets.Destination{Host: host, Port: n, Service: "service", Environment: "environment", Protocol: "redis", Source: "Core", Operation: "RedisPing"}}}
	entry.Reference.Approval = entry.Stamp(p)
	store := &credentialFixtureStore{entry: entry, binding: secrets.Binding{CheckID: "check", Revision: "approval", Configuration: CredentialFingerprint(target), CredentialID: "ref", CredentialStamp: entry.Reference.Approval}}
	e.SetCredentialRuntime(&CredentialRuntime{Store: store, Profiles: map[string]secrets.Profile{p.ID: p}, Adapters: map[string]secrets.Adapter{p.ID: secrets.NewInfisical(p, e.ProviderClient)}})
	ctx := secrets.WithAuthority(context.Background(), secrets.Authority{Actor: "fixture", Execute: true})
	run := func(ctx context.Context, expected, op string) {
		t.Helper()
		res := e.Execute(ctx, target)
		d := ResultDiagnostic(res)
		if d.Evidence.Code != expected || d.Evidence.Operational != op {
			t.Fatalf("expected %s/%s, got %+v", expected, op, d.Evidence)
		}
		if expected == "AuthenticationSucceeded" && (d.Evidence.Reachability != "Reachable" || d.Evidence.Protocol != "Detected" || d.Evidence.Outcome != "Passed") {
			t.Fatalf("incorrect authenticated evidence: %+v", d.Evidence)
		}
		raw, _ := json.Marshal([]any{res, store.events})
		for _, s := range []string{canary, "fixture-bootstrap", "fixture-session-token"} {
			if strings.Contains(string(raw), s) {
				t.Fatal("credential leaked into observations or audit")
			}
		}
	}
	run(context.Background(), "SecretAccessDenied", "Unknown")
	if reads.Load() != 0 || auths.Load() != 0 {
		t.Fatal("unauthorized operation contacted provider")
	}
	run(ctx, "AuthenticationSucceeded", "Healthy")
	scheduled := &scheduledCredentialResult{}
	NewMonitor(scheduled, e, MonitorConfig{}).executeScheduled(context.Background(), target)
	if scheduled.result == nil || ResultEvidence(scheduled.result).Operational != "Healthy" || auths.Load() != 2 {
		t.Fatal("scheduled execution did not use authenticated PING/PONG")
	}
	mode.Store(1)
	run(ctx, "SecretProviderUnavailable", "Unknown")
	if auths.Load() != 2 {
		t.Fatal("provider failure attempted service authentication")
	}
	mode.Store(2)
	run(ctx, "CredentialRejected", "Unknown")
	mode.Store(3)
	run(ctx, "OperationalCheckFailed", "Unhealthy")
	if logins.Load() != 1 {
		t.Fatal("unexpected renewal")
	}
	store.entry.Provider.Revision++
	before := reads.Load()
	run(ctx, "SecretBindingRevisionMismatch", "Unknown")
	if reads.Load() != before {
		t.Fatal("stale revision retrieved a value")
	}
	store.entry.Provider.Revision--
	e.tlsRoots = x509.NewCertPool()
	run(ctx, "TlsValidationFailed", "Unknown")
	if reads.Load() != before {
		t.Fatal("untrusted service retrieved credentials")
	}
	t.Run("explicit cleartext grant", func(t *testing.T) {
		securePort, originalEntry, originalBinding := target.Port, store.entry, store.binding
		t.Cleanup(func() {
			target.Port, store.entry, store.binding = securePort, originalEntry, originalBinding
			delete(target.Check.Metadata, TLSModeKey)
			e.cleartextGrants = nil
			e.SetCredentialRuntime(e.credentials)
		})
		clearAddr := evidenceListener(t, nil, serveRedis)
		_, clearPort, err := net.SplitHostPort(clearAddr)
		if err != nil {
			t.Fatal(err)
		}
		port, _ := strconv.Atoi(clearPort)
		target.Port = int32(port)
		target.Check.Metadata[TLSModeKey] = TLSDisabled
		store.entry.Reference.Destination.Port = port
		store.entry.Reference.Approval = store.entry.Stamp(p)
		store.binding.CredentialStamp = store.entry.Reference.Approval
		store.binding.Configuration = CredentialFingerprint(target)
		readsBefore := reads.Load()
		run(ctx, "PolicyDenied", "Unknown")
		if reads.Load() != readsBefore {
			t.Fatal("transport denial allowed secret resolution")
		}

		e.cleartextGrants = []CleartextCredentialGrant{{
			EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Host: target.Address,
			Port: target.Port, Protocol: "redis", ReferenceID: store.entry.Reference.ID,
			ReferenceRevision: store.entry.Reference.Revision,
		}}
		e.SetCredentialRuntime(e.credentials)
		e.tlsRoots.AddCert(inf.Certificate())
		mode.Store(0)
		run(ctx, "AuthenticationSucceeded", "Healthy")
		if reads.Load() != readsBefore+1 {
			t.Fatal("an explicitly granted check should read exactly one credential")
		}
	})
	before = reads.Load()
	target.Check.Metadata[OperationKey] = OperationConnect
	result := e.Execute(ctx, target)
	if result.Success || result.Metadata["reasonCode"] != "InvalidConfiguration" || reads.Load() != before {
		t.Fatal("contradictory objective did not fail closed")
	}
	target.Check.Metadata[OperationKey] = OperationRedis
	target.Source = "Agent"
	result = e.Execute(ctx, target)
	if result.Metadata["reasonCode"] != "AgentUnavailable" || reads.Load() != before {
		t.Fatal("Core executed on behalf of agent")
	}
}
