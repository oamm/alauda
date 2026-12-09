package health

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type destinationResolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (resolve destinationResolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return resolve(ctx, network, host)
}

func validationFixture(t *testing.T) (*Executor, *runtimePolicyFixture, ConnectionScope, NetworkRule) {
	t.Helper()
	rule := NetworkRule{ID: "allow", Name: "Redis", Action: "Allow", DestinationType: "Hostname", Destination: "redis.example.test",
		Ports: "6379", Protocol: "redis", Source: "Core", EnvironmentID: "dev", ServiceID: "redis", Enabled: true}
	provider := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "1", DefaultAction: "Deny", Rules: []NetworkRule{rule}, Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}, Concurrency: 1})
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("destination evaluation attempted to dial")
		return nil, nil
	}
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Port: 6379, Protocol: rule.Protocol}, EnvironmentID: rule.EnvironmentID, ServiceID: rule.ServiceID, Source: rule.Source}
	return e, provider, scope, rule
}

func TestDestinationValidationUsesAllAddressesAndNeverDials(t *testing.T) {
	for _, test := range []struct {
		name, answers, reason, status string
		edit                          func(*NetworkRule, *NetworkRule, *ConnectionScope)
	}{
		{name: "public IPv4", answers: "44.213.29.96", reason: "DestinationAllowed", status: "Passed"},
		{name: "private IPv4 with IPv4-mapped normalization", answers: "::ffff:10.1.2.3", reason: "DestinationAllowed", status: "Passed"},
		{name: "private IPv6", answers: "fd00::12", reason: "DestinationAllowed", status: "Passed"},
		{name: "protected answer", answers: "44.213.29.96 169.254.169.254 44.213.29.97", reason: "ExplicitDenyRule", status: "Denied"},
		{name: "mixed address scope", answers: "44.213.29.96 10.1.2.3", reason: "MixedAddressScope", status: "Denied"},
		{name: "retained public scope", answers: "10.1.2.3", reason: "ResolvedAddressDenied", status: "Denied", edit: func(allow, _ *NetworkRule, _ *ConnectionScope) { allow.LegacyPublicOnly = true }},
		{name: "address deny", answers: "10.1.2.3 10.1.2.4", reason: "ExplicitDenyRule", status: "Denied", edit: func(_, deny *NetworkRule, _ *ConnectionScope) {
			deny.DestinationType, deny.Destination = "CIDR", "10.1.2.0/24"
		}},
		{name: "CIDR-only eligibility", answers: "10.1.2.3", reason: "DestinationAllowed", status: "Passed", edit: func(allow, _ *NetworkRule, _ *ConnectionScope) {
			allow.DestinationType, allow.Destination = "CIDR", "10.1.2.0/24"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, provider, scope, allow := validationFixture(t)
			deny := allow
			deny.ID, deny.Action, deny.Destination = "deny", "Deny", "other.example.test"
			if test.edit != nil {
				test.edit(&allow, &deny, &scope)
			}
			provider.snapshot.Rules = []NetworkRule{allow, deny}
			var addresses []netip.Addr
			for _, answer := range strings.Fields(test.answers) {
				addresses = append(addresses, netip.MustParseAddr(answer))
			}
			calls := 0
			e.resolver = destinationResolverFunc(func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				calls++
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 4*time.Second || network != "ip" || host != scope.Host+"." || len(e.global) != 1 {
					t.Fatal("lookup missed the bounded executor resolver path")
				}
				return addresses, nil
			})
			static, err := e.ExplainPolicy(t.Context(), scope)
			if err != nil || static.DNSStatus != "Not performed" || static.AddressStatus != "Not evaluated" || calls != 0 {
				t.Fatal("static evaluation obtained runtime evidence", static, err)
			}
			if allow.DestinationType == "CIDR" && static.StaticOutcome != "AddressEvidenceRequired" {
				t.Fatal("missing DNS-dependent outcome", static)
			}
			result, err := e.ValidateDestination(t.Context(), scope)
			if err != nil || calls != 1 || result.DNSStatus != "Passed" || result.AddressStatus != test.status || result.ReasonCode != test.reason ||
				result.Connectivity != "NotTested" || result.Version != "1" || len(result.Addresses) != len(addresses) || len(e.global) != 0 {
				t.Fatal("wrong destination evidence", result, err)
			}
			for index, address := range addresses {
				if result.Addresses[index].Address != address.Unmap().String() {
					t.Fatal("the evaluated address was not normalized", result.Addresses[index])
				}
			}
		})
	}
}

