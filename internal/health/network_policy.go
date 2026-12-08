package health

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/address"
)

const All = "*"

var ErrNetworkPolicyUnavailable = errors.New("Current outbound policies are unavailable.")

type NetworkRule struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Description     string     `json:"description,omitempty"`
	Justification   string     `json:"justification"`
	Action          string     `json:"action"`
	DestinationType string     `json:"destinationType"`
	Destination     string     `json:"destination"`
	Ports           string     `json:"ports"`
	Protocol        string     `json:"protocol"`
	EnvironmentID   string     `json:"environmentId"`
	ServiceID       string     `json:"serviceId"`
	Source          string     `json:"executionSource"`
	Enabled         bool       `json:"enabled"`
	SystemManaged   bool       `json:"isSystemManaged"`
	Origin          string     `json:"origin"`
	ExpiresAt       *time.Time `json:"expiresAtUtc,omitempty"`
	CreatedAt       time.Time  `json:"createdAtUtc"`
	CreatedBy       string     `json:"createdBy"`
	UpdatedAt       time.Time  `json:"updatedAtUtc"`
	UpdatedBy       string     `json:"updatedBy"`
	Version         int64      `json:"version"`
}

type ConnectionScope struct {
	// Deployment profiles retain their existing inherited authorization mechanism.
	deploymentProvider bool
	DiagnosticTarget
	EnvironmentID string `json:"environmentId"`
	ServiceID     string `json:"serviceId"`
	Source        string `json:"executionSource"`
}

type NetworkDecision struct {
	CandidateRuleID   string `json:"candidateRuleId,omitempty"`
	CandidateRuleName string `json:"candidateRuleName,omitempty"`
	DiagnosticPolicy
	Destination   DiagnosticTarget `json:"destination"`
	EnvironmentID string           `json:"environmentId"`
	ServiceID     string           `json:"serviceId"`
	Source        string           `json:"executionSource"`
	Connectivity  string           `json:"networkConnectivity"`
	Message       string           `json:"message"`
	Trace         []PolicyStage    `json:"trace,omitempty"`
}

type PolicySnapshot struct {
	Authorization         *NetworkAuthorization
	Version               string
	DeploymentFingerprint string
	DefaultAction         string
	Rules                 []NetworkRule
}

type NetworkPolicyProvider interface {
	NetworkPolicy(context.Context) (PolicySnapshot, error)
}

type portRange struct{ first, last int }

func parsePorts(value string) ([]portRange, error) {
	if value == All {
		return []portRange{{1, 65535}}, nil
	}
	parts := strings.Split(value, ",")
	if len(parts) > 64 {
		return nil, errors.New("Select up to 64 ports or ranges.")
	}
	ranges := make([]portRange, 0, len(parts))
	for _, part := range parts {
		a, b, hasEnd := strings.Cut(strings.TrimSpace(part), "-")
		first, err := strconv.Atoi(a)
		if err != nil || first < 1 || first > 65535 || strconv.Itoa(first) != a {
			return nil, errors.New("Ports must be between 1 and 65535.")
		}
		last := first
		if hasEnd {
			last, err = strconv.Atoi(b)
			if err != nil || last < first || last > 65535 || strconv.Itoa(last) != b {
				return nil, errors.New("Enter a valid ascending port range.")
			}
		}
		ranges = append(ranges, portRange{first, last})
	}
	return ranges, nil
}

