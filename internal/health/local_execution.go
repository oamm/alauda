package health

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

const localSource = "IsolatedExecutor"

// These values are part of the installed v1 policy and job revision wire format.
const (
	LocalTCPVerification = "NetworkReachability"
	LocalTLSVerification = "SecureConnectivity"
)

// LocalDefinition is installed by the host owner. Jobs can only identify it by revision.
type LocalDefinition struct {
	ID          string `json:"configurationId"`
	Environment string `json:"environmentId"`
	Service     string `json:"serviceId"`
	Host        string `json:"host"`
	HostPin     string `json:"hostPin,omitempty"`
	Port        int    `json:"port"`
	Protocol    string `json:"protocol"`
	Objective   string `json:"verificationObjective"`
}
type LocalPolicy struct {
	Identity       string          `json:"executorId"`
	Networks       []string        `json:"networks"`
	TimeoutSeconds int             `json:"timeoutSeconds"`
	Definition     LocalDefinition `json:"definition"`
}
type LocalRevisions struct {
	Configuration string `json:"configurationRevision"`
	Policy        string `json:"policyRevision"`
}
type LocalRequest struct {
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
	for _, raw := range policy.Networks {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || prefix.Bits() == 0 || prefix.Addr().Is4In6() || prefix.Masked().String() != raw {
			return LocalRevisions{}, invalid
		}
	}
	if policy.Definition == (LocalDefinition{}) {
		return LocalRevisions{Policy: revision(policy)}, nil
	}
	if len(policy.Networks) == 0 {
		return LocalRevisions{}, invalid
	}
	if def := policy.Definition; def.HostPin != "" {
		pin, err := netip.ParseAddr(def.HostPin)
		if err != nil || !AgentAddress(def.HostPin) || !AgentHostname(def.Host) {
			return LocalRevisions{}, invalid
		}
		covered := false
		for _, raw := range policy.Networks {
			covered = covered || netip.MustParsePrefix(raw).Contains(pin)
		}
		if !covered {
			return LocalRevisions{}, invalid
		}
	}
	rev := LocalRevisions{Configuration: policy.Definition.Revision(), Policy: revision(policy)}
	return rev, validateLocalDefinition(policy.Definition)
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
	if def.Port < 1 || def.Port > 65535 {
		return invalid
	}
	// The offline host has two fixed credentialless operations. Neither accepts payloads.
	if !(def.Protocol == "tcp" && def.Objective == LocalTCPVerification || def.Protocol == "tls" && def.Objective == LocalTLSVerification) {
		return invalid
	}
	host, err := normalizeHost(def.Host)
	if err != nil || host != def.Host || protectedHost(host) {
		return invalid
	}
	return nil
}

func NewLocalExecution(policy LocalPolicy) (*LocalExecution, error) {
	rev, err := LocalPolicyRevisions(policy)
	if err != nil {
		return nil, err
	}
	if rev.Configuration == "" {
		return nil, errors.New("no local execution definition installed")
	}
	def := policy.Definition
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
	engine := NewPolicyExecutor(TargetPolicy{Networks: networks, Ports: []int{def.Port}, BoundaryOnly: true, Provider: snapshot, Concurrency: 1, PerDestination: 1})
	engine.source, engine.observer = localSource, policy.Identity
	target := Target{Check: &v1.HealthCheck{Id: def.ID, Type: ParseProviderType(def.Protocol), TimeoutSeconds: int32(policy.TimeoutSeconds)}, Address: host, Port: int32(def.Port), ServiceID: def.Service, EnvironmentID: def.Environment, Source: localSource}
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
