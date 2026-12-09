package health

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type runtimePolicyFixture struct {
	snapshot PolicySnapshot
	err      error
}

func (p *runtimePolicyFixture) NetworkPolicy(context.Context) (PolicySnapshot, error) {
	return p.snapshot, p.err
}

func TestRuntimeStaticCandidatesAndUnavailablePolicy(t *testing.T) {
	rule := NetworkRule{ID: "candidate", Name: "Infisical", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", DefaultAction: "Deny", Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}, Rules: []NetworkRule{rule}}}
	e := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}, Provider: p})
	e.resolver = &connectivityResolver{err: errors.New("static evaluation must not resolve")}
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Port: 443, Protocol: rule.Protocol}, EnvironmentID: All, Source: "Core"}
	d, err := e.ExplainPolicy(t.Context(), c)
	if err != nil || d.Decision != "Indeterminate" || d.ReasonCode != "ResolutionRequired" || d.CandidateRuleID != rule.ID || d.MatchedRuleID != "" {
		t.Fatalf("candidate: %+v %v", d, err)
	}
	p.err = errors.New("controlled snapshot failure")
	if _, err = e.ExplainPolicy(t.Context(), c); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("snapshot failure did not fail closed", err)
	}
	p.err = nil
	c.Source = "Agent"
	if _, err = e.ExplainPolicy(t.Context(), c); err == nil {
		t.Fatal("provider through Agent accepted")
	}
}

func TestRuntimeAgentEligibilityKeepsIndependentLocalLimits(t *testing.T) {
	rule := NetworkRule{ID: "agent-grant", Name: "Agent TCP", Action: "Allow", DestinationType: "IP", Destination: "192.168.0.109", Ports: "443", Protocol: "tcp", EnvironmentID: "dev", ServiceID: All, Source: "Agent", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", DefaultAction: "Deny", Rules: []NetworkRule{rule}, Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Port: 443, Protocol: "tcp"}, EnvironmentID: "dev", ServiceID: "service", Source: "Agent"}
	d, err := e.ExplainPolicy(t.Context(), scope)
	if err != nil || d.Decision != "Allowed" || policyStageByLayer(d.Trace, newPolicyTrace()[traceLocal].Layer).Status != "Indeterminate" {
		t.Fatalf("central preflight incorrectly proves local authorization: %+v %v", d, err)
	}
	local := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{rules: []NetworkRule{rule}}, Networks: []string{"10.0.0.0/24"}, BoundaryOnly: true})
	d, err = local.ExplainPolicy(t.Context(), scope)
	if err != nil || d.Decision != "Denied" {
		t.Fatal("Core eligibility broadened independent local limits", d, err)
	}
	p.snapshot.Rules[0].Enabled = false
	p.snapshot.Version = "9"
	d, err = e.ExplainPolicy(t.Context(), scope)
	if err != nil || d.ReasonCode != "NoMatchingAllowRule" || d.Version != "9" {
		t.Fatal("Agent preflight retained revoked central eligibility", d, err)
	}
	p.err = errors.New("controlled unavailable revision")
	if _, err = e.ExplainPolicy(t.Context(), scope); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("Agent preflight accepted unavailable policy", err)
	}
}

func TestInvalidExternalDeclarationAndCanonicalFence(t *testing.T) {
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", DefaultAction: "Deny", Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	bad := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly, CeilingEnabled: false, CeilingNetworks: []string{"192.168.0.0/24"}}})
	if _, err := bad.CurrentNetworkPolicy(t.Context()); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("contradictory ceiling became unrestricted", err)
	}
	a := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly, CeilingEnabled: true, CeilingNetworks: []string{"192.168.0.109/24", "192.168.0.0/24"}}})
	b := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly, CeilingEnabled: true, CeilingNetworks: []string{"192.168.0.0/24"}}})
	if a.DeploymentFingerprint() != b.DeploymentFingerprint() {
		t.Fatal("semantically identical ceilings have different deployment fences")
	}
}

func TestScopedPublicHostnamePreviewIsNeutral(t *testing.T) {
	rule := NetworkRule{Name: "Dev Redis", Action: "Allow", DestinationType: "Hostname", Destination: "creative-sunfish-19514.upstash.io", Ports: "6379", Protocol: "redis", EnvironmentID: "dev", ServiceID: All, Source: "Core", Enabled: true}
	provider := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "1", DefaultAction: "Deny", Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	warnings, err := e.PreviewNetworkRule(t.Context(), rule)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("scoped rule produced warnings: %v %v", warnings, err)
	}
	rule.EnvironmentID = All
	warnings, err = e.PreviewNetworkRule(t.Context(), rule)
	if err != nil || len(warnings) != 1 || warnings[0] != "This rule covers all environments." {
		t.Fatalf("scope warnings: %v %v", warnings, err)
	}
}

