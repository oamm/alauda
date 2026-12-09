package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"

	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func executeEvidence(t *testing.T, e *Executor, address, provider, objective string, metadata map[string]string) *Diagnostic {
	t.Helper()
	host, raw, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatal(err)
	}
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadata[ObjectiveKey] = objective
	result := e.Execute(context.Background(), Target{Check: &v1.HealthCheck{Type: ParseProviderType(provider), TimeoutSeconds: 1, Metadata: metadata}, Address: host, Port: int32(port), Source: "Core"})
	d := ResultDiagnostic(result)
	if d == nil || d.Evidence == nil {
		t.Fatalf("missing evidence: %v", result)
	}
	return d
}

func evidenceListener(t *testing.T, secure *tls.Config, handler func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if secure != nil {
		l = tls.NewListener(l, secure)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); handler(conn) }()
		}
	}()
	t.Cleanup(func() { l.Close(); <-stopped })
	return l.Addr().String()
}

func TestCredentiallessRedisEvidence(t *testing.T) {
	fixtures := []struct {
		name, response, objective, outcome, protocol, operational string
		auth                                                      bool
	}{
		{"PONG", "+PONG\r\n", OperationalObjective, "Passed", "Detected", "Healthy", false},
		{"NOAUTH protocol", "-NOAUTH Authentication required.\r\n", ProtocolObjective, "Passed", "Detected", "Unknown", true},
		{"NOAUTH operational", "-NOAUTH Authentication required.\r\n", OperationalObjective, "Unknown", "Detected", "Unknown", true},
		{"Authentication-like text", "AuthenticationRequired\r\n", ProtocolObjective, "Failed", "NotDetected", "Unknown", false},
		{"Malformed response", "-NOAUTH Authentication required.\n", ProtocolObjective, "Failed", "NotDetected", "Unknown", false},
	}
	for _, f := range fixtures {
		t.Run(f.name, func(t *testing.T) {
			addr := evidenceListener(t, nil, func(conn net.Conn) {
				var input [14]byte
				if _, err := io.ReadFull(conn, input[:]); err != nil || string(input[:]) != "*1\r\n$4\r\nPING\r\n" {
					t.Errorf("unexpected Redis operation")
				}
				_, _ = io.WriteString(conn, f.response)
			})
			d := executeEvidence(t, NewExecutor(nil), addr, "redis", f.objective, map[string]string{"tls": "false"})
			e := d.Evidence
			if e.Outcome != f.outcome || e.Protocol != f.protocol || e.Operational != f.operational || e.AuthenticationRequired != f.auth ||
				e.Reachability != "Reachable" || slices.Contains(e.Capabilities, "TLS") || slices.Contains(e.Capabilities, "DNS") {
				t.Fatalf("unexpected evidence: %+v", e)
			}
			if f.auth && (e.Level != "Protocol" || d.Stages[stageProtocol].Status != "Passed" || d.Stages[stageOperational].Status != "NotExecuted") {
				t.Fatalf("stages: %+v", d.Stages)
			}
		})
	}
}

func TestCredentiallessRedisTrustedTLS(t *testing.T) {
	reference := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer reference.Close()
	var commands atomic.Int32
	addr := evidenceListener(t, &tls.Config{Certificates: reference.TLS.Certificates, MinVersion: tls.VersionTLS12}, func(conn net.Conn) {
		var input [14]byte
		if _, err := io.ReadFull(conn, input[:]); err != nil {
			return
		}
		commands.Add(1)
		_, _ = io.WriteString(conn, "-NOAUTH Authentication required.\r\n")
	})
	e := NewExecutor(nil)
	d := executeEvidence(t, e, addr, "redis", ProtocolObjective, nil)
	if d.Evidence.Outcome != "Failed" || d.Evidence.Reachability != "Reachable" || slices.Contains(d.Evidence.Capabilities, "TLS") || commands.Load() != 0 {
		t.Fatalf("untrusted TLS: %+v", d)
	}
	e.tlsRoots = x509.NewCertPool()
	e.tlsRoots.AddCert(reference.Certificate())
	secure := executeEvidence(t, e, addr, "redis", SecureObjective, nil)
	if secure.Evidence.Outcome != "Passed" || secure.Evidence.Level != "TLS" || commands.Load() != 0 {
		t.Fatalf("secure only: %+v", secure)
	}
	d = executeEvidence(t, e, addr, "redis", ProtocolObjective, nil)
	if d.Evidence.Outcome != "Passed" || !slices.Equal(d.Evidence.Capabilities, []string{"TCP", "TLS", "Protocol"}) || !d.Evidence.AuthenticationRequired || commands.Load() != 1 {
		t.Fatalf("trusted TLS: %+v", d)
	}
}

func TestHTTPEvidenceDistinguishesAccessAndOperationalFailures(t *testing.T) {
	for _, f := range []struct {
		code                         int
		reason, operational, outcome string
	}{
		{401, "AuthenticationRequired", "Unknown", "Unknown"},
		{403, "AuthorizationDenied", "Unknown", "Unknown"},
		{500, "UnexpectedHttpStatus", "Unhealthy", "Failed"},
	} {
		t.Run(strconv.Itoa(f.code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(f.code) }))
			defer srv.Close()
			address := srv.Listener.Addr().String()
			d := executeEvidence(t, NewExecutor(nil), address, "http", OperationalObjective, nil)
			if d.Evidence.Code != f.reason || d.Evidence.Operational != f.operational || d.Evidence.Protocol != "Detected" || d.Evidence.Outcome != f.outcome {
				t.Fatalf("operational: %+v", d)
			}
			d = executeEvidence(t, NewExecutor(nil), address, "http", ProtocolObjective, nil)
			if d.Evidence.Outcome != "Passed" || d.Evidence.Operational != f.operational {
				t.Fatalf("protocol: %+v", d)
			}
		})
	}
}

