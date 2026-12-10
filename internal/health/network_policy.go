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
	Destinations     []NetworkDestination `json:"destinations,omitempty"`
	Protocols        []string             `json:"protocols,omitempty"`
	EnvironmentIDs   []string             `json:"environmentIds,omitempty"`
	ExecutionSources []string             `json:"executionSources,omitempty"`
	HTTPMethods      []string             `json:"httpMethods,omitempty"`
	LegacyPublicOnly bool                 `json:"legacyPublicOnly,omitempty"`
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Description      string               `json:"description,omitempty"`
	Justification    string               `json:"justification"`
	Action           string               `json:"action"`
	DestinationType  string               `json:"destinationType"`
	Destination      string               `json:"destination"`
	Ports            string               `json:"ports"`
	Protocol         string               `json:"protocol"`
	EnvironmentID    string               `json:"environmentId"`
	ServiceID        string               `json:"serviceId"`
	Source           string               `json:"executionSource"`
	Enabled          bool                 `json:"enabled"`
	SystemManaged    bool                 `json:"isSystemManaged"`
	Origin           string               `json:"origin"`
	ExpiresAt        *time.Time           `json:"expiresAtUtc,omitempty"`
	CreatedAt        time.Time            `json:"createdAtUtc"`
	CreatedBy        string               `json:"createdBy"`
	UpdatedAt        time.Time            `json:"updatedAtUtc"`
	UpdatedBy        string               `json:"updatedBy"`
	Version          int64                `json:"version"`
}

type ConnectionScope struct {
	// Deployment profiles retain their existing inherited authorization mechanism.
	deploymentProvider bool
	directCheck        bool
	DiagnosticTarget
	EnvironmentID string `json:"environmentId"`
	ServiceID     string `json:"serviceId"`
	Source        string `json:"executionSource"`
	AgentID       string `json:"agentId,omitempty"`
	HTTPPath      string `json:"httpPath,omitempty"`
	HTTPMethod    string `json:"httpMethod,omitempty"`
}

type RuleDiagnostic struct {
	RuleID     string          `json:"ruleId"`
	RuleName   string          `json:"ruleName"`
	Action     string          `json:"action"`
	Origin     string          `json:"origin"`
	Matched    bool            `json:"matched"`
	Attributes []RuleAttribute `json:"attributes"`
}
type RuleAttribute struct {
	Attribute string `json:"attribute"`
	Status    string `json:"status"`
	Expected  string `json:"expected"`
	Requested string `json:"requested"`
}

type NetworkDecision struct {
	hostnameGrant     bool
	GrantExpiresAt    *time.Time       `json:"-"`
	Resolution        string           `json:"recommendedResolution,omitempty"`
	ResolvedAddress   string           `json:"resolvedAddress,omitempty"`
	StaticMatch       string           `json:"staticPolicyMatch,omitempty"`
	StaticOutcome     string           `json:"staticOutcome,omitempty"`
	EvaluatedAt       *time.Time       `json:"evaluatedAtUtc,omitempty"`
	Hypothetical      bool             `json:"hypothetical,omitempty"`
	DraftMatched      bool             `json:"draftMatched,omitempty"`
	Authorization     string           `json:"effectiveAuthorization,omitempty"`
	Pending           []string         `json:"pendingRuntimeValidations,omitempty"`
	RuleDiagnostics   []RuleDiagnostic `json:"ruleDiagnostics,omitempty"`
	CandidateRuleID   string           `json:"candidateRuleId,omitempty"`
	CandidateRuleName string           `json:"candidateRuleName,omitempty"`
	DiagnosticPolicy
	Destination   DiagnosticTarget  `json:"destination"`
	EnvironmentID string            `json:"environmentId"`
	ServiceID     string            `json:"serviceId"`
	Source        string            `json:"executionSource"`
	Connectivity  string            `json:"networkConnectivity"`
	Message       string            `json:"message"`
	Trace         []PolicyStage     `json:"trace,omitempty"`
	Mode          string            `json:"evaluationMode,omitempty"`
	DNSStatus     string            `json:"dnsStatus,omitempty"`
	AddressStatus string            `json:"destinationSecurity,omitempty"`
	Addresses     []AddressEvidence `json:"addresses,omitempty"`
	CanRunSaved   bool              `json:"canRunSavedCheck,omitempty"`
	AssignedAgent *AgentExecution   `json:"assignedAgent,omitempty"`
}

type AgentExecution struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Hostname     string `json:"hostname"`
	Connectivity string `json:"connectivity"`
	Readiness    string `json:"readiness"`
	Reason       string `json:"reasonCode,omitempty"`
}

const (
	PolicyEvaluationMode      = "policy-only"
	DestinationValidationMode = "validate-destination"
)

