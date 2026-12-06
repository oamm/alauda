package health

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

type testPolicyProvider struct {
	rules  []NetworkRule
	err    error
	calls  int
	onRead func(int) []NetworkRule
}

func (p *testPolicyProvider) NetworkPolicy(context.Context) (PolicySnapshot, error) {
	p.calls++
	rules := p.rules
	if p.onRead != nil {
		rules = p.onRead(p.calls)
	}
	return PolicySnapshot{Version: "42", Rules: rules}, p.err
}
func testRule() NetworkRule {
	return NetworkRule{ID: "rule", Name: "Scoped database", Justification: "Monitor registered database", Action: "Allow",
		DestinationType: "CIDR", Destination: "192.168.0.0/24", Ports: "5432,8000-8005", Protocol: "postgres", EnvironmentID: "dev", ServiceID: "postgres", Source: "Core", Enabled: true, Origin: "Custom"}
}

func TestManagedPolicyPrecedenceAndDimensions(t *testing.T) {
	for _, tc := range []struct {
		name, decision, reason string
		adjust                 func(*ConnectionScope, *NetworkRule, *TargetPolicy)
	}{
		{"explicit allow", "Allowed", "DestinationAllowed", nil},
		{"empty deployment ceiling", "Denied", "DeploymentNetworkDenied", func(_ *ConnectionScope, _ *NetworkRule, p *TargetPolicy) { p.Networks = nil }},
		{"default deny", "Denied", "NoMatchingAllowRule", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.Host = "1.1.1.1" }},
		{"mapped IPv4", "Allowed", "DestinationAllowed", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.Host = "::ffff:192.168.0.109" }},
		{"IPv6", "Allowed", "DestinationAllowed", func(c *ConnectionScope, r *NetworkRule, _ *TargetPolicy) {
			c.Host = "fd12::42"
			r.Destination = "fd12::/64"
		}},
		{"other port", "Denied", "NoMatchingAllowRule", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.Port = 5433 }},
		{"range", "Allowed", "DestinationAllowed", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.Port = 8004 }},
		{"other provider", "Denied", "NoMatchingAllowRule", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.Protocol = "tcp" }},
		{"other environment", "Denied", "NoMatchingAllowRule", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.EnvironmentID = "production" }},
		{"other service", "Denied", "NoMatchingAllowRule", func(c *ConnectionScope, _ *NetworkRule, _ *TargetPolicy) { c.ServiceID = "redis" }},
		{"expired", "Denied", "NoMatchingAllowRule", func(_ *ConnectionScope, r *NetworkRule, _ *TargetPolicy) {
			tm := time.Now().Add(-time.Second)
			r.ExpiresAt = &tm
		}},
		{"disabled", "Denied", "NoMatchingAllowRule", func(_ *ConnectionScope, r *NetworkRule, _ *TargetPolicy) { r.Enabled = false }},
		{"protected", "Denied", "ExplicitDenyRule", func(c *ConnectionScope, r *NetworkRule, _ *TargetPolicy) {
			c.Host = "::ffff:169.254.169.254"
			r.Destination = "169.254.0.0/16"
		}},
		{"deployment network", "Denied", "DeploymentNetworkDenied", func(_ *ConnectionScope, _ *NetworkRule, p *TargetPolicy) { p.Networks = []string{"10.0.0.0/8"} }},
		{"deployment port", "Denied", "PortNotAllowed", func(_ *ConnectionScope, _ *NetworkRule, p *TargetPolicy) { p.Ports = []int{443} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := testRule()
			c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.109", Port: 5432, Protocol: "postgres"}, EnvironmentID: "dev", ServiceID: "postgres", Source: "Core"}
			provider := &testPolicyProvider{}
			p := TargetPolicy{Provider: provider, BoundaryOnly: true, Networks: []string{"192.168.0.0/24", "fd12::/64", "1.1.1.1/32"}}
			if tc.adjust != nil {
				tc.adjust(&c, &rule, &p)
			}
			provider.rules = []NetworkRule{rule}
			executor := NewPolicyExecutor(p)
			resolver := &staticResolver{}
			executor.resolver = resolver
			got, err := executor.EvaluatePolicy(context.Background(), c)
			if err != nil || got.Decision != tc.decision || got.ReasonCode != tc.reason || got.Version != "42" || got.Connectivity != "NotTested" || resolver.calls != 0 {
				t.Fatalf("evaluation=%+v error=%v resolver_calls=%d", got, err, resolver.calls)
			}
		})
	}
}

func TestManagedPolicyDNSAndRevocation(t *testing.T) {
	check := &v1.HealthCheck{Type: ParseProviderType("postgres"), TimeoutSeconds: 5}
	scope := Target{Check: check, Address: "db.example", Port: 5432, EnvironmentID: "dev", ServiceID: "postgres", Source: "Core"}
	rule := testRule()
	deny := rule
	deny.ID, deny.Action, deny.Destination = "deny", "Deny", "192.168.0.110/32"
	provider := &testPolicyProvider{rules: []NetworkRule{rule, deny}}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider, BoundaryOnly: true, Networks: []string{"192.168.0.0/24"}})
	resolver := &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("192.168.0.109"), netip.MustParseAddr("192.168.0.110")}}
	e.resolver = resolver
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("denied execution reached the socket")
		return nil, nil
	}
	result := ResultDiagnostic(e.Execute(context.Background(), scope))
	if result.Policy.MatchedRuleID != "deny" || resolver.calls != 1 {
		t.Fatalf("diagnostic=%+v", result)
	}
	provider.calls = 0
	provider.onRead = func(call int) []NetworkRule {
		if call == 1 {
			return []NetworkRule{rule}
		}
		return nil
	}
	resolver.addresses = resolver.addresses[:1]
	result = ResultDiagnostic(e.Execute(context.Background(), scope))
	if result.Policy.ReasonCode != "NoMatchingAllowRule" {
		t.Fatalf("diagnostic=%+v", result)
	}
	provider.err = errors.New("storage unavailable")
	result = ResultDiagnostic(e.Execute(context.Background(), scope))
	if result.Policy.ReasonCode != "PolicyUnavailable" {
		t.Fatalf("diagnostic=%+v", result)
	}
	scope.Source = "Agent"
	result = ResultDiagnostic(e.Execute(context.Background(), scope))
	if result.ReasonCode != "AgentUnavailable" {
		t.Fatalf("diagnostic=%+v", result)
	}
}

func TestManagedRulesWithinDeploymentBoundary(t *testing.T) {
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.109", Port: 5432, Protocol: "postgres"}, EnvironmentID: "dev", ServiceID: "postgres", Source: "Core"}
	provider := &testPolicyProvider{}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider, Networks: []string{"192.168.0.0/24"}, BoundaryOnly: true})
	got, err := e.EvaluatePolicy(context.Background(), c)
	if err != nil || got.ReasonCode != "NoMatchingAllowRule" {
		t.Fatalf("boundary implicitly allowed the target: %+v %v", got, err)
	}
	provider.rules = []NetworkRule{testRule()}
	got, err = e.EvaluatePolicy(context.Background(), c)
	if err != nil || got.Decision != "Allowed" || got.Origin != "Custom" {
		t.Fatalf("scoped rule: %+v %v", got, err)
	}
	c.Port = 5433
	got, err = e.EvaluatePolicy(context.Background(), c)
	if err != nil || got.Decision != "Denied" {
		t.Fatalf("unlisted port: %+v %v", got, err)
	}
}