func normalizeHost(host string) (string, error) {
	if err := address.ValidateHost(host); err != nil {
		return "", err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().String(), nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if strings.Trim(host, "0123456789.") == "" {
		return "", errors.New("Use a canonical IP address or exact DNS hostname.")
	}
	return host, nil
}

func NormalizeNetworkRule(rule *NetworkRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.Justification = strings.TrimSpace(rule.Justification)
	rule.Description = strings.TrimSpace(rule.Description)
	if rule.Name == "" || len(rule.Name) > 120 || rule.Justification == "" || len(rule.Justification) > 1000 || len(rule.Description) > 1000 {
		return errors.New("A name and justification within the allowed lengths are required.")
	}
	if rule.Action != "Allow" && rule.Action != "Deny" {
		return errors.New("Select Allow or Deny.")
	}
	if rule.Source != "Core" && rule.Source != All && !(rule.Source == "Agent" && (rule.Protocol == "tcp" || rule.Protocol == "tls")) {
		return errors.New("Agent execution requires TCP or TLS.")
	}
	if rule.EnvironmentID == "" || rule.ServiceID == "" {
		return errors.New("Select an environment and service scope explicitly.")
	}
	switch rule.DestinationType {
	case "IP":
		ip, err := netip.ParseAddr(strings.TrimSpace(rule.Destination))
		if err != nil || ip.Zone() != "" {
			return errors.New("Enter a valid IPv4 or IPv6 address.")
		}
		rule.Destination = ip.Unmap().String()
	case "CIDR":
		p, err := netip.ParsePrefix(strings.TrimSpace(rule.Destination))
		if err != nil || p.Addr().Is4In6() || p.Bits() == 0 && rule.Action == "Allow" {
			return errors.New("Enter a valid scoped IPv4 or IPv6 network.")
		}
		rule.Destination = p.Masked().String()
	case "Hostname":
		host, err := normalizeHost(strings.TrimSpace(rule.Destination))
		if err != nil {
			return err
		}
		if _, err := netip.ParseAddr(host); err == nil {
			return errors.New("Select IP for a numeric address.")
		}
		rule.Destination = host
	default:
		return errors.New("Select IP, CIDR or Hostname.")
	}
	rule.Ports = strings.ReplaceAll(strings.TrimSpace(rule.Ports), " ", "")
	if _, err := parsePorts(rule.Ports); err != nil {
		return err
	}
	if !supportedPolicyProtocol(rule.Protocol) {
		return errors.New("Select a supported connection protocol.")
	}
	if rule.ExpiresAt != nil {
		utc := rule.ExpiresAt.UTC()
		rule.ExpiresAt = &utc
	}
	return nil
}

func supportedPolicyProtocol(protocol string) bool {
	if protocol == All || protocol == "secret-provider-https" {
		return true
	}
	for _, p := range providers {
		if protocol == p.ID && protocol != "dns" && protocol != "sql-server" && protocol != "mongodb" && protocol != "rabbitmq" {
			return true
		}
	}
	return false
}

func (r NetworkRule) scopeMatches(c ConnectionScope, now time.Time) bool {
	if !r.Enabled || r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
		return false
	}
	// The previous "*" choice granted Core execution only. An Agent allow is always explicit.
	if c.Source == "Agent" && r.Action == "Allow" && r.Source != "Agent" {
		return false
	}
	protocolMatches := r.Protocol == All || r.Protocol == c.Protocol || r.Protocol == "https" && c.Protocol == "secret-provider-https" && r.Action == "Deny"
	if !protocolMatches || r.EnvironmentID != All && r.EnvironmentID != c.EnvironmentID || r.ServiceID != All && r.ServiceID != c.ServiceID || r.Source != All && r.Source != c.Source {
		return false
	}
	if c.Protocol == "dns" && c.Port == 0 {
		return r.Ports == All
	}
	ports, _ := parsePorts(r.Ports)
	for _, p := range ports {
		if int(c.Port) >= p.first && int(c.Port) <= p.last {
			return true
		}
	}
	return false
}

func (r NetworkRule) matches(host string, ip netip.Addr) bool {
	switch r.DestinationType {
	case "Hostname":
		return r.Destination == host
	case "IP":
		return ip.IsValid() && r.Destination == ip.String()
	case "CIDR":
		p, err := netip.ParsePrefix(r.Destination)
		return err == nil && p.Contains(ip)
	}
	return false
}

func (r NetworkRule) MatchesDestination(host string) bool {
	normalized, err := normalizeHost(host)
	if err != nil {
		return false
	}
	ip, _ := netip.ParseAddr(normalized)
	if r.ID == "system:protected" {
		return protectedHost(normalized) || ip.IsValid() && (address.ProtectedAddressReason(ip) != "" || ip.IsLoopback())
	}
	return r.matches(normalized, ip)
}

func protectedHost(host string) bool {
	return host == "metadata.google.internal" || host == "instance-data.ec2.internal" || host == "metadata.azure.internal"
}