type AddressEvidence struct {
	Address string `json:"address"`
	DiagnosticPolicy
	Message string `json:"message"`
}

type NetworkRuleDraft struct {
	Rule      NetworkRule
	ReplaceID string
}

var ErrDraftRuleChanged = errors.New("The rule changed or is no longer available. Reopen it before evaluating.")

// withDraft selects a hypothetical rule set without mutating the published snapshot.
func (s PolicySnapshot) withDraft(draft NetworkRuleDraft, c ConnectionScope, ip netip.Addr, now time.Time) (PolicySnapshot, string, error) {
	rule := draft.Rule
	if err := NormalizeNetworkRule(&rule); err != nil {
		return s, "", err
	}
	scope := rule
	scope.Enabled, scope.ExpiresAt = true, nil
	// A wildcard source can cover this administrative example even when the
	// runtime evaluator requires an explicit Agent Allow.
	scope.Action = "Deny"
	if c.EnvironmentID == All || c.Protocol != "secret-provider-https" && c.ServiceID == All ||
		!scope.scopeMatches(c, now) || rule.destinationMatch(c, ip, true) == noDestination {
		return s, "", errors.New("Select a concrete connection within the draft rule's destination, ports, protocol and scope.")
	}
	rule.ID, rule.Origin, rule.SystemManaged, rule.LegacyPublicOnly = "draft:rule", "Draft", false, false
	s.Rules = slices.Clone(s.Rules)
	if draft.ReplaceID == "" {
		s.Rules = append(s.Rules, rule)
		return s, rule.ID, nil
	}
	index := slices.IndexFunc(s.Rules, func(r NetworkRule) bool { return r.ID == draft.ReplaceID })
	if index < 0 || s.Rules[index].SystemManaged || s.Rules[index].Origin != "Custom" ||
		s.Rules[index].Version != rule.Version || rule.Version < 1 {
		return s, "", ErrDraftRuleChanged
	}
	rule.ID, rule.LegacyPublicOnly = draft.ReplaceID, s.Rules[index].LegacyPublicOnly
	s.Rules[index] = rule
	return s, rule.ID, nil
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
	if rule.Name == "" || len(rule.Name) > 120 || len(rule.Justification) > 1000 || len(rule.Description) > 1000 {
		return errors.New("A name is required; name, optional justification and description must be within the allowed lengths.")
	}
	if rule.Action != "Allow" && rule.Action != "Deny" {
		return errors.New("Select Allow or Deny.")
	}
	if err := rule.normalizeScope(); err != nil {
		return err
	}
	rule.Ports = strings.ReplaceAll(strings.TrimSpace(rule.Ports), " ", "")
	if _, err := parsePorts(rule.Ports); err != nil {
		return err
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
		if protocol == p.ID && protocol != "dns" && protocol != "sql-server" && protocol != "mongodb" {
			return true
		}
	}
	return false
}

// ruleScopeMatch supplies both enforcement and diagnostic attribute semantics.
type ruleScopeMatch struct{ active, protocol, environment, service, source, port bool }

func (m ruleScopeMatch) matches() bool {
	return m.active && m.protocol && m.environment && m.service && m.source && m.port
}
func (r NetworkRule) scopeAttributes(c ConnectionScope, now time.Time) ruleScopeMatch {
	m := ruleScopeMatch{
		active:      r.Enabled && (r.ExpiresAt == nil || r.ExpiresAt.After(now)),
		protocol:    r.protocolMatches(c),
		environment: r.HasEnvironment(c.EnvironmentID),
		service:     r.ServiceID == All || r.ServiceID == c.ServiceID,
		source:      r.sourceMatches(c) && r.methodMatches(c.HTTPMethod),
	}
	return m
}
func (r NetworkRule) portMatches(c ConnectionScope) bool {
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
func (r NetworkRule) matchScope(c ConnectionScope, now time.Time) ruleScopeMatch {
	m := r.scopeAttributes(c, now)
	m.port = r.portMatches(c)
	return m
}
func (r NetworkRule) scopeMatches(c ConnectionScope, now time.Time) bool {
	return r.matchScope(c, now).matches()
}

func (r NetworkRule) matches(host string, ip netip.Addr) bool {
	return r.destinationMatch(ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: host}}, ip, false) != noDestination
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

// AgentAddress validates literals that both policy engines can evaluate.
func AgentAddress(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.String() == host && !ip.Is4In6() && !ip.IsLoopback() && ip.Zone() == "" && address.ProtectedAddressReason(ip) == ""
}

func AgentHostname(host string) bool {
	normalized, err := normalizeHost(host)
	if _, numeric := netip.ParseAddr(host); numeric == nil {
		return false
	}
	return err == nil && normalized == host && !protectedHost(host) && host != "localhost" && !strings.HasSuffix(host, ".localhost")
}

