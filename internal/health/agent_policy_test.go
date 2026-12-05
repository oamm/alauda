package health

import (
	"context"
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