func TestDestinationValidationSkipsUnnecessaryLookups(t *testing.T) {
	e, provider, scope, allow := validationFixture(t)
	e.resolver = destinationResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("definitive or unsupported result performed DNS")
		return nil, nil
	})
	draft, err := e.ExplainDraftPolicy(t.Context(), scope, NetworkRuleDraft{Rule: allow})
	if err != nil || !draft.Hypothetical || draft.DNSStatus != "Not performed" {
		t.Fatal(draft, err)
	}
	provider.snapshot.Rules = nil
	result, err := e.ValidateDestination(t.Context(), scope)
	if err != nil || result.ReasonCode != "NoMatchingAllowRule" || result.DNSStatus != "Not performed" {
		t.Fatal(result, err)
	}
	deny := allow
	deny.Action = "Deny"
	provider.snapshot.Rules = []NetworkRule{deny}
	result, err = e.ValidateDestination(t.Context(), scope)
	if err != nil || result.ReasonCode != "ExplicitDenyRule" || result.DNSStatus != "Not performed" {
		t.Fatal(result, err)
	}
	allow.Destination, allow.DestinationType = "44.213.29.96", "IP"
	provider.snapshot.Rules = []NetworkRule{allow}
	scope.Host = allow.Destination
	result, err = e.ValidateDestination(t.Context(), scope)
	if err != nil || result.DNSStatus != "Not applicable" || result.AddressStatus != "Passed" {
		t.Fatal(result, err)
	}
	scope.Source = "Agent"
	if _, err = e.ValidateDestination(t.Context(), scope); !errors.Is(err, ErrDestinationValidationUnsupported) {
		t.Fatal("Agent context accepted by Core", err)
	}
}

func TestDestinationValidationResolutionFailureAndRevocation(t *testing.T) {
	for _, test := range []struct{ name, dns, reason, version string }{
		{"lookup failure", "Failed", "DnsResolutionFailed", "1"},
		{"timeout", "Failed", "DnsTimeout", "1"},
		{"oversized", "Failed", "DnsAnswerLimit", "1"},
		{"revocation", "Passed", "NoMatchingAllowRule", "2"},
		{"operator ceiling", "Passed", "ExternalDeploymentDenied", "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, provider, scope, _ := validationFixture(t)
			if test.name == "operator ceiling" {
				e.networkDeployment.CeilingEnabled = true
				e.ceilingPrefixes = []netip.Prefix{netip.MustParsePrefix("10.1.2.0/24")}
			}
			e.resolver = destinationResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				switch test.name {
				case "lookup failure":
					return nil, errors.New("private resolver detail")
				case "timeout":
					return nil, context.DeadlineExceeded
				case "oversized":
					return make([]netip.Addr, maxDestinationAnswers+1), nil
				case "revocation":
					provider.snapshot.Version, provider.snapshot.Rules = "2", nil
				}
				return []netip.Addr{netip.MustParseAddr("44.213.29.96")}, nil
			})
			result, err := e.ValidateDestination(t.Context(), scope)
			if err != nil || result.DNSStatus != test.dns || result.ReasonCode != test.reason || result.Version != test.version || result.Decision == "Allowed" ||
				strings.Contains(result.Message, "private resolver detail") || test.name == "revocation" && len(result.Addresses) != 0 {
				t.Fatal(result, err)
			}
		})
	}
}
