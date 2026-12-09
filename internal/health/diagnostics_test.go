package health

import (
	"context"
	"io"
	"net"
	"net/netip"
	"syscall"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestDiagnosticPolicyStopsBeforeSocket(t *testing.T) {
	for _, test := range []struct {
		name, host, reason, dns string
		policy                  TargetPolicy
		answers                 []netip.Addr
	}{
		{"private match required", "192.168.0.109", "NoMatchingAllowRule", "NotApplicable", TargetPolicy{BoundaryOnly: true, Networks: []string{"192.168.0.109/32"}}, nil},
		{"metadata denied despite allow", "169.254.169.254", "ExplicitDenyRule", "NotApplicable", TargetPolicy{Networks: []string{"169.254.169.254/32"}}, nil},
		{"mapped addresses normalized", "::ffff:169.254.169.254", "ExplicitDenyRule", "NotApplicable", TargetPolicy{}, nil},
		{"port denied before DNS", "db.example", "PortNotAllowed", "NotExecuted", TargetPolicy{Networks: []string{"127.0.0.1/32"}, Ports: []int{443}}, nil},
		{"metadata name denied before DNS", "metadata.google.internal", "ExplicitDenyRule", "NotExecuted", TargetPolicy{}, nil},
		{"all answers must pass", "db.example", "ExternalDeploymentDenied", "Passed", TargetPolicy{Networks: []string{"127.0.0.1/32"}}, []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.0.109")}},
		{"invalid policy fails closed", "db.example", "PolicyConfigurationError", "NotExecuted", TargetPolicy{Networks: []string{"invalid"}}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := fixturePolicyExecutor(test.policy)
			resolver := &staticResolver{addresses: test.answers}
			e.resolver = resolver
			e.dialContext = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("denied target reached dial")
				return nil, nil
			}
			check := &v1.HealthCheck{Type: ParseProviderType("postgres"), TimeoutSeconds: 5}
			got := ResultDiagnostic(e.Execute(context.Background(), Target{Check: check, Address: test.host, Port: 5432}))
			level := "None"
			if test.dns == "Passed" {
				level = "DNS"
			}
			if got == nil || got.HealthStatus != "Unknown" || got.ExecutionStatus != "Blocked" || got.Policy == nil || got.Policy.ReasonCode != test.reason || got.NetworkLatencyMS != nil || got.VerificationLevel != level || got.NetworkReachability != "NotVerified" {
				t.Fatalf("unexpected diagnostic: %+v", got)
			}
			if got.Stages[stageDNS].Status != test.dns || got.Stages[stageTCP].Status != "NotExecuted" || got.Stages[stageProtocol].Status != "NotExecuted" || (resolver.calls > 0) != (test.dns == "Passed") {
				t.Fatalf("unexpected stages: %+v, resolver calls %d", got.Stages, resolver.calls)
			}
		})
	}
}

func TestDiagnosticSeparatesNetworkAndProtocol(t *testing.T) {
	for _, test := range []struct{ response, execution, reason, verify string }{
		{"+PONG\r\n", "Passed", "Success", "Operational"},
		{"+unexpected\r\n", "Failed", "ProtocolMismatch", "TCP"},
	} {
		t.Run(test.reason, func(t *testing.T) {
			result := testProtocol(t, "redis", map[string]string{TLSModeKey: TLSDisabled}, func(conn net.Conn) {
				if _, err := io.ReadFull(conn, make([]byte, len("*1\r\n$4\r\nPING\r\n"))); err != nil {
					t.Error(err)
					return
				}
				_, _ = io.WriteString(conn, test.response)
			})
			diagnostic := ResultDiagnostic(result)
			if diagnostic.NetworkReachability != "Reachable" || diagnostic.NetworkLatencyMS == nil || diagnostic.Stages[stageTCP].Status != "Passed" || diagnostic.ExecutionStatus != test.execution || diagnostic.ReasonCode != test.reason || diagnostic.VerificationLevel != test.verify {
				t.Fatalf("diagnostic: %+v", diagnostic)
			}
		})
	}
}

func TestDiagnosticFailedAndSkippedStages(t *testing.T) {
	for _, test := range []struct {
		name, host, source, reason string
		err                        error
		tcp                        string
	}{
		{"refused", "127.0.0.1", "Core", "ConnectionRefused", syscall.ECONNREFUSED, "Failed"},
		{"timeout", "127.0.0.1", "Core", "ConnectionTimeout", context.DeadlineExceeded, "Timeout"},
		{"network", "127.0.0.1", "Core", "NetworkUnreachable", syscall.ENETUNREACH, "Failed"},
		{"cancel", "127.0.0.1", "Core", "ExecutionCancelled", context.Canceled, "Cancelled"},
		{"DNS", "db.example", "Core", "DnsResolutionFailed", nil, "NotExecuted"},
		{"agent", "127.0.0.1", "Agent", "AgentUnavailable", nil, "NotExecuted"},
		{"configuration", "invalid:host", "Core", "InvalidConfiguration", nil, "NotExecuted"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := NewExecutor(nil)
			e.resolver = &staticResolver{}
			e.dialContext = func(context.Context, string, string) (net.Conn, error) {
				if test.err == nil {
					t.Fatal("skipped stage reached socket")
				}
				return nil, test.err
			}
			got := ResultDiagnostic(e.Execute(context.Background(), Target{Check: &v1.HealthCheck{Type: ParseProviderType("postgres"), TimeoutSeconds: 5}, Address: test.host, Port: 5432, Source: test.source}))
			if got.ReasonCode != test.reason || got.Stages[stageTCP].Status != test.tcp || got.Stages[stageProtocol].Status != "NotExecuted" || got.NetworkLatencyMS != nil {
				t.Fatalf("diagnostic: %+v", got)
			}
		})
	}
}