func TestEvidenceMaintainsPolicyAndNetworkBoundaries(t *testing.T) {
	for _, objective := range []string{NetworkObjective, SecureObjective, ProtocolObjective, OperationalObjective} {
		t.Run(objective, func(t *testing.T) {
			e := fixturePolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{}})
			e.dialContext = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("denied check dialed")
				return nil, nil
			}
			d := executeEvidence(t, e, "127.0.0.1:43210", "redis", objective, nil)
			if d.Evidence.Reachability != "Blocked" || d.Evidence.Outcome != "Blocked" || d.Evidence.Operational != "Unknown" {
				t.Fatalf("policy: %+v", d)
			}
			e = NewExecutor(nil)
			e.dialContext = func(context.Context, string, string) (net.Conn, error) { return nil, syscall.ECONNREFUSED }
			d = executeEvidence(t, e, "127.0.0.1:43210", "redis", objective, nil)
			if d.Evidence.Outcome != "Failed" || d.Evidence.Reachability != "Unreachable" || d.Evidence.Operational != "Unknown" {
				t.Fatalf("refusal: %+v", d)
			}
		})
	}
	e := NewExecutor(nil)
	e.resolver = &staticResolver{}
	d := executeEvidence(t, e, "redis.example:43210", "redis", ProtocolObjective, nil)
	if d.Evidence.Outcome != "Failed" || d.Evidence.Code != "DnsResolutionFailed" || len(d.Evidence.Capabilities) != 0 {
		t.Fatalf("DNS: %+v", d)
	}
	e.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	addr := evidenceListener(t, nil, func(remote net.Conn) {
		var data [14]byte
		_, _ = io.ReadFull(remote, data[:])
		_, _ = io.WriteString(remote, "+PONG\r\n")
	})
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	d = executeEvidence(t, e, "redis.example:"+port, "redis", ProtocolObjective, map[string]string{"tls": "false"})
	if !slices.Equal(d.Evidence.Capabilities, []string{"DNS", "TCP", "Protocol", "Operational"}) {
		t.Fatalf("pinned DNS: %+v", d)
	}
}

func TestLegacyHealthEvidencePreservesExistingStatus(t *testing.T) {
	addr := evidenceListener(t, nil, func(conn net.Conn) {
		var data [14]byte
		_, _ = io.ReadFull(conn, data[:])
		_, _ = io.WriteString(conn, "-NOAUTH Authentication required.\r\n")
	})
	d := executeEvidence(t, NewExecutor(nil), addr, "redis", "", map[string]string{"tls": "false"})
	if d.HealthStatus != "Unknown" || d.ExecutionStatus != "Blocked" || d.VerificationLevel != "TCP" || d.Evidence.Level != "Protocol" || d.Evidence.Objective != LegacyObjective {
		t.Fatalf("legacy: %+v", d)
	}
}

func TestOperationalTimeoutPreservesHTTPProtocolEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	d := executeEvidence(t, NewExecutor(nil), srv.Listener.Addr().String(), "http", OperationalObjective, map[string]string{"expectedBody": "ready"})
	if d.Evidence.Protocol != "Detected" || d.Evidence.Outcome != "Failed" || d.Evidence.Operational != "Unknown" ||
		d.Stages[stageOperational].Status != "Timeout" {
		t.Fatalf("operational timeout: %+v stages=%+v", d.Evidence, d.Stages)
	}
}

func TestTLSHandshakeFailureDoesNotRunTheApplicationProtocol(t *testing.T) {
	address := evidenceListener(t, nil, func(conn net.Conn) {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		var clientHello [5]byte
		_, _ = io.ReadFull(conn, clientHello[:])
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\n\r\n")
	})
	d := executeEvidence(t, NewExecutor(nil), address, "redis", ProtocolObjective, nil)
	if d.Evidence.Reachability != "Reachable" || d.Evidence.Outcome != "Failed" || d.Evidence.TLSValidation != "Failed" ||
		d.Evidence.Protocol != "Unknown" || d.Evidence.Code != "TlsHandshakeFailed" || !slices.Equal(d.Evidence.Capabilities, []string{"TCP"}) {
		t.Fatalf("TLS failure: %+v", d.Evidence)
	}
}

// NewExecutor supports controlled in-process fixtures. Server wiring uses NewPolicyExecutor.
func NewExecutor(_ *http.Client) *Executor {
	return fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.0/8", "::1/128"}})
}

// Protocol fixtures opt in to the exact test networks. Production constructors
// never turn a configured network boundary into a monitoring grant.
func fixturePolicyExecutor(policy TargetPolicy) *Executor {
	if !policy.BoundaryOnly && len(policy.Networks) != 0 {
		var rules []NetworkRule
		for _, prefix := range policy.Networks {
			rules = append(rules, NetworkRule{ID: prefix, Name: "Protocol fixture", Action: "Allow", DestinationType: "CIDR", Destination: prefix, Ports: All, Protocol: All, EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true})
		}
		if policy.Provider == nil {
			policy.Provider = localSnapshot{PolicySnapshot{Version: "fixture", Rules: rules}}
		} else if p, ok := policy.Provider.(*testPolicyProvider); ok && len(p.rules) == 0 {
			p.rules = rules
		}
	}
	return NewPolicyExecutor(policy)
}
