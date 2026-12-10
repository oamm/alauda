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
	authorization *NetworkAuthorization
	rules         []NetworkRule
	mode          string
	err           error
	calls         int
	onRead        func(int) []NetworkRule
}

func (p *testPolicyProvider) NetworkPolicy(context.Context) (PolicySnapshot, error) {
	p.calls++
	rules := p.rules
	if p.onRead != nil {
		rules = p.onRead(p.calls)
	}
	return PolicySnapshot{Version: "42", Rules: rules, DefaultAction: p.mode, Authorization: p.authorization}, p.err
}

func TestNetworkDefaultsAndEvaluationTrace(t *testing.T) {
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.109", Port: 5432, Protocol: "postgres"},
		EnvironmentID: "dev", ServiceID: "postgres", Source: "Core"}
	allow := testRule()
	deny := allow
	deny.ID, deny.Name, deny.Action = "deny", "Scoped denial", "Deny"
	for _, mode := range []string{"Deny", "Allow"} {
		for _, test := range []struct {
			name, destination, source, protocol, decision, reason string
			port                                                  int32
			rules                                                 []NetworkRule
			stage                                                 int
			status                                                string
		}{
			{"explicit allow", scope.Host, "Core", "postgres", "Allowed", "DestinationAllowed", 5432, []NetworkRule{allow}, traceAllow, "Passed"},
			{"deny before allow", scope.Host, "Core", "postgres", "Denied", "ExplicitDenyRule", 5432, []NetworkRule{allow, deny}, traceDeny, "Denied"},
			{"protected", "169.254.169.254", "Core", "postgres", "Denied", "ExplicitDenyRule", 5432, nil, traceProtected, "Denied"},
			{"outside ceiling", "192.168.1.109", "Core", "postgres", "Denied", "ExternalDeploymentDenied", 5432,
				[]NetworkRule{{ID: "wide", Action: "Allow", DestinationType: "CIDR", Destination: "192.168.0.0/16", Ports: "*", Protocol: "*", EnvironmentID: "*", ServiceID: "*", Source: "Core", Enabled: true}}, traceDeployment, "Denied"},
			{"port boundary", scope.Host, "Core", "postgres", "Denied", "PortNotAllowed", 5000, nil, traceDeployment, "Denied"},
			{"agent stays explicit", scope.Host, "Agent", "tcp", "Denied", "NoMatchingAllowRule", 5432, nil, traceDefault, "Denied"},
			{"provider grant stays explicit", scope.Host, "Core", "secret-provider-https", "Denied", "NoMatchingAllowRule", 5432, nil, traceAllow, "Denied"},
			{"hostname requires evidence", "db.example", "Core", "postgres", "Indeterminate", "ResolutionRequired", 5432, []NetworkRule{allow}, traceDeployment, "Indeterminate"},
		} {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				e := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{rules: test.rules, mode: mode}, BoundaryOnly: true,
					Networks: []string{"192.168.0.0/24"}, Ports: []int{5432}})
				resolver := &staticResolver{}
				e.resolver = resolver
				e.dialContext = func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("Policy evaluation dialed the network")
					return nil, nil
				}
				target := scope
				target.Host, target.Port, target.Source, target.Protocol = test.destination, test.port, test.source, test.protocol
				explanation, err := e.ExplainPolicy(t.Context(), target)
				decision, decisionErr := e.EvaluatePolicy(t.Context(), target)
				if err != nil || decisionErr != nil || explanation.Decision != test.decision || explanation.ReasonCode != test.reason ||
					explanation.Connectivity != "NotTested" || resolver.calls != 0 || decision.DiagnosticPolicy != explanation.DiagnosticPolicy {
					t.Fatalf("explanation=%+v shared decision=%+v err=%v", explanation, decision, err)
				}
				if policyStageByLayer(explanation.Trace, newPolicyTrace()[test.stage].Layer).Status != test.status {
					t.Fatalf("trace misrepresents the reached stage: %+v", explanation.Trace)
				}
				if test.stage == traceDeployment && test.status == "Denied" && policyStageByLayer(explanation.Trace, newPolicyTrace()[traceAllow].Layer).Status != "Not reached" {
					t.Fatal("a possible Allow was evaluated after deployment denial")
				}
			})
		}
		e := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{mode: mode}, BoundaryOnly: true, Networks: []string{"192.168.0.0/24"}})
		result, err := e.ExplainPolicy(t.Context(), scope)
		if err != nil || mode == "Allow" && result.ReasonCode != "NoMatchingAllowRule" || mode == "Deny" && result.ReasonCode != "NoMatchingAllowRule" {
			t.Fatalf("mode %s: %+v %v", mode, result, err)
		}
	}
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
		{"no local ceiling", "Allowed", "DestinationAllowed", func(_ *ConnectionScope, _ *NetworkRule, p *TargetPolicy) { p.Networks = nil }},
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
		{"deployment network", "Denied", "ExternalDeploymentDenied", func(_ *ConnectionScope, _ *NetworkRule, p *TargetPolicy) { p.Networks = []string{"10.0.0.0/8"} }},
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

