package health

import (
	"context"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"net/netip"
	"testing"
	"time"
)

func TestDNSQuestionsNeedExactDeploymentNamesAndRespectManagedDeny(t *testing.T) {
	p := TargetPolicy{DNSNames: []string{"authorized.example"}}
	e := NewPolicyExecutor(p)
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "other.example", Protocol: "dns"}, EnvironmentID: "dev", ServiceID: "service", Source: "Core"}
	if d := e.evaluate(scope, netip.Addr{}, PolicySnapshot{}, time.Now()); d.Decision != "Denied" {
		t.Fatal(d)
	}
	scope.Host = "authorized.example"
	if d := e.evaluate(scope, netip.Addr{}, PolicySnapshot{}, time.Now()); d.Decision != "Allowed" {
		t.Fatal(d)
	}
	rule := NetworkRule{ID: "deny-dns", EnvironmentID: All, ServiceID: All, Source: All, Protocol: All, Ports: All, DestinationType: "Hostname", Destination: scope.Host, Action: "Deny", Enabled: true}
	if d := e.evaluate(scope, netip.Addr{}, PolicySnapshot{Rules: []NetworkRule{rule}}, time.Now()); d.Decision != "Denied" || d.MatchedRuleID != rule.ID {
		t.Fatal(d)
	}
	scope.Host = "unregistered.example"
	d := ResultDiagnostic(e.Execute(context.Background(), Target{Address: scope.Host, Source: "Core", Check: &v1.HealthCheck{Type: ParseProviderType("dns"), Enabled: true, TimeoutSeconds: 1, Metadata: map[string]string{"recordName": scope.Host, "recordType": "A"}}}))
	if d.Policy == nil || d.Policy.ReasonCode != "DeploymentDnsDenied" {
		t.Fatal("standalone DNS probe was not blocked at policy stage")
	}
}

func TestDNSQuestionHonorsRevocationBeforeResolver(t *testing.T) {
	const host = "fixture.example"
	p := &testPolicyProvider{mode: "Deny", authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}
	p.onRead = func(read int) []NetworkRule {
		if read == 1 {
			return nil
		}
		return []NetworkRule{{ID: "stop-question", Action: "Deny", DestinationType: "Hostname", Destination: host, Ports: All, Protocol: All, EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}}
	}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, DNSNames: []string{host}, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	resolver := &staticResolver{}
	e.resolver = resolver
	result := e.Execute(t.Context(), Target{Check: &v1.HealthCheck{Type: ParseProviderType("dns"), Metadata: map[string]string{"recordName": host, "recordType": "A"}}, Address: host})
	d := ResultDiagnostic(result)
	if resolver.calls != 0 || d.Policy == nil || d.Policy.MatchedRuleID != "stop-question" || d.Evidence.Outcome != "Blocked" {
		t.Fatal("revoked DNS question reached resolver or lost denial evidence", d)
	}
}
