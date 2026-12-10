package health

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
)

func localTestPolicy(port int) LocalPolicy {
	return LocalPolicy{Identity: uuid.NewString(), Networks: []string{"127.0.0.1/32"}, TimeoutSeconds: 2, Definition: LocalDefinition{ID: uuid.NewString(), Environment: uuid.NewString(), Service: uuid.NewString(), Host: "127.0.0.1", Port: port, Protocol: "tcp", Objective: LocalTCPVerification}}
}
func localJob(e *LocalExecution) LocalRequest {
	return LocalRequest{LocalRevisions: e.Revisions(), ID: uuid.NewString(), ExecutorID: e.identity, ConfigurationID: e.target.Check.Id, Deadline: time.Now().Add(time.Second)}
}

func TestLocalExecutionDirectTargetUsesInstalledBoundary(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	policy := localTestPolicy(listener.Addr().(*net.TCPAddr).Port)
	policy.Definition.Service = ""
	executor, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	result, err := executor.Run(t.Context(), localJob(executor))
	if err != nil || ResultEvidence(result).Outcome != "Passed" || ResultEvidence(result).Operational != "NotApplicable" {
		t.Fatalf("standalone TCP evidence: %v %v", result, err)
	}
}

func TestLocalExecutionRejectsBeforeDial(t *testing.T) {
	policy := localTestPolicy(443)
	for _, change := range []func(*LocalPolicy){
		func(p *LocalPolicy) { p.Networks = nil }, func(p *LocalPolicy) { p.Networks = []string{"::/0"} }, func(p *LocalPolicy) { p.Definition.Protocol = "redis" },
		func(p *LocalPolicy) { p.Definition.Objective = "OperationalHealth" }, func(p *LocalPolicy) { p.Identity = "" }, func(p *LocalPolicy) { p.Definition.Host = "metadata.google.internal" },
	} {
		p := policy
		change(&p)
		if _, err := NewLocalExecution(p); err == nil {
			t.Fatal("invalid local policy accepted")
		}
	}
	e, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	e.engine.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("unauthorized operation reached dialer")
		return nil, nil
	}
	for _, change := range []func(*LocalRequest){
		func(j *LocalRequest) { j.ExecutorID = uuid.NewString() }, func(j *LocalRequest) { j.ConfigurationID = uuid.NewString() }, func(j *LocalRequest) { j.Configuration = "stale" },
		func(j *LocalRequest) { j.Policy = "stale" }, func(j *LocalRequest) { j.Deadline = time.Now().Add(-time.Second) }, func(j *LocalRequest) { j.Deadline = time.Now().Add(time.Hour) },
	} {
		j := localJob(e)
		change(&j)
		if _, err := e.Run(t.Context(), j); err == nil {
			t.Fatal("invalid job accepted")
		}
	}
	changed := policy
	changed.Definition.Port++
	updated, err := NewLocalExecution(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = updated.Run(t.Context(), localJob(e)); err == nil {
		t.Fatal("old job survived target change")
	}
	outside := policy
	outside.Networks = []string{"192.168.99.0/24"}
	confined, err := NewLocalExecution(outside)
	if err != nil {
		t.Fatal(err)
	}
	confined.engine.dialContext = e.engine.dialContext
	res, err := confined.Run(t.Context(), localJob(confined))
	if err != nil || ResultEvidence(res).Outcome != "Blocked" || ResultEvidence(res).Operational != "Unknown" {
		t.Fatalf("local ceiling result %v %v", res, err)
	}
}