// EvaluateAgentPin checks the exact hostname/address pair at Core without
// resolving DNS. The lease binds the same pin in the installed definition.
func (e *Executor) EvaluateAgentPin(ctx context.Context, scope ConnectionScope, pin string) (NetworkDecision, error) {
	return e.EvaluateAgentDNS(ctx, scope, pin, "")
}

func (e *Executor) EvaluateAgentDNS(ctx context.Context, scope ConnectionScope, pin, dnsName string) (NetworkDecision, error) {
	if scope.Source != "Agent" || !AgentHostname(scope.Host) || !AgentAddress(pin) {
		return NetworkDecision{}, ErrAgentDestinationUnsupported
	}
	scope, _, err := normalizeEvaluationScope(scope)
	if err != nil {
		return NetworkDecision{}, err
	}
	s, err := e.snapshot(ctx)
	if err != nil {
		return NetworkDecision{}, ErrNetworkPolicyUnavailable
	}
	now := time.Now().UTC()
	ip := netip.MustParseAddr(pin)
	if dnsName != "" {
		if !AgentHostname(dnsName) || !strings.HasPrefix(dnsName, scope.Host+".") {
			return NetworkDecision{}, ErrAgentDestinationUnsupported
		}
		// A permit for the expanded name cannot bypass a deny on the short name.
		relative := e.evaluateConnection(scope, ip, s, now, nil)
		if relative.Decision == "Denied" && relative.ReasonCode != "NoMatchingAllowRule" {
			return relative, nil
		}
		scope.Host = dnsName
	}
	return e.evaluatePolicyAt(scope, ip, s, now, nil, nil)
}

func (e *Executor) EvaluatePolicy(ctx context.Context, c ConnectionScope) (NetworkDecision, error) {
	return e.evaluatePolicy(ctx, c, nil, nil)
}

// ExplainPolicy performs the same checks as execution's policy evaluator using
// only the supplied host and the current policy snapshot.
func (e *Executor) ExplainPolicy(ctx context.Context, c ConnectionScope) (NetworkDecision, error) {
	return e.explainPolicy(ctx, c, nil)
}

func (e *Executor) ExplainDraftPolicy(ctx context.Context, c ConnectionScope, draft NetworkRuleDraft) (NetworkDecision, error) {
	return e.explainPolicy(ctx, c, &draft)
}

func (e *Executor) explainPolicy(ctx context.Context, c ConnectionScope, draft *NetworkRuleDraft) (NetworkDecision, error) {
	trace := newPolicyTrace()
	result, err := e.evaluatePolicy(ctx, c, trace, draft)
	if err != nil {
		return result, err
	}
	return explainPolicyDecision(result, trace), nil
}

func explainPolicyDecision(result NetworkDecision, trace policyTrace) NetworkDecision {
	for _, index := range []int{traceSource, traceProtected, traceDeployment, traceDeny, traceAllow, traceDefault, traceDNS, traceLocal} {
		if trace[index].Status == "Not reached" {
			trace[index].Message = "An earlier stage determined the decision or requires additional evidence."
		}
		result.Trace = append(result.Trace, trace[index])
	}
	result.Phase = "Static"
	// The evaluator can parse a supplied literal, but obtains no DNS evidence.
	result.ResolvedAddress = ""
	result.Resolution = networkResolution(result)
	result.Mode, result.DNSStatus, result.AddressStatus = PolicyEvaluationMode, "Not performed", "Not evaluated"
	if _, err := netip.ParseAddr(result.Destination.Host); err == nil {
		result.DNSStatus = "Not applicable"
	}
	return result
}

func normalizeEvaluationScope(c ConnectionScope) (ConnectionScope, netip.Addr, error) {
	host, err := normalizeHost(c.Host)
	if err != nil {
		return c, netip.Addr{}, err
	}
	dnsQuestion := c.Protocol == "dns" && c.Port == 0
	if (!dnsQuestion && (c.Port < 1 || c.Port > 65535)) || (!supportedPolicyProtocol(c.Protocol) && !dnsQuestion) || c.Protocol == All || (c.Source != "Core" && c.Source != "Agent") || c.EnvironmentID == "" || (c.ServiceID == "" && c.Protocol != "secret-provider-https" && !c.directCheck) {
		return c, netip.Addr{}, errors.New("Select a port, protocol, environment, service and supported executor.")
	}
	c.Host = host
	ip, _ := netip.ParseAddr(host)
	if dnsQuestion && ip.IsValid() {
		return c, ip, errors.New("DNS questions require an exact hostname.")
	}
	if c.Source == "Agent" && (!AgentAddress(host) && !AgentHostname(host) || !agentPolicyProtocol(c.Protocol) && !dnsQuestion) {
		return c, ip, ErrAgentDestinationUnsupported
	}
	return c, ip, nil
}