// AgentAddress limits distributed jobs to a literal that both policy engines can evaluate.
func AgentAddress(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.String() == host && !ip.Is4In6() && !ip.IsLoopback() && ip.Zone() == "" && address.ProtectedAddressReason(ip) == ""
}

func (e *Executor) EvaluatePolicy(ctx context.Context, c ConnectionScope) (NetworkDecision, error) {
	return e.evaluatePolicy(ctx, c, nil)
}

// ExplainPolicy performs the same checks as execution's policy evaluator using
// only the supplied host and the current policy snapshot.
func (e *Executor) ExplainPolicy(ctx context.Context, c ConnectionScope) (NetworkDecision, error) {
	trace := newPolicyTrace()
	result, err := e.evaluatePolicy(ctx, c, trace)
	if err == nil {
		for i := range trace {
			if trace[i].Status == "Not reached" {
				trace[i].Message = "An earlier stage determined the decision or requires additional evidence."
			}
		}
		result.Trace = trace
	}
	return result, err
}

func (e *Executor) evaluatePolicy(ctx context.Context, c ConnectionScope, trace policyTrace) (NetworkDecision, error) {
	host, err := normalizeHost(c.Host)
	if err != nil {
		return NetworkDecision{}, err
	}
	if c.Port < 1 || c.Port > 65535 || !supportedPolicyProtocol(c.Protocol) || c.Protocol == All || (c.Source != "Core" && c.Source != "Agent") || c.EnvironmentID == "" || (c.ServiceID == "" && c.Protocol != "secret-provider-https") {
		return NetworkDecision{}, errors.New("Select a port, protocol, environment, service and supported executor.")
	}
	c.Host = host
	ip, _ := netip.ParseAddr(host)
	if c.Source == "Agent" && (!AgentAddress(host) || c.Protocol != "tcp" && c.Protocol != "tls") {
		return NetworkDecision{}, errors.New("Agent v0.1 requires an approved non-loopback IP and TCP or TLS.")
	}
	s, err := e.snapshot(ctx)
	if err != nil {
		return NetworkDecision{}, ErrNetworkPolicyUnavailable
	}
	if c.Source == "Agent" {
		trace.set(traceSource, "Passed", "The target meets the Core-side Agent address and protocol requirements.", "")
	} else {
		trace.set(traceSource, "Not applicable", "This connection uses Core.", "")
		trace.set(traceLocal, "Not applicable", "This connection uses Core.", "")
	}
	result := e.evaluateConnection(c, ip, s, time.Now(), trace)
	if c.Source == "Agent" && result.Decision == "Allowed" {
		trace.set(traceLocal, "Indeterminate", "The assigned agent and its installed executor policy are checked independently during execution.", "")
	}
	return result, nil
}

func (e *Executor) snapshot(ctx context.Context) (PolicySnapshot, error) {
	if e.provider == nil {
		return PolicySnapshot{Version: "deployment"}, nil
	}
	s, err := e.provider.NetworkPolicy(ctx)
	if err == nil && s.DeploymentFingerprint != "" && s.DeploymentFingerprint != e.deploymentFingerprint {
		return PolicySnapshot{}, errors.New("deployment policy version mismatch")
	}
	if err == nil {
		err = e.validateAuthorization(s)
	}
	return s, err
}

func (e *Executor) evaluate(c ConnectionScope, ip netip.Addr, s PolicySnapshot, now time.Time) NetworkDecision {
	return e.evaluateConnection(c, ip, s, now, nil)
}

