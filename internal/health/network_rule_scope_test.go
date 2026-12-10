package health

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCentralNetworkCeilingsRemainIndependent(t *testing.T) {
	agent := uuid.NewString()
	env := uuid.NewString()
	policy := LocalPolicy{
		Identity: uuid.NewString(), TimeoutSeconds: 5,
		Networks:      []string{"10.42.0.0/16", "fd00:42::/80"},
		CentralPolicy: &AgentDeploymentCeiling{Ports: "80", Protocols: []string{"http"}},
	}
	rule := NetworkRule{Name: "Agent internal health", Action: "Allow", Enabled: true,
		Destinations: []NetworkDestination{{Type: "CIDR", Value: "10.0.0.0/8"}, {Type: "CIDR", Value: "fd00::/8"}},
		Protocol:     "http", EnvironmentID: env, ServiceID: All, Source: "Agent", Ports: "80",
	}
	core := []string{"10.42.3.0/24", "10.43.0.0/16", "fd00:42::/64", "fd00:42::/64"}
	snapshot := AgentNetworkSnapshot{Agent: agent, Revision: "4", Rules: []NetworkRule{rule}, CoreNetworks: &core}
	if got := intersectNetworkCeilings(policy.Networks, core); !slices.Equal(got, []string{"10.42.3.0/24", "fd00:42::/80"}) {
		t.Fatalf("incorrect independent boundaries: %v", got)
	}
	for _, test := range []struct {
		address string
		allowed bool
	}{
		{"10.42.3.8", true},
		{"10.42.4.8", false},
		{"10.43.0.8", false},
		{"fd00:42::8", true},
		{"fd00:42:0:0:1::8", false},
	} {
		def := LocalDefinition{ID: uuid.NewString(), Environment: env, Host: test.address, Port: 80,
			Protocol: "http", Objective: LocalHTTPVerification, Path: "/ready"}
		_, err := CentralAgentExecution(policy, def, snapshot)
		if (err == nil) != test.allowed {
			t.Fatalf("unexpected boundary decision for %s: %v", test.address, err)
		}
	}
	core = []string{}
	def := LocalDefinition{ID: uuid.NewString(), Environment: env, Host: "10.42.3.8", Port: 80, Protocol: "http", Objective: LocalHTTPVerification}
	if _, err := CentralAgentExecution(policy, def, snapshot); err == nil {
		t.Fatal("an explicit empty Core ceiling became unrestricted")
	}
	core = []string{"invalid"}
	if snapshot.Valid(agent) {
		t.Fatal("malformed synchronized infrastructure boundary accepted")
	}
}

func TestCentralAgentEvaluatesEveryDNSAnswerBeforeDial(t *testing.T) {
	env, agent := uuid.NewString(), uuid.NewString()
	host := "lynx-aml-sentinel.lynx.svc.cluster.local"
	local := LocalPolicy{Identity: uuid.NewString(), TimeoutSeconds: 5, Networks: []string{"10.32.0.0/16", "fd00:42::/64"},
		CentralPolicy: &AgentDeploymentCeiling{Domains: []NetworkDestination{{Type: "Wildcard", Value: "*.lynx.svc.cluster.local"}}}}
	def := LocalDefinition{ID: uuid.NewString(), Environment: env, Host: host, Port: 80, Protocol: "http",
		Objective: LocalHTTPVerification, Path: "/ready"}
	allow := NetworkRule{Name: "Allowed in cluster", Action: "Allow", Enabled: true, Protocol: "http",
		EnvironmentID: env, ServiceID: All, Source: "Agent", DestinationType: "Hostname", Destination: host, Ports: "80"}
	deny := NetworkRule{Name: "Denied cluster address", Action: "Deny", Enabled: true, Protocol: "http",
		EnvironmentID: env, ServiceID: All, Source: "Agent", DestinationType: "IP", Destination: "fd00:42::123", Ports: "80"}
	snapshot := AgentNetworkSnapshot{Agent: agent, Revision: "3", Rules: []NetworkRule{allow, deny}}
	execution, err := CentralAgentExecution(local, def, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	execution.engine.resolver = destinationResolverFunc(func(_ context.Context, network, queried string) ([]netip.Addr, error) {
		if network != "ip" || queried != host+"." {
			t.Fatalf("unexpected lookup %s %s", network, queried)
		}
		return []netip.Addr{netip.MustParseAddr("10.32.0.8"), netip.MustParseAddr("fd00:42::123")}, nil
	})
	execution.engine.dialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		t.Fatalf("an unauthorized DNS answer reached dial: %s", addr)
		return nil, nil
	}
	result, err := execution.Run(t.Context(), localJob(execution))
	if err != nil {
		t.Fatal(err)
	}
	diagnostic := ResultDiagnostic(result)
	if result.Success || diagnostic == nil || diagnostic.Policy == nil || diagnostic.Policy.ReasonCode != "ExplicitDenyRule" {
		t.Fatalf("expected an explicit address Deny, got %+v", diagnostic)
	}
}

