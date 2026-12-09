package health

import (
	"context"
	"github.com/company/service-registry/internal/secrets"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestProviderScopeAndSharedEvaluator(t *testing.T) {
	future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	base := NetworkRule{ID: "provider", Name: "Provider", Action: "Allow", DestinationType: "IP", Destination: "192.168.0.109", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	for _, tc := range []struct {
		name   string
		modify func(*NetworkRule)
		reason string
	}{
		{"global", func(*NetworkRule) {}, "DestinationAllowed"},
		{"environment", func(r *NetworkRule) { r.EnvironmentID = "dev" }, "DestinationAllowed"},
		{"wrong environment", func(r *NetworkRule) { r.EnvironmentID = "prod" }, "NoMatchingAllowRule"},
		{"generic https", func(r *NetworkRule) { r.Protocol = "https" }, "NoMatchingAllowRule"},
		{"historical protocol wildcard", func(r *NetworkRule) { r.Protocol = All }, "NoMatchingAllowRule"},
		{"historical source wildcard", func(r *NetworkRule) { r.Source = All }, "NoMatchingAllowRule"},
		{"agent source", func(r *NetworkRule) { r.Source = "Agent" }, "NoMatchingAllowRule"},
		{"service scoped", func(r *NetworkRule) { r.ServiceID = "unrelated-service" }, "NoMatchingAllowRule"},
		{"disabled", func(r *NetworkRule) { r.Enabled = false }, "NoMatchingAllowRule"},
		{"expired", func(r *NetworkRule) { r.ExpiresAt = &past }, "NoMatchingAllowRule"},
		{"unexpired", func(r *NetworkRule) { r.ExpiresAt = &future }, "DestinationAllowed"},
		{"port mismatch", func(r *NetworkRule) { r.Ports = "8443" }, "NoMatchingAllowRule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := base
			tc.modify(&rule)
			provider := &testPolicyProvider{rules: []NetworkRule{rule}}
			e := NewPolicyExecutor(TargetPolicy{Provider: provider, Networks: []string{"192.168.0.0/24"}})
			e.dialContext = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("policy-only evaluation dialed")
				return nil, nil
			}
			p := secrets.Provider{Profile: secrets.RuntimeProfileID, Endpoint: "https://192.168.0.109", Environment: "dev"}
			for _, endpoint := range []string{"https://192.168.0.109", "https://192.168.0.109:443"} {
				p.Endpoint = endpoint
				d, err := e.ExplainProviderPolicy(t.Context(), p)
				if err != nil || d.ReasonCode != tc.reason || d.ServiceID != "" {
					t.Fatalf("provider decision: %+v %v", d, err)
				}
				scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.109", Port: 443, Protocol: "secret-provider-https"}, EnvironmentID: "dev", Source: "Core"}
				direct, err := e.ExplainPolicy(t.Context(), scope)
				if err != nil || direct.DiagnosticPolicy != d.DiagnosticPolicy {
					t.Fatalf("evaluator diverged: %+v %v", direct, err)
				}
				if (e.CheckProviderPolicy(t.Context(), p) == nil) != (d.Decision != "Denied") {
					t.Fatal("configuration validation diverged")
				}
				runtime := e.evaluate(scope, netip.MustParseAddr(scope.Host), PolicySnapshot{Rules: provider.rules}, time.Now())
				if runtime.DiagnosticPolicy.Decision != d.Decision || runtime.ReasonCode != d.ReasonCode {
					t.Fatal("runtime diverged")
				}
			}
			provider.rules = nil
			d, _ := e.ExplainProviderPolicy(t.Context(), p)
			if d.Decision != "Denied" {
				t.Fatal("policy update retained stale authorization")
			}
		})
	}
	for _, tc := range []struct {
		name, host string
		networks   []string
		ports      []int
		deny       bool
		reason     string
	}{
		{"deny precedence", "192.168.0.109", []string{"192.168.0.0/24"}, nil, true, "ExplicitDenyRule"},
		{"explicit rule without boundary", "192.168.0.109", nil, nil, false, "DestinationAllowed"},
		{"outside deployment", "192.168.0.109", []string{"10.0.0.0/8"}, nil, false, "ExternalDeploymentDenied"},
		{"deployment ports", "192.168.0.109", []string{"192.168.0.0/24"}, []int{8443}, false, "PortNotAllowed"},
		{"protected", "169.254.169.254", []string{"0.0.0.0/0"}, nil, false, "ExplicitDenyRule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allow := base
			allow.Destination = tc.host
			rules := []NetworkRule{allow}
			if tc.deny {
				deny := allow
				deny.ID = "deny"
				deny.Action = "Deny"
				deny.Protocol = "https"
				rules = append(rules, deny)
			}
			e := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{rules: rules}, Networks: tc.networks, Ports: tc.ports})
			d, err := e.ExplainProviderPolicy(t.Context(), secrets.Provider{Profile: secrets.RuntimeProfileID, Endpoint: "https://" + tc.host, Environment: "dev"})
			if err != nil || (d.Decision == "Allowed") != (tc.reason == "DestinationAllowed") || d.ReasonCode != tc.reason {
				t.Fatalf("%+v %v", d, err)
			}
		})
	}
}

func TestProviderResolvedAddressDiagnostic(t *testing.T) {
	rule := NetworkRule{ID: "global", Action: "Allow", DestinationType: "Hostname", Destination: "vault.example.test", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	e := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{rules: []NetworkRule{rule}}, Networks: []string{"192.168.0.0/24"}})
	e.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("10.0.0.1")}}
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("deployment-denied DNS result was dialed")
		return nil, nil
	}
	p := secrets.Provider{Profile: secrets.RuntimeProfileID, Endpoint: "https://vault.example.test", Environment: "dev"}
	before, err := e.ExplainProviderPolicy(t.Context(), p)
	if err != nil || before.Decision != "Indeterminate" {
		t.Fatalf("hostname preflight: %+v %v", before, err)
	}
	ctx, trace := secrets.NewConnectionTrace(t.Context())
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.Endpoint, nil)
	response, err := e.ProviderClient(ctx, p).Do(request)
	if response != nil {
		response.Body.Close()
	}
	if err == nil {
		t.Fatal("deployment-denied address connected")
	}
	d := trace.ProviderPolicy()
	if d == nil || d.Reason != "ExternalDeploymentDenied" || d.Setting != "installed executor boundary" || d.Environment != "dev" {
		t.Fatalf("missing actual resolved-address denial: %+v", d)
	}
}