func TestLocalExecutionResolvesOnlyTheInstalledPin(t *testing.T) {
	const host = "redis.cluster.test"
	for _, tc := range []struct {
		name, cidr, pin string
		answers         []string
		dial            bool
	}{
		{"IPv4", "10.0.0.0/8", "10.20.30.40", []string{"10.20.30.40"}, true},
		{"IPv6", "fd00::/8", "fd00::42", []string{"fd00::42"}, true},
		{"different address inside ceiling", "10.0.0.0/8", "10.20.30.40", []string{"10.20.30.40", "10.20.30.41"}, false},
		{"mixed families", "10.0.0.0/8", "10.20.30.40", []string{"10.20.30.40", "fd00::42"}, false},
		{"protected answer", "10.0.0.0/8", "10.20.30.40", []string{"10.20.30.40", "169.254.169.254"}, false},
		{"no answer", "10.0.0.0/8", "10.20.30.40", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := localTestPolicy(443)
			policy.Networks = []string{tc.cidr}
			policy.Definition.Host, policy.Definition.HostPin = host, tc.pin
			executor, err := NewLocalExecution(policy)
			if err != nil {
				t.Fatal(err)
			}
			var lookups, dials int
			executor.engine.resolver = destinationResolverFunc(func(_ context.Context, family, name string) ([]netip.Addr, error) {
				lookups++
				if family != "ip" || name != host+"." {
					t.Fatalf("lookup %s %s", family, name)
				}
				answers := make([]netip.Addr, 0, len(tc.answers))
				for _, ip := range tc.answers {
					answers = append(answers, netip.MustParseAddr(ip))
				}
				return answers, nil
			})
			executor.engine.dialContext = func(_ context.Context, network, target string) (net.Conn, error) {
				dials++
				if !tc.dial || network != "tcp" || target != net.JoinHostPort(tc.pin, "443") {
					t.Fatalf("unexpected dial %s %s", network, target)
				}
				return nil, syscall.ECONNREFUSED
			}
			job := localJob(executor)
			stale := job
			stale.Configuration = localTestPolicy(443).Definition.Revision()
			if _, err := executor.Run(t.Context(), stale); err == nil || lookups != 0 {
				t.Fatal("stale execution grant reached DNS")
			}
			result, err := executor.Run(t.Context(), job)
			if err != nil || lookups != 1 || (dials == 1) != tc.dial {
				t.Fatalf("dials=%d lookups=%d result=%v err=%v", dials, lookups, result, err)
			}
			if len(tc.answers) > 0 && !tc.dial && ResultEvidence(result).Outcome != "Blocked" {
				t.Fatal("unexpected DNS answer did not block the entire operation")
			}
		})
	}
}

func TestLocalTLSCancellationAndDeadlineReleaseCapacity(t *testing.T) {
	for _, cancelEarly := range []bool{true, false} {
		func() {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			p := localTestPolicy(ln.Addr().(*net.TCPAddr).Port)
			p.Definition.Protocol = "tls"
			p.Definition.Objective = LocalTLSVerification
			e, err := NewLocalExecution(p)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			j := localJob(e)
			done := make(chan struct{})
			var outcome string
			go func() {
				defer close(done)
				res, err := e.Run(ctx, j)
				if err != nil {
					t.Error(err)
					return
				}
				outcome = ResultEvidence(res).Outcome
			}()
			ln.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second))
			conn, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if cancelEarly {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("worker did not stop")
			}
			if outcome == "Passed" || len(e.engine.global) != 0 || len(e.engine.active) != 0 {
				t.Fatalf("outcome=%s capacity held", outcome)
			}
		}()
	}
}

func TestEmptyExecutorAndBroadNetworkDoNotImplicitlyGrantAccess(t *testing.T) {
	for _, tc := range []struct {
		policy TargetPolicy
		host   string
	}{
		{TargetPolicy{}, "203.0.113.5"}, {TargetPolicy{Networks: []string{"0.0.0.0/0"}}, "127.0.0.1"},
	} {
		e := NewPolicyExecutor(tc.policy)
		s := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: tc.host, Port: 443, Protocol: "tcp"}, EnvironmentID: "env", ServiceID: "svc", Source: "Core"}
		d, err := e.EvaluatePolicy(t.Context(), s)
		if err != nil || d.Decision != "Denied" {
			t.Fatalf("unexpected authorization: %+v %v", d, err)
		}
	}
}

