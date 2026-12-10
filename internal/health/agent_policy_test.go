package health

import (
	"context"
	"net/netip"
	"testing"
)

func TestAgentPolicyRequiresExplicitSourceAndFixedAddress(t *testing.T) {
	sc := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.109", Port: 5432, Protocol: "tcp"}, Source: "Agent", EnvironmentID: "dev", ServiceID: "postgres"}
	provider := &testPolicyProvider{}
	executor := NewPolicyExecutor(TargetPolicy{Networks: []string{"192.168.0.0/24"}, Provider: provider})
	rule := testRule()
	rule.Protocol = "tcp"
	for _, source := range []string{"Core", "*", "Agent"} {
		rule.Source = source
		provider.rules = []NetworkRule{rule}
		result, err := executor.EvaluatePolicy(context.Background(), sc)
		if err != nil || (result.Decision == "Allowed") != (source == "Agent") {
			t.Fatalf("source %s: %v %v", source, result.Decision, err)
		}
	}
	deny := rule
	deny.Source = "*"
	deny.Action = "Deny"
	provider.rules = append(provider.rules, deny)
	result, err := executor.EvaluatePolicy(context.Background(), sc)
	if err != nil || result.Decision != "Denied" {
		t.Fatal("wildcard deny was not enforced")
	}
	for _, host := range []string{"localhost", "redis.example", "127.0.0.1", "::ffff:127.0.0.1", "169.254.169.254", "fe80::1", "192.168.000.109"} {
		if AgentAddress(host) {
			t.Errorf("invalid fixed address accepted: %s", host)
		}
	}
}

func TestAgentPinnedHostnameAuthorizationNeverResolvesInCore(t *testing.T) {
	const pin = "192.168.0.109"
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "redis.cluster.test", Port: 5432, Protocol: "tcp"}, Source: "Agent", EnvironmentID: "dev", ServiceID: "postgres"}
	allow := testRule()
	allow.Protocol, allow.Source = "tcp", "Agent"
	allow.DestinationType, allow.Destination = "Hostname", scope.Host
	provider := &testPolicyProvider{rules: []NetworkRule{allow}}
	executor := NewPolicyExecutor(TargetPolicy{Networks: []string{"192.168.0.0/24"}, Provider: provider})
	executor.resolver = destinationResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("Core resolved an Agent destination")
		return nil, nil
	})
	static, err := executor.EvaluatePolicy(t.Context(), scope)
	if err != nil || static.Decision != "Indeterminate" || len(static.Addresses) != 0 {
		t.Fatalf("unexpected static result: %+v %v", static, err)
	}
	allowed, err := executor.EvaluateAgentPin(t.Context(), scope, pin)
	if err != nil || allowed.Decision != "Allowed" {
		t.Fatalf("address pin excluded: %+v %v", allowed, err)
	}
	deny := allow
	deny.ID, deny.Action, deny.Source = "address-deny", "Deny", "*"
	deny.DestinationType, deny.Destination = "CIDR", "192.168.0.0/25"
	provider.rules = append(provider.rules, deny)
	blocked, err := executor.EvaluateAgentPin(t.Context(), scope, pin)
	if err != nil || blocked.ReasonCode != "ExplicitDenyRule" {
		t.Fatalf("address pin bypassed explicit Deny: %+v %v", blocked, err)
	}
}
