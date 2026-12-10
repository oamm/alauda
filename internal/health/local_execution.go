package health

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

const localSource = "IsolatedExecutor"

// These values are part of the installed v1 policy and job revision wire format.
const (
	LocalTCPVerification  = "NetworkReachability"
	LocalTLSVerification  = "SecureConnectivity"
	LocalHTTPVerification = "HTTPResponse"
	LocalDNSVerification  = "DNSResolution"
)

// LocalDefinition is installed by the host owner. Jobs can only identify it by revision.
type LocalDefinition struct {
	ID          string `json:"configurationId"`
	Environment string `json:"environmentId"`
	Service     string `json:"serviceId"`
	Host        string `json:"host"`
	HostPin     string `json:"hostPin,omitempty"`
	DNSName     string `json:"dnsName,omitempty"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Objective   string `json:"verificationObjective"`
	Path        string `json:"path,omitempty"`
	Method      string `json:"method,omitempty"`
	Status      string `json:"expectedStatus,omitempty"`
}

// AgentScope describes the authorization context of the installed operation.
func (d LocalDefinition) AgentScope() ConnectionScope {
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: d.Host, Port: int32(d.Port), Protocol: d.Protocol},
		EnvironmentID: d.Environment, ServiceID: d.Service, Source: "Agent", directCheck: d.Service == ""}
	if d.Objective == LocalHTTPVerification {
		c.HTTPPath, c.HTTPMethod = EffectiveHTTPPath(d.httpSettings(), ""), httpMethod(d.httpSettings())
	}
	return c
}

func supportsAgentOperation(provider, operation string) bool {
	switch provider {
	case "dns":
		return operation == OperationDNS
	case "tcp":
		return operation == OperationConnect
	case "tls":
		return operation == OperationCertificate
	case "http", "https":
		return operation == OperationHTTP
	default:
		return false
	}
}

func agentOperationSettings(operation string) []Field {
	switch operation {
	case OperationHTTP:
		return []Field{{Key: "httpMethod", Options: []string{"GET", "HEAD"}}, {Key: "expectedBody", Options: []string{""}}}
	case OperationCertificate:
		return []Field{{Key: "warningDays", Options: []string{"30"}}, {Key: "criticalDays", Options: []string{"7"}}}
	case OperationDNS:
		return []Field{{Key: "recordType", Options: []string{"A"}}, {Key: "expectedValue", Options: []string{""}}}
	default:
		return nil
	}
}

// AgentDefinition binds only the installed credentialless operations. Core and
// the local executor independently derive the same definition revision.
func AgentDefinition(t Target, id, pin, dnsName string) (LocalDefinition, error) {
	const unsupported = "Agent execution supports exact DNS queries, TCP connect, TLS certificate verification and credentialless HTTP or HTTPS status checks with GET or HEAD."
	scope, err := HealthConnectionScope(t)
	if err != nil {
		return LocalDefinition{}, err
	}
	m := t.Check.GetMetadata()
	provider, _ := providerFor(t.Check.GetType())
	operation := CheckOperation(t.Check)
	if !supportsAgentOperation(provider.ID, operation) || usesCredentials(m) || m["credentialOperation"] != "" ||
		slices.ContainsFunc(agentOperationSettings(operation), func(field Field) bool {
			return m[field.Key] != "" && !slices.Contains(field.Options, m[field.Key])
		}) {
		return LocalDefinition{}, errors.New(unsupported)
	}
	d := LocalDefinition{ID: id, Environment: scope.EnvironmentID, Service: scope.ServiceID, Host: scope.Host,
		Port: int(scope.Port), Protocol: scope.Protocol, HostPin: pin, DNSName: dnsName}
	switch op := CheckOperation(t.Check); {
	case d.Protocol == "dns" && op == OperationDNS:
		d.Objective = LocalDNSVerification
	case d.Protocol == "tcp" && t.Check.GetType() == ParseProviderType("tcp") && op == OperationConnect:
		d.Objective = LocalTCPVerification
	case d.Protocol == "tls" && op == OperationCertificate:
		d.Objective = LocalTLSVerification
	case (d.Protocol == "http" || d.Protocol == "https") && op == OperationHTTP &&
		(m["tlsMode"] == "" || m["tlsMode"] == TLSVerifyFull || d.Protocol == "http" && m["tlsMode"] == TLSDisabled):
		d.Objective = LocalHTTPVerification
		d.Path, d.Method, d.Status = EffectiveHTTPPath(m, t.Path), httpMethod(m), httpExpectedStatus(m)
		if d.Path == "/" {
			d.Path = ""
		}
		if d.Method == "GET" {
			d.Method = ""
		}
		if d.Status == httpExpectedStatus(nil) {
			d.Status = ""
		}
	default:
		return LocalDefinition{}, errors.New(unsupported)
	}
	return d, validateLocalDefinition(d)
}

// DeploymentDestination defines independent Agent egress, not a monitor or schedule.
type DeploymentDestination struct {
	Environment string `json:"environmentId"`
	Service     string `json:"serviceId"`
	Host        string `json:"host"`
	Pin         string `json:"hostPin,omitempty"`
	DNSName     string `json:"dnsName,omitempty"`
	Ports       []int  `json:"ports"`
}

func (d DeploymentDestination) Authorizes(def LocalDefinition) bool {
	return d.Environment == def.Environment && (d.Service == "*" || d.Service == def.Service) &&
		d.Host == def.Host && slices.Contains(d.Ports, def.Port) &&
		(def.Protocol == "dns" && def.HostPin == "" && def.DNSName == "" ||
			def.Protocol != "dns" && d.Pin == def.HostPin && d.DNSName == def.DNSName)
}

func ValidDeploymentDestinations(destinations []DeploymentDestination) bool {
	if len(destinations) > MaxLocalDefinitions {
		return false
	}
	for _, d := range destinations {
		host, err := normalizeHost(d.Host)
		if err != nil || host != d.Host || protectedHost(host) ||
			!agentUUID(d.Environment) || (d.Service != "" && d.Service != "*" && !agentUUID(d.Service)) ||
			len(d.Ports) == 0 || len(d.Ports) > 16 {
			return false
		}
		ip := AgentAddress(d.Host)
		for _, port := range d.Ports {
			if port < 0 || port > 65535 || port == 0 && ip || port > 0 &&
				(!ip && (!AgentHostname(d.Host) || !AgentAddress(d.Pin)) || ip && d.Pin != "") {
				return false
			}
		}
		if d.DNSName != "" && (d.Pin == "" || !AgentHostname(d.DNSName) || !strings.HasPrefix(d.DNSName, d.Host+".")) {
			return false
		}
	}
	return true
}

func agentUUID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}

type LocalPolicy struct {
	CentralPolicy  *AgentDeploymentCeiling `json:"centralPolicy,omitempty"`
	Destinations   []DeploymentDestination `json:"destinations,omitempty"`
	Identity       string                  `json:"executorId"`
	Networks       []string                `json:"networks"`
	TimeoutSeconds int                     `json:"timeoutSeconds"`
	Definition     LocalDefinition         `json:"definition"`
	Definitions    []LocalDefinition       `json:"definitions,omitempty"`
}

const MaxLocalDefinitions = 8

func (p LocalPolicy) InstalledDefinitions() []LocalDefinition {
	if p.Definition == (LocalDefinition{}) {
		return p.Definitions
	}
	return append([]LocalDefinition{p.Definition}, p.Definitions...)
}

type LocalRevisions struct {
	Configuration string `json:"configurationRevision"`
	Policy        string `json:"policyRevision"`
}
type LocalRequest struct {
	Network *AgentNetworkSnapshot `json:"networkPolicy,omitempty"`
	Managed *LocalDefinition      `json:"managedDefinition,omitempty"`
	LocalRevisions
	ID              string    `json:"executionId"`
	ExecutorID      string    `json:"executorId"`
	ConfigurationID string    `json:"configurationId"`
	Deadline        time.Time `json:"deadlineUtc"`
}

type LocalExecution struct {
	engine    *Executor
	target    Target
	identity  string
	revisions LocalRevisions
	timeout   time.Duration
}

func revision(value any) string {
	raw, _ := json.Marshal(value) // Only fixed, JSON-serializable configuration structs reach this function.
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type localSnapshot struct{ PolicySnapshot }

func (s localSnapshot) NetworkPolicy(context.Context) (PolicySnapshot, error) {
	return s.PolicySnapshot, nil
}

// LocalPolicyRevisions also accepts a configured default-deny executor with no
// installed check. Such a policy can report readiness but cannot run a job.
func LocalPolicyRevisions(policy LocalPolicy) (LocalRevisions, error) {
	invalid := errors.New("invalid local executor policy")
	if u, err := uuid.Parse(policy.Identity); err != nil || u == uuid.Nil || u.String() != policy.Identity {
		return LocalRevisions{}, invalid
	}
	if policy.TimeoutSeconds < 1 || policy.TimeoutSeconds > 30 || len(policy.Networks) > 32 {
		return LocalRevisions{}, invalid
	}
	if policy.CentralPolicy != nil && (!policy.CentralPolicy.Valid() || len(policy.CentralPolicy.Networks) != 0) {
		return LocalRevisions{}, invalid
	}
	for _, raw := range policy.Networks {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() || prefix.Masked().String() != raw {
			return LocalRevisions{}, invalid
		}
	}
	definitions := policy.InstalledDefinitions()
	if !ValidAgentDefinitions(definitions) || !ValidDeploymentDestinations(policy.Destinations) {
		return LocalRevisions{}, invalid
	}
	for _, def := range definitions {
		if def.Protocol == "dns" || def.HostPin == "" {
			if def.Protocol != "dns" && len(policy.Networks) == 0 {
				return LocalRevisions{}, invalid
			}
			continue
		}
		address := def.Host
		if def.HostPin != "" {
			address = def.HostPin
		}
		ip, err := netip.ParseAddr(address)
		// The standalone executor's explicit loopback ceiling is still supported.
		if err != nil || !slices.ContainsFunc(policy.Networks, func(raw string) bool {
			return netip.MustParsePrefix(raw).Contains(ip)
		}) {
			return LocalRevisions{}, invalid
		}
	}
	revs := LocalRevisions{Policy: revision(policy)}
	if policy.Definition != (LocalDefinition{}) {
		revs.Configuration = policy.Definition.Revision()
	}
	return revs, nil
}

// ValidAgentDefinitions validates the closed definitions accepted in a heartbeat.
func ValidAgentDefinitions(definitions []LocalDefinition) bool {
	if len(definitions) > MaxLocalDefinitions {
		return false
	}
	ids := make(map[string]bool, len(definitions))
	for _, def := range definitions {
		if validateLocalDefinition(def) != nil || ids[def.ID] {
			return false
		}
		ids[def.ID] = true
	}
	return true
}

func validateLocalDefinition(def LocalDefinition) error {
	invalid := errors.New("invalid local executor policy")
	ids := []string{def.ID, def.Environment}
	if def.Service != "" {
		ids = append(ids, def.Service)
	}
	for _, id := range ids {
		if u, err := uuid.Parse(id); err != nil || u == uuid.Nil || u.String() != id {
			return invalid
		}
	}
	if def.Protocol != "dns" && (def.Port < 1 || def.Port > 65535) {
		return invalid
	}
	host, err := normalizeHost(def.Host)
	if err != nil || host != def.Host || protectedHost(host) {
		return invalid
	}
	if def.DNSName != "" && (def.HostPin == "" || !AgentHostname(def.DNSName) || !strings.HasPrefix(def.DNSName, def.Host+".")) {
		return invalid
	}
	if def.HostPin != "" && (!AgentAddress(def.HostPin) || !AgentHostname(def.Host)) {
		return invalid
	}
	switch def.Objective {
	case LocalDNSVerification:
		if def.Protocol != "dns" || def.Port != 0 || !AgentHostname(def.Host) || def.HostPin != "" || def.Path != "" || def.Method != "" || def.Status != "" {
			return invalid
		}
	case LocalTCPVerification, LocalTLSVerification:
		if def.Path != "" || def.Method != "" || def.Status != "" ||
			(def.Objective == LocalTCPVerification && def.Protocol != "tcp") || (def.Objective == LocalTLSVerification && def.Protocol != "tls") {
			return invalid
		}
	case LocalHTTPVerification:
		if def.Protocol != "http" && def.Protocol != "https" ||
			def.Path != "" && (!strings.HasPrefix(def.Path, "/") || strings.HasPrefix(def.Path, "//")) ||
			def.Method != "" && def.Method != "GET" && def.Method != "HEAD" ||
			ValidateConfiguration(ParseProviderType(def.Protocol), def.httpSettings()) != nil {
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

func (d LocalDefinition) httpSettings() map[string]string {
	if d.Objective != LocalHTTPVerification {
		return nil
	}
	settings := map[string]string{OperationKey: OperationHTTP}
	if d.Method != "" {
		settings["httpMethod"] = d.Method
	}
	if d.Status != "" {
		settings["expectedStatus"] = d.Status
	}
	if d.Path != "" {
		settings["path"] = d.Path
	}
	return settings
}

func NewLocalExecution(policy LocalPolicy) (*LocalExecution, error) {
	definitions := policy.InstalledDefinitions()
	if len(definitions) == 0 {
		return nil, errors.New("no local execution definition installed")
	}
	return NewLocalExecutionFor(policy, definitions[0].ID)
}

// NewLocalExecutionFor selects one operator-owned definition by ID.
func NewLocalExecutionFor(policy LocalPolicy, id string) (*LocalExecution, error) {
	rev, err := LocalPolicyRevisions(policy)
	if err != nil {
		return nil, err
	}
	definitions := policy.InstalledDefinitions()
	index := slices.IndexFunc(definitions, func(def LocalDefinition) bool { return def.ID == id })
	if index < 0 {
		return nil, errors.New("requested execution definition is unavailable")
	}
	return newLocalExecution(policy, definitions[index], rev)
}

// ManagedExecution applies the operator's independent destination ceiling to a
// credentialless definition supplied by the authenticated Core.
func ManagedExecution(policy LocalPolicy, def LocalDefinition) (*LocalExecution, error) {
	rev, err := LocalPolicyRevisions(policy)
	if err != nil {
		return nil, err
	}
	if validateLocalDefinition(def) != nil || !slices.ContainsFunc(policy.Destinations, func(scope DeploymentDestination) bool {
		return scope.Authorizes(def)
	}) {
		return nil, errors.New("managed operation is outside the installed deployment ceiling")
	}
	if def.Protocol != "dns" {
		value := def.Host
		if def.HostPin != "" {
			value = def.HostPin
		}
		ip, err := netip.ParseAddr(value)
		if err != nil || !AgentAddress(value) || !slices.ContainsFunc(policy.Networks, func(prefix string) bool {
			return netip.MustParsePrefix(prefix).Contains(ip)
		}) {
			return nil, errors.New("managed address is outside the installed network ceiling")
		}
	}
	return newLocalExecution(policy, def, rev)
}

func newLocalExecution(policy LocalPolicy, def LocalDefinition, rev LocalRevisions) (*LocalExecution, error) {
	rev.Configuration = def.Revision()
	host := def.Host
	kind := "Hostname"
	if _, err := netip.ParseAddr(host); err == nil {
		kind = "IP"
	}
	rule := NetworkRule{ID: def.ID, Name: "Installed local check", Action: "Allow", DestinationType: kind, Destination: host, Ports: strconv.Itoa(def.Port), Protocol: def.Protocol, EnvironmentID: def.Environment, ServiceID: def.Service, Source: localSource, Enabled: true, Origin: "Deployment"}
	snapshot := localSnapshot{PolicySnapshot{Version: rev.Policy, Rules: []NetworkRule{rule}}}
	networks := policy.Networks
	if def.HostPin != "" {
		// Intersect with the exact operator pin after validating membership in
		// the installed ceiling. The shared transport checks all DNS answers.
		pin := netip.MustParseAddr(def.HostPin)
		networks = []string{netip.PrefixFrom(pin, pin.BitLen()).String()}
	}
	settings := TargetPolicy{Networks: networks, Ports: []int{def.Port}, BoundaryOnly: true, Provider: snapshot, Concurrency: 1, PerDestination: 1}
	if def.Objective == LocalDNSVerification {
		settings.Ports = nil
		settings.DNSNames = []string{def.Host}
		settings.Provider = localSnapshot{PolicySnapshot{Version: rev.Policy}}
	}
	engine := NewPolicyExecutor(settings)
	engine.source, engine.observer, engine.localDNSName = localSource, policy.Identity, def.DNSName
	target := Target{Check: &v1.HealthCheck{Id: def.ID, Type: ParseProviderType(def.Protocol), TimeoutSeconds: int32(policy.TimeoutSeconds), Metadata: def.httpSettings()}, Address: host, Port: int32(def.Port), ServiceID: def.Service, EnvironmentID: def.Environment, Source: localSource}
	return &LocalExecution{engine: engine, target: target, identity: policy.Identity, revisions: rev, timeout: time.Duration(policy.TimeoutSeconds) * time.Second}, nil
}

// Revision binds the registered target and operation to the locally installed definition.
func (d LocalDefinition) Revision() string { return revision(d) }

func (e *LocalExecution) Revisions() LocalRevisions { return e.revisions }

func (e *LocalExecution) Run(ctx context.Context, job LocalRequest) (*v1.HealthResult, error) {
	id, err := uuid.Parse(job.ID)
	if err != nil || id == uuid.Nil || id.String() != job.ID || job.ExecutorID != e.identity || job.ConfigurationID != e.target.Check.Id || job.LocalRevisions != e.revisions {
		return nil, errors.New("local execution binding or revision mismatch")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if remaining := time.Until(job.Deadline); remaining <= 0 || remaining > e.timeout {
		return nil, errors.New("execution deadline outside local budget")
	}
	ctx, cancel := context.WithDeadline(ctx, job.Deadline)
	defer cancel()
	return e.engine.execute(ctx, e.target, job.ID), nil
}