func TestLocalHTTPUsesInstalledMethodPathAndStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/ready" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected HTTP method, path or credentials")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	policy := localTestPolicy(server.Listener.Addr().(*net.TCPAddr).Port)
	policy.Definition.Protocol = "http"
	policy.Definition.Objective = LocalHTTPVerification
	policy.Definition.Path, policy.Definition.Method, policy.Definition.Status = "/ready", "HEAD", "204"
	executor, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	result, err := executor.Run(t.Context(), localJob(executor))
	if err != nil || ResultEvidence(result).Outcome != "Passed" {
		t.Fatalf("HTTP result: %v, %v", result, err)
	}

	policy.Definition.Method = "POST"
	if _, err := NewLocalExecution(policy); err == nil {
		t.Fatal("write operation accepted in installed policy")
	}
}

func TestLocalAgentResolvesApprovedQualifiedName(t *testing.T) {
	policy := localTestPolicy(443)
	policy.Networks = []string{"10.0.0.0/8"}
	policy.Definition.Host = "sentinel.lynx"
	policy.Definition.HostPin = "10.20.30.40"
	policy.Definition.DNSName = "sentinel.lynx.fixture.local"
	executor, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	executor.engine.resolver = destinationResolverFunc(func(_ context.Context, family, name string) ([]netip.Addr, error) {
		if family != "ip" || name != policy.Definition.DNSName+"." {
			t.Fatalf("unapproved lookup %s %s", family, name)
		}
		return []netip.Addr{netip.MustParseAddr(policy.Definition.HostPin)}, nil
	})
	dialed := false
	executor.engine.dialContext = func(_ context.Context, _, address string) (net.Conn, error) {
		dialed = address == "10.20.30.40:443"
		return nil, syscall.ECONNREFUSED
	}
	_, err = executor.Run(t.Context(), localJob(executor))
	if err != nil || !dialed {
		t.Fatalf("approved DNS address did not reach transport: %v", err)
	}
	policy.Definition.DNSName = "other.fixture.local"
	if _, err := NewLocalExecution(policy); err == nil {
		t.Fatal("unrelated DNS name accepted")
	}
}

func TestLocalHTTPSRequiresTrustedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("HTTPS request reached the handler before certificate verification")
	}))
	defer server.Close()
	policy := localTestPolicy(server.Listener.Addr().(*net.TCPAddr).Port)
	policy.Definition.Protocol, policy.Definition.Objective = "https", LocalHTTPVerification
	executor, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	result, err := executor.Run(t.Context(), localJob(executor))
	if err != nil || ResultEvidence(result).Outcome == "Passed" || ResultEvidence(result).TLSValidation != "Failed" {
		t.Fatalf("untrusted certificate result: %v, %v", result, err)
	}
}

func TestAgentCatalogDNSUsesInstalledResolver(t *testing.T) {
	policy := localTestPolicy(80)
	dns := LocalDefinition{ID: uuid.NewString(), Environment: policy.Definition.Environment,
		Host: "sentinel.fixture", Protocol: "dns", Objective: LocalDNSVerification}
	policy.Definitions = []LocalDefinition{dns}
	executor, err := NewLocalExecutionFor(policy, dns.ID)
	if err != nil {
		t.Fatal(err)
	}
	executor.engine.resolver = destinationResolverFunc(func(_ context.Context, family, name string) ([]netip.Addr, error) {
		if family != "ip4" || name != "sentinel.fixture." {
			t.Fatalf("unexpected DNS lookup %s %s", family, name)
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	})
	executor.engine.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("DNS-only lease dialed the destination")
		return nil, nil
	}
	result, err := executor.Run(t.Context(), localJob(executor))
	if err != nil || ResultEvidence(result).Outcome != "Passed" || ResultEvidence(result).Level != "DNS" {
		t.Fatalf("DNS observation failed: %v, %v", result, err)
	}
	stale := localJob(executor)
	stale.Configuration = policy.Definition.Revision()
	if _, err := executor.Run(t.Context(), stale); err == nil {
		t.Fatal("DNS execution accepted the TCP definition revision")
	}
}