func (e *Executor) evaluateConnection(c ConnectionScope, ip netip.Addr, s PolicySnapshot, now time.Time, trace policyTrace) NetworkDecision {
	ip = ip.Unmap()
	runtimeManaged := e.runtimeManaged(s)
	d := NetworkDecision{Destination: c.DiagnosticTarget, EnvironmentID: c.EnvironmentID, ServiceID: c.ServiceID, Source: c.Source, Connectivity: "NotTested"}
	result := func(decision, reason, origin, setting, message string) NetworkDecision {
		d.DiagnosticPolicy = DiagnosticPolicy{Decision: decision, ReasonCode: reason, Origin: origin, Setting: setting, Version: s.Version}
		d.Message = message
		return d
	}
	protected := func(reason, message string) NetworkDecision {
		trace.set(traceProtected, "Denied", message, "Protected destinations")
		out := result("Denied", reason, "System", "built-in destination restrictions", message)
		out.MatchedRuleID, out.MatchedRuleName = "system:protected", "Protected destinations"
		return out
	}
	if protectedHost(c.Host) {
		return protected("ExplicitDenyRule", "The destination is protected by Alauda.")
	}
	if ip.IsValid() {
		if reason := address.ProtectedAddressReason(ip); reason != "" {
			return protected(reason, "The address is protected by Alauda.")
		}
		if ip.IsLoopback() && !slices.ContainsFunc(e.prefixes, func(p netip.Prefix) bool { return p.Addr().IsLoopback() && p.Contains(ip) }) && !(e.networkDeployment != nil && e.networkDeployment.CeilingEnabled && slices.ContainsFunc(e.ceilingPrefixes, func(p netip.Prefix) bool { return p.Addr().IsLoopback() && p.Contains(ip) })) {
			return protected("AddressRangeDenied", "Loopback requires explicit deployment authorization.")
		}
	}
	if ip.IsValid() {
		trace.set(traceProtected, "Passed", "The supplied address is outside protected ranges.", "")
	} else {
		trace.set(traceProtected, "Indeterminate", "Returned addresses must be checked against protected ranges.", "")
	}
	if e.invalidPolicy || e.validateAuthorization(s) != nil {
		trace.set(traceDeployment, "Denied", "The deployment policy is invalid.", "")
		return result("Denied", "PolicyConfigurationError", "Deployment", "health outbound policy", "The deployment policy is invalid.")
	}
	if c.Protocol == "dns" {
		if !e.dnsNames[c.Host] {
			return result("Denied", "DeploymentDnsDenied", "Deployment", "health.allowedDnsNames", "The DNS question is outside the deployment allowlist.")
		}
		for _, rule := range s.Rules {
			if rule.Action == "Deny" && rule.scopeMatches(c, now) && rule.matches(c.Host, ip) {
				out := result("Denied", "ExplicitDenyRule", rule.Origin, "network policies", "A deny rule applies to this DNS question.")
				out.MatchedRuleID, out.MatchedRuleName = rule.ID, rule.Name
				return out
			}
		}
		return result("Allowed", "ResolverOnly", "System", "", "Only the Core resolver is used.")
	}
	if runtimeManaged && trace != nil {
		trace[traceDeployment].Layer = "External deployment restrictions"
	}
	if e.networkDeployment != nil && e.networkDeployment.CeilingEnabled {
		if len(e.ceilingPrefixes) == 0 || ip.IsValid() && !slices.ContainsFunc(e.ceilingPrefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			trace.set(traceDeployment, "Denied", "The address is outside the explicit external deployment ceiling.", "")
			return result("Denied", "ExternalDeploymentDenied", "Deployment", "networkSecurity.deploymentCeiling.allowedNetworks", "The external deployment ceiling denies this destination. Only the deployment operator can change it.")
		}
	}
	if !runtimeManaged && len(e.prefixes) == 0 {
		trace.set(traceDeployment, "Denied", "No deployment networks authorize outbound connections.", "")
		return result("Denied", "DeploymentNetworkDenied", "Deployment", "health.allowedNetworks", "The deployment has not authorized outbound destination networks.")
	}
	if len(e.ports) > 0 && !e.ports[int(c.Port)] {
		trace.set(traceDeployment, "Denied", "The port is outside health.allowedPorts.", "Deployment port restriction")
		out := result("Denied", "PortNotAllowed", "Deployment", "health.allowedPorts", "The port is outside the deployment allowlist.")
		out.MatchedRuleID, out.MatchedRuleName = "deployment:ports", "Deployment port restriction"
		return out
	}
	if !runtimeManaged && ip.IsValid() && len(e.prefixes) > 0 && !e.inAllowedRange(ip) {
		trace.set(traceDeployment, "Denied", "The address is outside health.allowedNetworks.", "")
		reason := "DeploymentNetworkDenied"
		if e.provider == nil {
			reason = "NoMatchingAllowRule"
		}
		return result("Denied", reason, "Deployment", "health.allowedNetworks", "The address is outside the deployment allowlist.")
	}
	if runtimeManaged && (e.networkDeployment == nil || !e.networkDeployment.CeilingEnabled) {
		trace.set(traceDeployment, "Not applicable", "No external network ceiling is configured. Mandatory protections and destination eligibility still apply.", "")
	} else if ip.IsValid() {
		trace.set(traceDeployment, "Passed", "The address and port meet the deployment limits.", "")
	} else {
		trace.set(traceDeployment, "Indeterminate", "The port meets the deployment limits. Resolved addresses still need authorization.", "")
	}
	decisionFromRule := func(rule NetworkRule, decision, reason string) NetworkDecision {
		out := result(decision, reason, rule.Origin, "network policies", fmt.Sprintf("%s by an explicit network policy.", decision))
		out.MatchedRuleID, out.MatchedRuleName = rule.ID, rule.Name
		return out
	}
	candidate := false
	var hostnameGrant *NetworkRule
	var hostnameCandidate *NetworkRule
	for _, rule := range s.Rules {
		if !rule.scopeMatches(c, now) {
			continue
		}
		if rule.Action == "Deny" && rule.matches(c.Host, ip) {
			trace.set(traceDeny, "Denied", "An active Deny rule matches the connection.", rule.Name)
			return decisionFromRule(rule, "Denied", "ExplicitDenyRule")
		}
		if rule.Action == "Allow" {
			candidate = candidate || rule.DestinationType != "Hostname" || rule.matches(c.Host, ip)
			if rule.DestinationType == "Hostname" && rule.matches(c.Host, ip) {
				r := rule
				hostnameCandidate = &r
			}
			if exactHostnameGrant(c, rule, now) {
				r := rule
				hostnameGrant = &r
			}
		}
	}
	if ip.IsValid() {
		trace.set(traceDeny, "Passed", "No active Deny rule matches.", "")
	} else {
		trace.set(traceDeny, "Indeterminate", "No active Deny matches the hostname. IP rules depend on DNS results.", "")
	}
	// All application provider consumers use the same exact-origin grant check.
	// Global environment scope is explicit, while legacy protocol/source wildcards
	// retain their previous meaning and cannot grant provider credential egress.
	if c.Protocol == "secret-provider-https" && !c.deploymentProvider && !applicationProviderAllowed(c, s, now) {
		trace.set(traceAllow, "Denied", "No active Secret provider HTTPS Allow rule matches the exact origin, Core and effective environment.", "")
		return result("Denied", "NoMatchingAllowRule", "Default", "network policies", "An active Secret provider HTTPS Allow rule must match the exact host, port, Core and either this environment or Global scope. Service scope does not apply.")
	}
	if runtimeManaged {
		if !ip.IsValid() {
			eligibleNetworks := slices.ContainsFunc(s.Authorization.Networks, func(n ManagedNetwork) bool { return n.Enabled })
			trace.set(traceManaged, "Indeterminate", "Resolved addresses must belong to an enabled managed network unless an exact public hostname grant applies.", "")
			if s.Authorization.AllowPublicHostnames && hostnameGrant != nil {
				trace.set(tracePublic, "Candidate", "An exact matching hostname Allow exists. Public address classification and any external ceiling still require runtime DNS evidence.", hostnameGrant.Name)
			} else if !s.Authorization.AllowPublicHostnames {
				trace.set(tracePublic, "Not applicable", "Explicit public hostname eligibility is disabled.", "")
			} else {
				trace.set(tracePublic, "Not applicable", "No active exact hostname Allow matches this purpose, protocol, port, environment and source.", "")
			}
			if !eligibleNetworks && (!s.Authorization.AllowPublicHostnames || hostnameGrant == nil) {
				reason, setting, message := "ManagedNetworkDenied", "networkAuthorization.networks", "No managed networks can make this destination eligible. Review Manage networks."
				if hostnameGrant != nil && !s.Authorization.AllowPublicHostnames {
					reason, setting, message = "PublicHostnameAuthorizationDisabled", "networkAuthorization.allowPublicHostnames", "Public hostname authorization is disabled and no managed networks are enabled. Review Manage networks."
				}
				return result("Denied", reason, "Application", setting, message)
			}
		} else {
			networkEligible := s.Authorization.Contains(ip)
			publicEligible := s.Authorization.AllowPublicHostnames && hostnameGrant != nil && publicHostnameAddress(ip)
			if networkEligible {
				trace.set(traceManaged, "Passed", "An enabled managed network covers the address. Separate connection authorization is still required.", "")
				trace.set(tracePublic, "Not applicable", "Network membership provides eligibility; no public-hostname exception is needed.", "")
			} else if publicEligible {
				trace.set(traceManaged, "Not applicable", "No managed network covers the address.", "")
				trace.set(tracePublic, "Passed", "A public address and an active exact hostname Allow provide eligibility.", hostnameGrant.Name)
			} else {
				trace.set(traceManaged, "Denied", "No enabled managed network covers the resolved address.", "")
				reason, setting, message := "ManagedNetworkDenied", "networkAuthorization.networks", "No managed network covers the destination, and no applicable public-hostname eligibility applies. Review Manage networks."
				if hostnameGrant != nil && publicHostnameAddress(ip) && !s.Authorization.AllowPublicHostnames {
					reason, setting, message = "PublicHostnameAuthorizationDisabled", "networkAuthorization.allowPublicHostnames", "Explicit public hostname authorization is disabled. Review Manage networks."
				}
				trace.set(tracePublic, "Denied", "The public-hostname eligibility requirements are not satisfied.", "")
				return result("Denied", reason, "Application", setting, message)
			}
		}
	} else {
		trace.set(traceManaged, "Not applicable", "Deployment-managed mode retains the legacy network boundary.", "")
		trace.set(tracePublic, "Not applicable", "Public hostname eligibility requires an explicit transition to runtime-managed mode.", "")
	}
	defaultAllow := s.DefaultAction == "Allow" && c.Source == "Core" && c.Protocol != "secret-provider-https"
	if !ip.IsValid() && (candidate || !runtimeManaged && !e.boundaryOnly && len(e.prefixes) > 0 || defaultAllow) {
		trace.set(traceDNS, "Indeterminate", "Runtime DNS evidence is required. Every returned address must pass all authorization layers before dialing.", "")
		if hostnameCandidate != nil {
			d.CandidateRuleID, d.CandidateRuleName = hostnameCandidate.ID, hostnameCandidate.Name
			trace.set(traceAllow, "Candidate", "An active hostname Allow is a candidate, not a confirmed IP authorization.", hostnameCandidate.Name)
		}
		return result("Indeterminate", "ResolutionRequired", "System", "", "Runtime DNS validation of every returned address is required; connectivity has not been tested.")
	}
	for _, rule := range s.Rules {
		if rule.Action != "Allow" || !rule.scopeMatches(c, now) || !rule.matches(c.Host, ip) {
			continue
		}
		if c.Protocol == "secret-provider-https" && !c.deploymentProvider && !providerRuleMatches(c, rule, now) {
			continue
		}

		if !runtimeManaged && rule.DestinationType == "Hostname" && (ip.IsPrivate() || carrierRange.Contains(ip) || !ip.IsGlobalUnicast()) && !e.inAllowedRange(ip) {
			continue
		}
		trace.set(traceAllow, "Passed", "An active Allow rule matches the connection.", rule.Name)
		return decisionFromRule(rule, "Allowed", "DestinationAllowed")
	}
	trace.set(traceAllow, "Not applicable", "No active Allow rule matches.", "")
	if !runtimeManaged && c.Source != "Agent" && ip.IsValid() && e.inAllowedRange(ip) && !e.boundaryOnly {
		out := result("Allowed", "DestinationAllowed", "Deployment", "health.allowedNetworks", "The address matches an explicit deployment authorization.")
		for _, prefix := range e.prefixes {
			if prefix.Contains(ip) {
				out.MatchedRuleID = "deployment:" + prefix.String()
				out.MatchedRuleName = prefix.String()
				trace.set(traceInherited, "Passed", "The deployment prefix is also an inherited Core authorization.", prefix.String())
				break
			}
		}
		return out
	}
	trace.set(traceInherited, "Not applicable", "No inherited deployment authorization applies.", "")
	if defaultAllow && ip.IsValid() {
		trace.set(traceDefault, "Passed", "Default allow authorizes this Core destination within the mandatory limits.", "")
		return result("Allowed", "DefaultAllow", "Default", "default network policy", "The destination is within mandatory limits and no explicit Deny rule matches.")
	}
	if c.Source == "Agent" || c.Protocol == "secret-provider-https" {
		trace.set(traceDefault, "Not applicable", "This source or protocol retains its existing authorization requirements.", "")
		return result("Denied", "NoMatchingAllowRule", "Default", "network policies", "This connection requires an applicable network authorization.")
	}
	trace.set(traceDefault, "Denied", "Default deny requires an applicable Allow rule.", "")
	return result("Denied", "NoMatchingAllowRule", "Default", "default network policy", "No active policy allows this destination.")
}