func TestRedisTLSHostnameUsesRedisPolicyForPublicAndPrivatePeers(t *testing.T) {
	seed := httptest.NewTLSServer(http.NotFoundHandler())
	template := *seed.Certificate()
	template.DNSNames = []string{"creative-sunfish-19514.upstash.io"}
	key := seed.TLS.Certificates[0].PrivateKey
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, template.PublicKey, key)
	seed.Close()
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	listener := evidenceListener(t, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, func(c net.Conn) {
		c.SetDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 14)
		if _, err := io.ReadFull(c, b); err == nil && string(b) == "*1\r\n$4\r\nPING\r\n" {
			io.WriteString(c, "+PONG\r\n")
		}
	})
	rule := NetworkRule{ID: "redis", Name: "Redis", Action: "Allow", DestinationType: "Hostname", Destination: "creative-sunfish-19514.upstash.io", Ports: "6379", Protocol: "redis", EnvironmentID: "dev", ServiceID: "redis", Source: "Core", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "1", DefaultAction: "Deny", Rules: []NetworkRule{rule}, Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}, TrustedRoots: roots})
	peer := netip.MustParseAddr("44.213.29.96")
	resolver := &staticResolver{}
	e.resolver = resolver
	e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != netip.AddrPortFrom(peer, 6379).String() {
			t.Fatal("unvalidated dial", address)
		}
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener)
		if err != nil {
			return nil, err
		}
		return connectivityPeer{c, &net.TCPAddr{IP: net.IP(peer.AsSlice()), Port: 6379}}, nil
	}
	for _, raw := range []string{"44.213.29.96", "192.168.0.109", "fd00::12"} {
		peer = netip.MustParseAddr(raw)
		resolver.addresses = []netip.Addr{peer}
		result := e.Execute(t.Context(), Target{Address: rule.Destination, Port: 6379, EnvironmentID: "dev", ServiceID: "redis", Check: &v1.HealthCheck{Id: "redis", Type: ParseProviderType("redis"), TimeoutSeconds: 2, Metadata: map[string]string{TLSModeKey: TLSVerifyFull}}})
		if !result.Success {
			t.Fatalf("Redis TLS failed for %s: %s (%s)", raw, result.ErrorMessage, result.ErrorType)
		}
	}
}

func TestPolicyOnlyRedisAdmission(t *testing.T) {
	r := NetworkRule{ID: "redis", Name: "Redis", Action: "Allow", DestinationType: "Hostname", Destination: "creative-sunfish-19514.upstash.io", Ports: "6379", Protocol: "redis", EnvironmentID: "dev", ServiceID: "redis", Source: "Core", Enabled: true}
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: r.Destination, Port: 6379, Protocol: "redis"}, EnvironmentID: "dev", ServiceID: "redis", Source: "Core"}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "2", DefaultAction: "Deny", Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}, Rules: []NetworkRule{r}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	d, err := e.ExplainPolicy(t.Context(), scope)
	if err != nil || d.CandidateRuleID != r.ID || d.Decision != "Indeterminate" || d.Connectivity != "NotTested" {
		t.Fatal("static evidence", d, err)
	}
	for _, stage := range d.Trace {
		if strings.Contains(stage.Layer, "eligibility") || strings.Contains(stage.Layer, "Inherited") {
			t.Fatal("obsolete trace stage", stage)
		}
	}
	check := func(c ConnectionScope, address, reason string) {
		t.Helper()
		d := e.evaluate(c, netip.MustParseAddr(address), p.snapshot, time.Now())
		if d.ReasonCode != reason {
			t.Fatalf("%s: got %+v, want %s", address, d, reason)
		}
	}
	check(scope, "44.213.29.96", "DestinationAllowed")
	check(scope, "10.1.2.3", "DestinationAllowed")
	if d := e.evaluateAddresses(scope, []netip.Addr{netip.MustParseAddr("44.213.29.96"), netip.MustParseAddr("10.1.2.3")}, p.snapshot, time.Now()); d.Decision != "Denied" || d.ReasonCode != "MixedAddressScope" {
		t.Fatal("mixed DNS answers admitted", d)
	}
	check(scope, "::ffff:169.254.169.254", "ExplicitDenyRule")
	for _, change := range []func(*ConnectionScope){func(c *ConnectionScope) { c.Host = "different.example" }, func(c *ConnectionScope) { c.Port++ }, func(c *ConnectionScope) { c.Protocol = "tcp" }, func(c *ConnectionScope) { c.Source = "Agent" }, func(c *ConnectionScope) { c.EnvironmentID = "prod" }, func(c *ConnectionScope) { c.ServiceID = "other" }} {
		other := scope
		change(&other)
		check(other, "44.213.29.96", "NoMatchingAllowRule")
	}
	cidr := r
	cidr.ID = "private-address"
	cidr.DestinationType = "CIDR"
	cidr.Destination = "10.1.2.0/24"
	p.snapshot.Rules = append(p.snapshot.Rules, cidr)
	check(scope, "::ffff:10.1.2.3", "DestinationAllowed")
	mixed := []netip.Addr{netip.MustParseAddr("44.213.29.96"), netip.MustParseAddr("10.1.2.3")}
	for _, rules := range [][]NetworkRule{{r, cidr}, {cidr, r}} {
		p.snapshot.Rules = rules
		if d := e.evaluateAddresses(scope, mixed, p.snapshot, time.Now()); d.Decision != "Allowed" {
			t.Fatal("an explicit address grant must work independent of order", d)
		}
	}
	cidr.Action = "Deny"
	p.snapshot.Rules = append(p.snapshot.Rules, cidr)
	check(scope, "10.1.2.3", "ExplicitDenyRule")
	p.snapshot.Authorization.AllowPublicHostnames = true
	if _, err = e.ExplainPolicy(t.Context(), scope); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("accepted incompatible snapshot", err)
	}
}