func agentPolicyProtocol(protocol string) bool {
	return slices.Contains([]string{"tcp", "tls", "http", "https"}, protocol)
}

var ErrAgentDestinationUnsupported = errors.New("Agent execution requires credentialless TCP, TLS, HTTP or HTTPS and an approved literal IP or an installed hostname pin.")

func (e *Executor) evaluatePolicy(ctx context.Context, c ConnectionScope, trace policyTrace, draft *NetworkRuleDraft) (NetworkDecision, error) {
	c, ip, err := normalizeEvaluationScope(c)
	if err != nil {
		return NetworkDecision{}, err
	}
	s, err := e.snapshot(ctx)
	if err != nil {
		return NetworkDecision{}, ErrNetworkPolicyUnavailable
	}
	return e.evaluatePolicyAt(c, ip, s, time.Now().UTC(), trace, draft)
}

func (e *Executor) evaluatePolicyAt(c ConnectionScope, ip netip.Addr, s PolicySnapshot, now time.Time, trace policyTrace, draft *NetworkRuleDraft) (NetworkDecision, error) {
	if c.Source == "Agent" {
		if ip.IsValid() {
			trace.set(traceSource, "Passed", "The target meets the Core-side Agent address and protocol requirements.", "")
		} else {
			trace.set(traceSource, "Indeterminate", "A hostname requires an Agent definition with an installed address pin.", "")
		}
	} else {
		trace.set(traceSource, "Not applicable", "This connection uses Core.", "")
		trace.set(traceLocal, "Not applicable", "This connection uses Core.", "")
	}
	if ip.IsValid() {
		trace.set(traceDNS, "Not applicable", "The destination is a literal IP; DNS resolution is not needed.", "")
	}
	var draftID string
	if draft != nil {
		var err error
		s, draftID, err = s.withDraft(*draft, c, ip, now)
		if err != nil {
			return NetworkDecision{}, err
		}
	}
	result := e.evaluateConnection(c, ip, s, now, trace)
	result.Phase = "Static"
	if trace != nil {
		result.EvaluatedAt = &now
		result.Hypothetical = draft != nil
		result.DraftMatched = draftID != "" && (draftID == result.MatchedRuleID || draftID == result.CandidateRuleID)
		result.StaticOutcome = staticPolicyOutcome(result)
		result.StaticMatch = "Not matched"
		for _, rule := range s.Rules {
			if rule.destinationMatch(c, ip, true) == noDestination {
				continue
			}
			diagnostic := RuleDiagnostic{RuleID: rule.ID, RuleName: rule.Name, Action: rule.Action, Origin: rule.Origin, Matched: rule.scopeMatches(c, now)}
			add := func(name, expected, requested string, matched bool) {
				status := "Mismatch"
				if matched {
					status = "Matched"
				}
				diagnostic.Attributes = append(diagnostic.Attributes, RuleAttribute{name, status, expected, requested})
			}
			add("Destination", rule.DestinationLabel(), c.Host, true)
			match := rule.matchScope(c, now)
			add("Port", rule.Ports, strconv.Itoa(int(c.Port)), match.port)
			add("Protocol", strings.Join(rule.protocols(), ", "), c.Protocol, match.protocol)
			add("Service", rule.ServiceID, c.ServiceID, match.service)
			add("Environment", strings.Join(rule.Environments(), ", "), c.EnvironmentID, match.environment)
			add("Execution source", rule.sourceLabel(), c.Source, match.source)
			add("Rule status", "Enabled", strconv.FormatBool(rule.Enabled), rule.Enabled)
			add("Expiration", "Unexpired", "Current time", rule.ExpiresAt == nil || rule.ExpiresAt.After(now))
			if diagnostic.Matched {
				result.StaticMatch = "Matched"
			}
			if len(result.RuleDiagnostics) < 10 {
				result.RuleDiagnostics = append(result.RuleDiagnostics, diagnostic)
			}
		}
		result.Authorization = "Denied"
		if result.Decision != "Denied" {
			result.Authorization = "Destination validation required"
			if !ip.IsValid() {
				result.Pending = append(result.Pending, "Resolve DNS and validate every returned address against the current policy")
			}
			if c.Source == "Agent" {
				result.Pending = append(result.Pending, "Assigned Agent and installed executor restrictions")
			}
			if c.Protocol == "dns" {
				result.Pending = []string{"Execute the authorized question through the system resolver; answers are observations and authorize no application socket."}
			} else {
				result.Pending = append(result.Pending, "Revalidate current policy before dialing and verify connected peer", "Validate configured transport security and TLS identity")
			}
		}
	}
	if c.Source == "Agent" && result.Decision != "Denied" {
		trace.set(traceLocal, "Indeterminate", "The assigned agent and its installed executor policy are checked independently during execution.", "")
	}
	return result, nil
}