func TestStructuredNetworkRulesAuthorizeActualConnectionScope(t *testing.T) {
	agent := uuid.NewString()
	rule := NetworkRule{Name: "Shared destinations", Action: "Allow", Enabled: true,
		Destinations: []NetworkDestination{
			{Type: "Hostname", Value: "Lynx-AML-Sentinel.Lynx"},
			{Type: "Wildcard", Value: "*.lynx.internal", PathPrefix: "/health/"},
			{Type: "URL", Value: "https://api.lynx.com/status"},
			{Type: "CIDR", Value: "fd00:abcd::/64"},
		},
		Protocols: []string{"http", "https"}, Ports: "80,443,8080-8089", HTTPMethods: []string{"GET", "HEAD"},
		EnvironmentIDs: []string{"development", "staging"}, ExecutionSources: []string{"Core", agent}, ServiceID: All,
	}
	if err := NormalizeNetworkRule(&rule); err != nil {
		t.Fatal(err)
	}
	deny := NetworkRule{Name: "Restricted path", Action: "Deny", Enabled: true, Ports: "80", ServiceID: All,
		Destinations: []NetworkDestination{{Type: "URL", Value: "http://lynx-aml-sentinel.lynx/admin"}},
		Protocol:     "http", EnvironmentID: All, Source: All,
	}
	if err := NormalizeNetworkRule(&deny); err != nil {
		t.Fatal(err)
	}
	e := NewPolicyExecutor(TargetPolicy{})
	s := PolicySnapshot{Version: "1", Rules: []NetworkRule{rule, deny}}
	now := time.Now()
	for _, tc := range []struct {
		name, host, protocol, path, method, env, source, id, address, want string
		port                                                               int32
	}{
		{"first path", "lynx-aml-sentinel.lynx", "http", "/ready", "GET", "development", "Agent", agent, "10.0.0.2", "Allowed", 80},
		{"second path", "lynx-aml-sentinel.lynx", "http", "/live", "HEAD", "staging", "Core", "", "10.0.0.2", "Allowed", 8080},
		{"agent isolation", "lynx-aml-sentinel.lynx", "http", "/ready", "GET", "development", "Agent", uuid.NewString(), "10.0.0.2", "Denied", 80},
		{"environment isolation", "lynx-aml-sentinel.lynx", "http", "/ready", "GET", "production", "Agent", agent, "10.0.0.2", "Denied", 80},
		{"port isolation", "lynx-aml-sentinel.lynx", "http", "/ready", "GET", "development", "Agent", agent, "10.0.0.2", "Denied", 81},
		{"wildcard subdomain", "service.lynx.internal", "http", "/health/ready", "GET", "development", "Core", "", "10.0.0.2", "Allowed", 80},
		{"wildcard never root", "lynx.internal", "http", "/health/ready", "GET", "development", "Core", "", "10.0.0.2", "Denied", 80},
		{"wildcard label boundary", "service.notlynx.internal", "http", "/health/ready", "GET", "development", "Core", "", "10.0.0.2", "Denied", 80},
		{"path prefix", "service.lynx.internal", "http", "/healthcheck", "GET", "development", "Core", "", "10.0.0.2", "Denied", 80},
		{"exact URL", "api.lynx.com", "https", "/status", "GET", "development", "Core", "", "10.0.0.2", "Allowed", 443},
		{"exact URL scheme", "api.lynx.com", "http", "/status", "GET", "development", "Core", "", "10.0.0.2", "Denied", 443},
		{"exact URL path", "api.lynx.com", "https", "/status/current", "GET", "development", "Core", "", "10.0.0.2", "Denied", 443},
		{"IPv6 member", "fd00:abcd::1", "http", "/ready", "HEAD", "development", "Core", "", "fd00:abcd::1", "Allowed", 80},
		{"method", "fd00:abcd::1", "http", "/ready", "POST", "development", "Core", "", "fd00:abcd::1", "Denied", 80},
		{"deny wins", "lynx-aml-sentinel.lynx", "http", "/admin", "GET", "development", "Agent", agent, "10.0.0.2", "Denied", 80},
		{"encoded route denied", "lynx-aml-sentinel.lynx", "http", "/%61dmin", "GET", "development", "Core", "", "10.0.0.2", "Denied", 80},
		{"protected address", "lynx-aml-sentinel.lynx", "http", "/ready", "GET", "development", "Agent", agent, "169.254.169.254", "Denied", 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: tc.host, Port: tc.port, Protocol: tc.protocol},
				EnvironmentID: tc.env, Source: tc.source, AgentID: tc.id, HTTPPath: tc.path, HTTPMethod: tc.method, directCheck: true}
			if got := e.evaluate(scope, netip.MustParseAddr(tc.address), s, now); got.Decision != tc.want {
				t.Fatalf("wanted %s, got %+v", tc.want, got)
			}
		})
	}
}