func TestPolicyOnlyPhysicalDialEvidence(t *testing.T) {
	allow := testRule()
	allow.Protocol, allow.Ports = "tcp", "5432"
	deny := allow
	deny.ID, deny.Action, deny.DestinationType, deny.Destination = "denied-peer", "Deny", "IP", "192.168.0.50"
	first := netip.MustParseAddr("192.168.0.51")
	denied := netip.MustParseAddr("::ffff:192.168.0.50")
	p := &testPolicyProvider{authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}, mode: "Deny"}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	dns := &staticResolver{addresses: []netip.Addr{first, denied}}
	e.resolver = dns
	target := Target{Address: "db.example", EnvironmentID: "dev", ServiceID: "postgres", Port: 5432, Check: &v1.HealthCheck{Type: ParseProviderType("tcp")}}
	dials := 0
	peer := net.TCPAddrFromAddrPort(netip.AddrPortFrom(first, 5432))
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		dials++
		client, server := net.Pipe()
		server.Close()
		return connectivityPeer{client, peer}, nil
	}
	for _, rules := range [][]NetworkRule{{allow, deny}, {deny, allow}} {
		p.rules = rules
		result := e.Execute(t.Context(), target)
		if d := ResultDiagnostic(result); d.Policy.MatchedRuleID != deny.ID || dials != 0 || d.Evidence.Outcome != "Blocked" {
			t.Fatal("mixed answers were not denied before dialing", d)
		}
	}
	second := deny
	second.ID, second.Action = "second", "Allow"
	allow.DestinationType, allow.Destination = "IP", first.String()
	p.rules = []NetworkRule{allow, second}
	result := e.Execute(t.Context(), target)
	if d := ResultDiagnostic(result); !result.Success || dials != 1 || d.Policy.MatchedRuleID != allow.ID || d.Policy.PeerVerification != "Passed" {
		t.Fatal("incorrect admission evidence for the selected peer", d)
	}
	peer = net.TCPAddrFromAddrPort(netip.AddrPortFrom(first, 5433))
	result = e.Execute(t.Context(), target)
	if d := ResultDiagnostic(result); result.ErrorType != "policy_denied" || d.Policy.ReasonCode != "ConnectedPeerMismatch" || d.Policy.PeerVerification != "Failed" || d.Evidence.Outcome != "Blocked" {
		t.Fatal("peer mismatch did not produce a blocked observation", d)
	}
}

func TestGrantExpiresDuringFinalSnapshotRead(t *testing.T) {
	rule := testRule()
	p := &testPolicyProvider{authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}, mode: "Deny"}
	p.onRead = func(call int) []NetworkRule {
		if call == 2 {
			// Expire after admission began, before this read returns.
			now := time.Now()
			rule.ExpiresAt = &now
		}
		return []NetworkRule{rule}
	}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}})
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("expired grant reached dial")
		return nil, nil
	}
	result := e.Execute(t.Context(), Target{Address: "192.168.0.51", Port: 5432, ServiceID: "postgres", EnvironmentID: "dev", Check: &v1.HealthCheck{Type: ParseProviderType("postgres")}})
	if d := ResultDiagnostic(result); p.calls != 2 || d.Policy.ReasonCode != "NoMatchingAllowRule" || result.ErrorType != "policy_denied" {
		t.Fatal("expiry lost during snapshot read", d)
	}
}