func staticPolicyOutcome(result NetworkDecision) string {
	switch {
	case result.MatchedRuleID == "system:protected":
		return "ProtectedDestination"
	case result.ReasonCode == "ExplicitDenyRule":
		return "ExplicitDeny"
	case result.ReasonCode == "NoMatchingAllowRule":
		return "NoMatchingAllow"
	case result.Decision == "Denied":
		return "Denied"
	case result.ReasonCode == "ResolverOnly":
		return "ResolverOnly"
	case result.CandidateRuleID != "" || result.Decision == "Allowed":
		return "MatchingAllow"
	default:
		return "AddressEvidenceRequired"
	}
}

func (e *Executor) snapshot(ctx context.Context) (PolicySnapshot, error) {
	if e.provider == nil {
		if e.networkDeployment != nil {
			return PolicySnapshot{}, ErrNetworkPolicyUnavailable
		}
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
	d := NetworkDecision{Destination: c.DiagnosticTarget, EnvironmentID: c.EnvironmentID, ServiceID: c.ServiceID, Source: c.Source, Connectivity: "NotTested"}
	d.Phase = "Static"
	if ip.IsValid() {
		d.Phase, d.ResolvedAddress = "Runtime", ip.String()
	}
	result := func(decision, reason, origin, setting, message string) NetworkDecision {
		d.DiagnosticPolicy = DiagnosticPolicy{Phase: d.Phase, Decision: decision, ReasonCode: reason, Origin: origin, Setting: setting, Version: s.Version}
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
		if ip.IsLoopback() && (c.Source == "Agent" || !slices.ContainsFunc(e.prefixes, func(p netip.Prefix) bool { return p.Addr().IsLoopback() && p.Contains(ip) }) && !(e.networkDeployment != nil && e.networkDeployment.CeilingEnabled && slices.ContainsFunc(e.ceilingPrefixes, func(p netip.Prefix) bool { return p.Addr().IsLoopback() && p.Contains(ip) }))) {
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
			trace.set(traceDeployment, "Denied", "The exact DNS question is outside health.allowedDnsNames.", "")
			return result("Denied", "DeploymentDnsDenied", "Deployment", "health.allowedDnsNames", "The DNS question is outside the deployment allowlist.")
		}
		trace.set(traceDeployment, "Passed", "The exact DNS question is authorized by health.allowedDnsNames; this grants no application socket.", "")
		for _, stage := range []int{traceAllow, traceDefault} {
			trace.set(stage, "Not applicable", "DNS questions use the existing deployment name grant and confer no destination socket eligibility.", "")
		}
		for _, rule := range s.Rules {
			if rule.Action == "Deny" && rule.scopeMatches(c, now) && rule.destinationMatch(c, ip, true) != noDestination {
				trace.set(traceDeny, "Denied", "An active Deny rule applies to this DNS question.", rule.Name)
				out := result("Denied", "ExplicitDenyRule", rule.Origin, "network policies", "A deny rule applies to this DNS question.")
				out.MatchedRuleID, out.MatchedRuleName = rule.ID, rule.Name
				return out
			}
		}
		trace.set(traceDeny, "Passed", "No active Deny rule applies to the question.", "")
		trace.set(traceDNS, "Indeterminate", "Lookup is runtime-only. No DNS evidence is obtained by offline evaluation.", "")
		return result("Allowed", "ResolverOnly", "System", "", "Only the selected system resolver is used.")
	}
	if e.networkDeployment != nil && e.networkDeployment.CeilingEnabled {
		if len(e.ceilingPrefixes) == 0 || ip.IsValid() && !slices.ContainsFunc(e.ceilingPrefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			trace.set(traceDeployment, "Denied", "The address is outside the explicit external deployment ceiling.", "")
			return result("Denied", "ExternalDeploymentDenied", "Deployment", "networkSecurity.deploymentCeiling.allowedNetworks", "The external deployment ceiling denies this destination. Only the deployment operator can change it.")
		}
	}
	if len(e.ports) > 0 && !e.ports[int(c.Port)] {
		trace.set(traceDeployment, "Denied", "The port is outside health.allowedPorts.", "Deployment port restriction")
		out := result("Denied", "PortNotAllowed", "Deployment", "health.allowedPorts", "The port is outside the deployment allowlist.")
		out.MatchedRuleID, out.MatchedRuleName = "deployment:ports", "Deployment port restriction"
		return out
	}
	if e.networkDeployment == nil && ip.IsValid() && len(e.prefixes) > 0 && !e.inAllowedRange(ip) {
		trace.set(traceDeployment, "Denied", "The address is outside the installed network boundary.", "")
		return result("Denied", "ExternalDeploymentDenied", "Deployment", "installed executor boundary", "The installed network boundary denies this address.")
	}
	if (e.networkDeployment == nil || !e.networkDeployment.CeilingEnabled) && (e.networkDeployment != nil || len(e.prefixes) == 0) && len(e.ports) == 0 {
		trace.set(traceDeployment, "Not applicable", "No independent socket boundary is configured.", "")
	} else if ip.IsValid() {
		trace.set(traceDeployment, "Passed", "The address and port meet the operator limits.", "")
	} else {
		trace.set(traceDeployment, "Indeterminate", "Resolved addresses still need validation against the operator limits.", "")
	}
	decisionFromRule := func(rule NetworkRule, decision, reason string, match destinationMatch) NetworkDecision {
		out := result(decision, reason, rule.Origin, "network policies", fmt.Sprintf("%s by an explicit network policy.", decision))
		out.MatchedRuleID, out.MatchedRuleName = rule.ID, rule.Name
		if decision == "Allowed" {
			out.GrantExpiresAt = rule.ExpiresAt
			out.hostnameGrant = match == hostnameDestination
		}
		return out
	}
	candidate := false
	var hostnameCandidate *NetworkRule
	for _, rule := range s.Rules {
		if !rule.scopeMatches(c, now) {
			continue
		}
		match := rule.destinationMatch(c, ip, true)
		if rule.Action == "Deny" && match != noDestination {
			trace.set(traceDeny, "Denied", "An active Deny rule matches the connection.", rule.Name)
			return decisionFromRule(rule, "Denied", "ExplicitDenyRule", match)
		}
		if rule.Action == "Allow" {
			if c.Protocol == "secret-provider-https" && !c.deploymentProvider && !providerRuleMatches(c, rule, now) {
				continue
			}
			candidate = candidate || match != noDestination || !ip.IsValid() && rule.hasNumericDestination()
			if match == hostnameDestination {
				r := rule
				hostnameCandidate = &r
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
	if !ip.IsValid() && candidate {
		trace.set(traceDNS, "Indeterminate", "Runtime DNS evidence is required. Every returned address must pass all authorization layers before dialing.", "")
		if hostnameCandidate != nil {
			d.CandidateRuleID, d.CandidateRuleName = hostnameCandidate.ID, hostnameCandidate.Name
			trace.set(traceAllow, "Candidate", "An active hostname Allow is a candidate, not a confirmed IP authorization.", hostnameCandidate.Name)
		} else {
			trace.set(traceAllow, "Indeterminate", "An applicable IP or CIDR Allow can only be matched against DNS answers.", "")
		}
		return result("Indeterminate", "ResolutionRequired", "System", "", "Runtime DNS validation of every returned address is required; connectivity has not been tested.")
	}
	var privateHostnameGrant *NetworkRule
	for _, rule := range s.Rules {
		match := rule.destinationMatch(c, ip, true)
		if rule.Action != "Allow" || !rule.scopeMatches(c, now) || match == noDestination {
			continue
		}
		if c.Protocol == "secret-provider-https" && !c.deploymentProvider && !providerRuleMatches(c, rule, now) {
			continue
		}

		if match == hostnameDestination && !publicHostnameAddress(ip) &&
			(rule.LegacyPublicOnly || e.networkDeployment != nil && (!ip.IsPrivate() || c.Protocol == "secret-provider-https")) {
			continue
		}
		if e.networkDeployment != nil && match == hostnameDestination && ip.IsPrivate() {
			// Explicit numeric grants take precedence when assessing a mixed
			// answer set, independently of rule order.
			privateHostnameGrant = &rule
			continue
		}
		trace.set(traceAllow, "Passed", "An active Allow rule matches the connection.", rule.Name)
		return decisionFromRule(rule, "Allowed", "DestinationAllowed", match)
	}
	if privateHostnameGrant != nil {
		trace.set(traceAllow, "Passed", "An active hostname Allow matches the private address.", privateHostnameGrant.Name)
		return decisionFromRule(*privateHostnameGrant, "Allowed", "DestinationAllowed", hostnameDestination)
	}
	if ip.IsValid() && hostnameCandidate != nil {
		trace.set(traceAllow, "Denied", "A matching hostname rule does not cover the resolved address.", hostnameCandidate.Name)
		return result("Denied", "ResolvedAddressDenied", "Application", "network policies", "A DNS answer is outside the address scope authorized for this hostname.")
	}
	trace.set(traceAllow, "Not applicable", "No active Allow rule matches.", "")
	trace.set(traceDefault, "Denied", "Default deny requires an applicable Allow rule.", "")
	return result("Denied", "NoMatchingAllowRule", "Default", "default network policy", "No active policy allows this destination.")
}

func (e *Executor) DeploymentFingerprint() string { return e.deploymentFingerprint }

func (e *Executor) fingerprint() string {
	mode := ""
	if e.networkDeployment != nil {
		mode = e.networkDeployment.ManagementMode
	}
	return e.fingerprintForMode(mode)
}

func (e *Executor) fingerprintForMode(mode string) string {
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
	if e.networkDeployment != nil && mode != "" {
		ceiling := []string{}
		for _, p := range e.ceilingPrefixes {
			ceiling = append(ceiling, p.String())
		}
		slices.Sort(ceiling)
		ceiling = slices.Compact(ceiling)
		if mode != DeploymentManaged {
			loopback := []string{}
			for _, p := range e.prefixes {
				if p.Addr().IsLoopback() {
					loopback = append(loopback, p.String())
				}
			}
			values[1] = loopback
			values[4] = true
		}
		enabled := e.networkDeployment.CeilingEnabled
		if mode == DeploymentManaged && !e.networkDeployment.CeilingDeclared {
			// The old deployment used the legacy prefixes directly. The runtime
			// configuration derives a ceiling from them when none is declared.
			enabled, ceiling = false, []string{}
		}
		values = append(values, mode, enabled, ceiling)
	}
	raw, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (e *Executor) BuiltinNetworkRules() []NetworkRule {
	rules := []NetworkRule{{ID: "system:protected", Name: "Protected destinations", Action: "Deny", Destination: "Protected addresses and metadata", Ports: All, Protocol: All, EnvironmentID: All, ServiceID: All, Source: All, Enabled: true, SystemManaged: true, Origin: "System"}}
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
	for _, scope := range []struct{ value, label string }{{candidate.EnvironmentID, "environments"}, {candidate.Source, "execution sources"}, {candidate.Protocol, "protocols"}, {candidate.Ports, "ports"}} {
		if scope.value == All && candidate.Action == "Allow" {
			warnings = append(warnings, "This rule covers all "+scope.label+".")
		}
	}
	ports, _ := parsePorts(candidate.Ports)
	for _, p := range ports {
		if p.last-p.first >= 100 {
			warnings = append(warnings, "The rule includes an extensive port range.")
			break
		}
	}
	if slices.ContainsFunc(candidate.DestinationEntries(), func(d NetworkDestination) bool {
		if protectedHost(d.Value) {
			return true
		}
		ip, err := netip.ParseAddr(d.Value)
		return err == nil && address.ProtectedAddressReason(ip) != ""
	}) {
		warnings = append(warnings, "A protected system restriction denies a configured destination.")
	}
	for _, r := range s.Rules {
		if r.ID == candidate.ID || !r.Enabled || r.ExpiresAt != nil && !r.ExpiresAt.After(time.Now()) ||
			!scopeListsOverlap(r.Environments(), candidate.Environments()) || !scopesOverlap(r.ServiceID, candidate.ServiceID) ||
			!r.sourcesOverlap(candidate) || !scopeListsOverlap(r.protocols(), candidate.protocols()) ||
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
		if candidate.Action == "Allow" && r.Action == "Allow" && len(candidate.Destinations)+len(r.Destinations) == 0 &&
			r.Destination == candidate.Destination && r.EnvironmentID == candidate.EnvironmentID &&
			r.ServiceID == candidate.ServiceID && r.Source == candidate.Source && r.Protocol == candidate.Protocol && r.Ports == candidate.Ports {
			warnings = append(warnings, "Duplicate authorization: "+r.Name)
		}
	}
	return warnings, nil
}

func scopesOverlap(a, b string) bool { return a == b || a == All || b == All }

func scopeListsOverlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return scopesOverlap(x, y) })
	})
}