func TestAbsentAllowIsRecheckedBeforeDial(t *testing.T) {
	provider := &testPolicyProvider{mode: "Deny"}
	rule := NetworkRule{ID: "temporary", Action: "Allow", DestinationType: "Hostname", Destination: "fixture.example", Protocol: "tcp", Ports: "443", EnvironmentID: "dev", ServiceID: "fixture", Source: "Core", Enabled: true}
	provider.onRead = func(read int) []NetworkRule {
		if read == 1 {
			return []NetworkRule{rule}
		}
		return nil
	}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider, BoundaryOnly: true, Networks: []string{"192.0.2.0/24"}})
	resolver := &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("192.0.2.10")}}
	e.resolver = resolver
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("execution dialed after the rule was revoked")
		return nil, nil
	}
	check := &v1.HealthCheck{Type: ParseProviderType("tcp"), TimeoutSeconds: 2}
	s := Target{Check: check, Address: "FIXTURE.EXAMPLE.", Port: 443, EnvironmentID: "dev", ServiceID: "fixture", Source: "Core"}
	result := ResultDiagnostic(e.Execute(t.Context(), s))
	if resolver.calls != 1 || result.Policy == nil || result.Policy.ReasonCode != "NoMatchingAllowRule" {
		t.Fatalf("did not recheck the rule after DNS: %+v", result)
	}
	if result.Target.Host != "fixture.example" {
		t.Fatalf("blocked observation did not record the normalized policy host: %+v", result.Target)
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

func policyStageByLayer(trace []PolicyStage, layer string) PolicyStage {
	for _, stage := range trace {
		if stage.Layer == layer {
			return stage
		}
	}
	return PolicyStage{}
}

func TestAgentDNSAliasesCannotBypassDeny(t *testing.T) {
	const requested = "sentinel.lynx"
	const expanded = "sentinel.lynx.fixture.local"
	const pin = "10.19.0.19"
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: requested, Port: 80, Protocol: "http"},
		EnvironmentID: "dev", ServiceID: "fixture", Source: "Agent"}
	grant := NetworkRule{ID: "allow", Name: "Allow pinned alias", Action: "Allow", Source: "Agent", Protocol: "http",
		DestinationType: "Hostname", Destination: expanded, Ports: "80", EnvironmentID: "dev", ServiceID: "fixture", Enabled: true}
	for _, tc := range []struct{ name, destination, kind, decision string }{
		{"approved expansion", "", "", "Allowed"},
		{"deny the original name", requested, "Hostname", "Denied"},
		{"deny the expanded name", expanded, "Hostname", "Denied"},
		{"deny the pinned address", pin, "IP", "Denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := []NetworkRule{grant}
			if tc.destination != "" {
				deny := grant
				deny.ID, deny.Action, deny.Destination, deny.DestinationType = "deny", "Deny", tc.destination, tc.kind
				rules = append(rules, deny)
			}
			executor := NewPolicyExecutor(TargetPolicy{
				Networks: []string{"10.19.0.0/24"}, Ports: []int{80}, Provider: localSnapshot{PolicySnapshot{Version: "1", Rules: rules}},
			})
			executor.resolver = destinationResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				t.Fatal("Agent preflight reached the Core resolver")
				return nil, nil
			})
			result, err := executor.EvaluateAgentDNS(t.Context(), scope, pin, expanded)
			if err != nil || result.Decision != tc.decision {
				t.Fatalf("got %s (%s), %v", result.Decision, result.ReasonCode, err)
			}
		})
	}
}
