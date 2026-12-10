package health

import (
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

// AgentDeploymentCeiling is operator-owned. It is copied to Core for static
// diagnostics, but a policy synchronized from Core cannot change it.
type AgentDeploymentCeiling struct {
	Domains   []NetworkDestination `json:"domains,omitempty"`
	Ports     string               `json:"ports,omitempty"`
	Protocols []string             `json:"protocols,omitempty"`
	Networks  []string             `json:"networks,omitempty"`
}

func (c AgentDeploymentCeiling) Valid() bool {
	if len(c.Domains) > 32 || len(c.Protocols) > 4 || len(c.Networks) > 32 {
		return false
	}
	for _, p := range c.Protocols {
		if !agentPolicyProtocol(p) {
			return false
		}
	}
	if c.Ports != "" {
		if _, err := parsePorts(c.Ports); err != nil {
			return false
		}
	}
	for _, written := range c.Domains {
		d := written
		if d.Type != "Hostname" && d.Type != "Wildcard" || d.PathPrefix != "" || d.normalize("Allow") != nil || d != written {
			return false
		}
	}
	for _, raw := range c.Networks {
		p, err := netip.ParsePrefix(raw)
		if err != nil || p.Addr().Is4In6() || p.Bits() == 0 || p.Masked().String() != raw {
			return false
		}
	}
	return true
}

func (c AgentDeploymentCeiling) Allows(d LocalDefinition) bool {
	if !agentPolicyProtocol(d.Protocol) || len(c.Protocols) > 0 && !slices.Contains(c.Protocols, d.Protocol) ||
		len(c.Domains) > 0 && !(NetworkRule{Destinations: c.Domains}).MatchesDestination(d.Host) {
		return false
	}
	if c.Ports != "" && !(NetworkRule{Ports: c.Ports}).portMatches(d.AgentScope()) {
		return false
	}
	if ip, err := netip.ParseAddr(d.Host); err == nil && len(c.Networks) > 0 {
		return slices.ContainsFunc(c.Networks, func(raw string) bool {
			p, err := netip.ParsePrefix(raw)
			return err == nil && p.Contains(ip)
		})
	}
	return true
}

// AgentNetworkSnapshot carries the application rules relevant to the Agent's
// synchronized checks. Resolved addresses and infrastructure limits are local.
type AgentNetworkSnapshot struct {
	Agent        string        `json:"agentId"`
	Revision     string        `json:"revision"`
	Rules        []NetworkRule `json:"rules"`
	CoreNetworks *[]string     `json:"coreNetworkCeiling,omitempty"`
}

func (s AgentNetworkSnapshot) Valid(agent string) bool {
	rev, err := strconv.ParseUint(s.Revision, 10, 64)
	if !agentUUID(agent) || s.Agent != agent || err != nil || rev == 0 || len(s.Rules) > 128 {
		return false
	}
	for _, rule := range s.Rules {
		rule.Destinations = slices.Clone(rule.Destinations)
		if NormalizeNetworkRule(&rule) != nil {
			return false
		}
	}
	if s.CoreNetworks != nil && !(AgentDeploymentCeiling{Networks: *s.CoreNetworks}).Valid() {
		return false
	}
	raw, err := json.Marshal(s)
	return err == nil && len(raw) <= 12<<10
}

func (s AgentNetworkSnapshot) Scope(scopes []ConnectionScope) AgentNetworkSnapshot {
	out := AgentNetworkSnapshot{Agent: s.Agent, Revision: s.Revision, Rules: []NetworkRule{}, CoreNetworks: s.CoreNetworks}
	for _, r := range s.Rules {
		if slices.ContainsFunc(scopes, func(c ConnectionScope) bool {
			return r.protocolMatches(c) && r.HasEnvironment(c.EnvironmentID) && r.sourceMatches(c) && r.portMatches(c) &&
				(r.ServiceID == All || r.ServiceID == c.ServiceID) &&
				(r.hasNumericDestination() || r.destinationMatch(c, netip.Addr{}, true) != noDestination)
		}) {
			// Rule scope, expiry, legacy restrictions and provenance survive.
			r.Description, r.Justification, r.CreatedBy, r.UpdatedBy = "", "", "", ""
			out.Rules = append(out.Rules, r)
		}
	}
	return out
}

func CentralAgentExecution(policy LocalPolicy, def LocalDefinition, network AgentNetworkSnapshot) (*LocalExecution, error) {
	rev, err := LocalPolicyRevisions(policy)
	if err != nil || policy.CentralPolicy == nil || !policy.CentralPolicy.Allows(def) || validateLocalDefinition(def) != nil ||
		def.HostPin != "" || def.DNSName != "" || !network.Valid(network.Agent) {
		return nil, errors.New("operation is outside the installed Agent boundary or synchronized policy")
	}
	// The network list comes from the local policy file only. Core supplies the
	// application rules; it has no ability to add to or remove this ceiling.
	snapshot := localSnapshot{PolicySnapshot{Version: network.Revision, Rules: network.Rules, DefaultAction: "Deny",
		Authorization: &NetworkAuthorization{ManagementMode: PolicyOnly}}}
	ceiling := NetworkDeployment{ManagementMode: PolicyOnly, CeilingDeclared: true}
	ceiling.CeilingEnabled, ceiling.CeilingNetworks = len(policy.Networks) > 0, policy.Networks
	if network.CoreNetworks != nil {
		if ceiling.CeilingEnabled {
			ceiling.CeilingNetworks = intersectNetworkCeilings(policy.Networks, *network.CoreNetworks)
		} else {
			ceiling.CeilingNetworks = *network.CoreNetworks
		}
		ceiling.CeilingEnabled = true
	}
	engine := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &ceiling, Provider: snapshot, Concurrency: 1, PerDestination: 1})
	engine.source, engine.observer = "Agent", network.Agent
	scope := def.AgentScope()
	scope.AgentID = network.Agent
	ip, _ := netip.ParseAddr(def.Host)
	if engine.evaluate(scope, ip, snapshot.PolicySnapshot, time.Now()).Decision == "Denied" {
		return nil, errors.New("synchronized rules deny the Agent operation")
	}
	rev.Configuration = def.Revision()
	target := Target{
		Check:   &v1.HealthCheck{Id: def.ID, Type: ParseProviderType(def.Protocol), TimeoutSeconds: int32(policy.TimeoutSeconds), Metadata: def.httpSettings()},
		Address: def.Host, Port: int32(def.Port), EnvironmentID: def.Environment, ServiceID: def.Service, Source: "Agent", AgentID: network.Agent,
	}
	return &LocalExecution{engine: engine, target: target, identity: policy.Identity, revisions: rev, timeout: time.Duration(policy.TimeoutSeconds) * time.Second}, nil
}

func intersectNetworkCeilings(local, core []string) []string {
	out := []string{}
	for _, raw := range local {
		a, err := netip.ParsePrefix(raw)
		if err != nil {
			continue
		}
		for _, bound := range core {
			b, err := netip.ParsePrefix(bound)
			if err != nil || !a.Overlaps(b) {
				continue
			}
			if a.Bits() < b.Bits() {
				out = append(out, b.String())
			} else {
				out = append(out, a.String())
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