func (r NetworkRule) sourcesOverlap(other NetworkRule) bool {
	if r.HasExecutionSource("Core") && other.HasExecutionSource("Core") ||
		r.HasExecutionSource("Agent") && other.HasExecutionSource("Agent") &&
			(len(r.ExecutionSources) == 0 || len(other.ExecutionSources) == 0 ||
				slices.Contains(r.ExecutionSources, "Agent") || slices.Contains(other.ExecutionSources, "Agent")) {
		return true
	}
	return scopeListsOverlap(r.ExecutionSources, other.ExecutionSources)
}

func networkDestinationsOverlap(a, b NetworkRule) bool {
	prefix := func(d NetworkDestination) netip.Prefix {
		if p, err := netip.ParsePrefix(d.Value); err == nil {
			return p
		}
		if ip, err := netip.ParseAddr(d.Value); err == nil {
			return netip.PrefixFrom(ip, ip.BitLen())
		}
		return netip.Prefix{}
	}
	for _, left := range a.DestinationEntries() {
		for _, right := range b.DestinationEntries() {
			if left == right || prefix(left).Overlaps(prefix(right)) {
				return true
			}
			if left.Type == "Wildcard" && strings.HasSuffix(right.Value, strings.TrimPrefix(left.Value, "*")) ||
				right.Type == "Wildcard" && strings.HasSuffix(left.Value, strings.TrimPrefix(right.Value, "*")) {
				return true
			}
			if (NetworkRule{Destinations: []NetworkDestination{left}}).MatchesDestination(right.Value) ||
				(NetworkRule{Destinations: []NetworkDestination{right}}).MatchesDestination(left.Value) {
				return true
			}
		}
	}
	return false
}