func (e *Executor) DeploymentFingerprint() string { return e.deploymentFingerprint }

func (e *Executor) fingerprint() string {
	prefixes := make([]string, 0, len(e.prefixes))
	for _, p := range e.prefixes {
		prefixes = append(prefixes, p.String())
	}
	slices.Sort(prefixes)
	ports := make([]int, 0, len(e.ports))
	for p := range e.ports {
		ports = append(ports, p)
	}
	slices.Sort(ports)
	names := make([]string, 0, len(e.dnsNames))
	for name := range e.dnsNames {
		names = append(names, name)
	}
	slices.Sort(names)
	// The last element preserves the deployed mandatory-ceiling fingerprint format.
	values := []any{names, slices.Compact(prefixes), ports, e.invalidPolicy, e.boundaryOnly, true}
	if e.networkDeployment != nil {
		ceiling := []string{}
		for _, p := range e.ceilingPrefixes {
			ceiling = append(ceiling, p.String())
		}
		slices.Sort(ceiling)
		ceiling = slices.Compact(ceiling)
		if e.networkDeployment.ManagementMode == RuntimeManaged {
			loopback := []string{}
			for _, p := range e.prefixes {
				if p.Addr().IsLoopback() {
					loopback = append(loopback, p.String())
				}
			}
			values[1] = loopback
			values[4] = true
		}
		values = append(values, e.networkDeployment.ManagementMode, e.networkDeployment.CeilingEnabled, ceiling)
	}
	raw, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (e *Executor) BuiltinNetworkRules() []NetworkRule {
	rules := []NetworkRule{{ID: "system:protected", Name: "Protected destinations", Action: "Deny", Destination: "Protected addresses and metadata", Ports: All, Protocol: All, EnvironmentID: All, ServiceID: All, Source: All, Enabled: true, SystemManaged: true, Origin: "System"}}
	seen := map[string]bool{}
	for _, p := range e.prefixes {
		if e.networkDeployment != nil && e.networkDeployment.ManagementMode == RuntimeManaged {
			break
		}
		if seen[p.String()] {
			continue
		}
		seen[p.String()] = true
		name, description := p.String(), "Explicit deployment CIDR authorization."
		if e.boundaryOnly {
			name, description = "Boundary: "+name, "Mandatory deployment boundary. A separate custom Allow rule is required."
		}
		rules = append(rules, NetworkRule{ID: "deployment:" + p.String(), Name: name, Description: description, Action: "Allow", DestinationType: "CIDR", Destination: p.String(), Ports: All, Protocol: All, EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true, SystemManaged: true, Origin: "Deployment"})
	}
	if len(e.ports) > 0 {
		ports := make([]int, 0, len(e.ports))
		for p := range e.ports {
			ports = append(ports, p)
		}
		slices.Sort(ports)
		text := make([]string, 0, len(ports))
		for _, p := range ports {
			text = append(text, strconv.Itoa(p))
		}
		rules = append(rules, NetworkRule{ID: "deployment:ports", Name: "Deployment port restriction", Description: "Only the listed ports are permitted by the deployment.", Action: "Deny", Destination: "Other destination ports", Ports: "Except " + strings.Join(text, ", "), Protocol: All, EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true, SystemManaged: true, Origin: "Deployment"})
	}
	return rules
}

func (e *Executor) PreviewNetworkRule(ctx context.Context, candidate NetworkRule) ([]string, error) {
	s, err := e.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	warnings := []string{}
	if candidate.Action == "Allow" && !e.runtimeManaged(s) && len(e.prefixes) == 0 {
		warnings = append(warnings, "The deployment has not authorized any destination networks. This rule cannot permit a connection.")
	}
	if candidate.EnvironmentID == All || candidate.ServiceID == All || candidate.Source == All {
		warnings = append(warnings, "The rule applies across the selected all-environments, all-services or all-sources scope.")
	}
	ports, _ := parsePorts(candidate.Ports)
	for _, p := range ports {
		if p.last-p.first >= 100 {
			warnings = append(warnings, "The rule includes an extensive port range.")
			break
		}
	}
	if len(e.ports) > 0 {
		warnings = append(warnings, "The deployment port allowlist remains a mandatory limit.")
	}
	if e.runtimeManaged(s) {
		warnings = append(warnings, "Managed network eligibility and mandatory security protections apply.")
		if s.Authorization.AllowPublicHostnames && candidate.Action == "Allow" && candidate.Enabled && candidate.DestinationType == "Hostname" && !strings.Contains(candidate.Destination, "*") && (candidate.ExpiresAt == nil || candidate.ExpiresAt.After(time.Now())) && candidate.Protocol != All && candidate.Source != All {
			warnings = append(warnings, "This rule may authorize dynamically resolved public addresses. Mandatory protections and explicit denials remain enforced.")
		}
		if e.networkDeployment.CeilingEnabled {
			warnings = append(warnings, "External deployment restrictions remain enforced.")
		}
	} else if len(e.prefixes) > 0 {
		warnings = append(warnings, "External deployment restrictions remain enforced.")
	}
	if protectedHost(candidate.Destination) {
		warnings = append(warnings, "A protected system restriction denies this hostname.")
	}
	if ip, err := netip.ParseAddr(candidate.Destination); err == nil && address.ProtectedAddressReason(ip) != "" {
		warnings = append(warnings, "A protected system restriction denies this address.")
	}
	for _, r := range s.Rules {
		if r.ID == candidate.ID || !r.Enabled || r.ExpiresAt != nil && !r.ExpiresAt.After(time.Now()) ||
			!scopesOverlap(r.EnvironmentID, candidate.EnvironmentID) || !scopesOverlap(r.ServiceID, candidate.ServiceID) ||
			!scopesOverlap(r.Source, candidate.Source) || !scopesOverlap(r.Protocol, candidate.Protocol) ||
			!networkDestinationsOverlap(r, candidate) {
			continue
		}
		match := false
		other, _ := parsePorts(r.Ports)
		for _, x := range ports {
			for _, y := range other {
				if x.first <= y.last && y.first <= x.last {
					match = true
				}
			}
		}
		if !match {
			continue
		}
		if candidate.Action == "Allow" && r.Action == "Deny" {
			warnings = append(warnings, "Overlapping deny rule: "+r.Name)
		}
		if candidate.Action == "Allow" && r.Action == "Allow" && r.Destination == candidate.Destination && r.EnvironmentID == candidate.EnvironmentID &&
			r.ServiceID == candidate.ServiceID && r.Source == candidate.Source && r.Protocol == candidate.Protocol && r.Ports == candidate.Ports {
			warnings = append(warnings, "Duplicate authorization: "+r.Name)
		}
	}
	return warnings, nil
}

func scopesOverlap(a, b string) bool { return a == b || a == All || b == All }

func networkDestinationsOverlap(a, b NetworkRule) bool {
	if a.DestinationType == "Hostname" || b.DestinationType == "Hostname" {
		return a.DestinationType == b.DestinationType && a.Destination == b.Destination
	}
	prefix := func(r NetworkRule) netip.Prefix {
		if p, err := netip.ParsePrefix(r.Destination); err == nil {
			return p
		}
		if ip, err := netip.ParseAddr(r.Destination); err == nil {
			return netip.PrefixFrom(ip, ip.BitLen())
		}
		return netip.Prefix{}
	}
	return prefix(a).Overlaps(prefix(b))
}