// evaluateAddresses validates the complete evidence set against one atomic snapshot.
// Callers retain their own DNS, capacity, credential and TLS boundaries.
func (e *Executor) evaluateAddresses(c ConnectionScope, ips []netip.Addr, s PolicySnapshot, now time.Time) NetworkDecision {
	return e.evaluateAddressSet(c, ips, s, now, nil)
}

func (e *Executor) evaluateAddressSet(c ConnectionScope, ips []netip.Addr, s PolicySnapshot, now time.Time, observe func(NetworkDecision)) NetworkDecision {
	var selected NetworkDecision
	var denied *NetworkDecision
	var privateHostname *NetworkDecision
	hasPublic := false
	for i, ip := range ips {
		if !ip.IsValid() {
			selected = NetworkDecision{}
			break
		}
		decision := e.evaluate(c, ip.Unmap(), s, now)
		if observe != nil {
			observe(decision)
		}
		if decision.Decision != "Allowed" {
			if observe == nil {
				return decision
			}
			if denied == nil {
				denied = &decision
			}
			continue
		}
		hasPublic = hasPublic || publicHostnameAddress(ip)
		if decision.hostnameGrant && ip.Unmap().IsPrivate() {
			privateHostname = &decision
		}
		if i == 0 {
			selected = decision
		}
	}
	if denied != nil {
		return *denied
	}
	if selected.Decision == "" {
		return NetworkDecision{DiagnosticPolicy: DiagnosticPolicy{Phase: "Runtime", Decision: "Denied", ReasonCode: "ResolutionRequired", Origin: "System", Version: s.Version}, Destination: c.DiagnosticTarget, EnvironmentID: c.EnvironmentID, ServiceID: c.ServiceID, Source: c.Source, Connectivity: "NotTested", Message: "A nonempty set of valid resolved addresses is required."}
	}
	if e.networkDeployment != nil && hasPublic && privateHostname != nil {
		rejected := *privateHostname
		rejected.Decision, rejected.ReasonCode = "Denied", "MixedAddressScope"
		rejected.Origin, rejected.Setting = "System", "DNS address validation"
		rejected.MatchedRuleID, rejected.MatchedRuleName = "", ""
		rejected.Message = "The hostname returned both public and private addresses. Runtime authorization requires a consistent address scope."
		return rejected
	}
	return selected
}

// HealthConnectionScope derives policy attributes from an installed or registered
// check. The caller supplies Source from the actual executor/assignment, never job input.
func HealthConnectionScope(t Target) (ConnectionScope, error) {
	p, ok := providerFor(t.Check.GetType())
	if !ok {
		return ConnectionScope{}, errors.New("Unsupported health check protocol.")
	}
	config := effectiveConfiguration(p, t.Check.GetMetadata())
	if err := ValidateConfiguration(t.Check.GetType(), config); err != nil {
		return ConnectionScope{}, err
	}
	host, port := t.Address, t.Port
	if p.ID == "dns" {
		host, port = setting(config, "recordName", host), 0
	} else {
		port = int32(settingInt(config, "portOverride", int(port)))
	}
	host, err := normalizeHost(host)
	if err != nil || p.ID != "dns" && (port < 1 || port > 65535) {
		return ConnectionScope{}, errors.New("A valid monitoring destination is required.")
	}
	source := t.Source
	if source == "" {
		source = "Core"
	}
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: host, Port: port, Protocol: connectionProtocol(p, config)}, EnvironmentID: t.EnvironmentID, ServiceID: t.ServiceID, Source: source, AgentID: t.AgentID, directCheck: t.Check.GetDirectTarget() != nil}
	if isPolicyHTTP(c.Protocol) {
		c.HTTPPath, c.HTTPMethod = EffectiveHTTPPath(config, t.Path), httpMethod(config)
		if !strings.HasPrefix(c.HTTPPath, "/") {
			c.HTTPPath = "/" + c.HTTPPath
		}
	}
	return c, nil
}
func connectionProtocol(p provider, config map[string]string) string {
	switch p.ID {
	case "sql-server", "mongodb":
		return "tcp"
	case "rabbitmq":
		if operationFor(p, config) == OperationConnect {
			return "tcp"
		}
	case "http":
		if config["scheme"] == "https" {
			return "https"
		}
	}
	return p.ID
}
