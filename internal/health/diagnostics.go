package health

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/company/service-registry/internal/secrets"
	"slices"
	"sync"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

// Diagnostic records which operations actually ran, independently of health.
// Only sanitized fields are written to result metadata.
type Diagnostic struct {
	AuthenticationMode       string                    `json:"authenticationMode,omitempty"`
	CredentialDiagnostic     *secrets.DiagnosticDetail `json:"credentialDiagnostic,omitempty"`
	Evidence                 *Evidence                 `json:"evidence,omitempty"`
	HealthStatus             string                    `json:"healthStatus"`
	ExecutionStatus          string                    `json:"executionStatus"`
	ReasonCode               string                    `json:"reasonCode"`
	Message                  string                    `json:"message"`
	NetworkReachability      string                    `json:"networkReachability"`
	VerificationLevel        string                    `json:"verificationLevel"`
	DurationMS               int32                     `json:"durationMs"`
	NetworkLatencyMS         *int64                    `json:"networkLatencyMs"`
	Target                   DiagnosticTarget          `json:"target"`
	EnvironmentID            string                    `json:"environmentId,omitempty"`
	ServiceID                string                    `json:"serviceId,omitempty"`
	RequestedExecutionSource *DiagnosticSource         `json:"requestedExecutionSource,omitempty"`
	ExecutionSource          DiagnosticSource          `json:"executionSource"`
	Policy                   *DiagnosticPolicy         `json:"policy,omitempty"`
	Stages                   []DiagnosticStage         `json:"stages"`
	RecommendedActionCode    string                    `json:"recommendedActionCode,omitempty"`
	ExecutionID              string                    `json:"executionId"`
	CorrelationID            string                    `json:"correlationId"`
	ConfigurationRevision    string                    `json:"configurationRevision,omitempty"`
	ConfigurationID          string                    `json:"configurationId,omitempty"`
	CheckedAt                time.Time                 `json:"checkedAt"`
}

type DiagnosticTarget struct {
	Host     string `json:"host,omitempty"`
	Port     int32  `json:"port,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}

type DiagnosticSource struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	AgentID string `json:"agentId,omitempty"`
}

type DiagnosticPolicy struct {
	PeerVerification string `json:"connectedPeerVerification,omitempty"`
	Phase            string `json:"evaluationPhase,omitempty"`
	Origin           string `json:"policyOrigin,omitempty"`
	Version          string `json:"policyVersion,omitempty"`
	MatchedRuleID    string `json:"matchedRuleId,omitempty"`
	MatchedRuleName  string `json:"matchedRuleName,omitempty"`
	Decision         string `json:"decision"`
	ReasonCode       string `json:"reasonCode"`
	Setting          string `json:"setting,omitempty"`
}

type DiagnosticStage struct {
	Name        string                 `json:"name"`
	Status      string                 `json:"status"`
	ReasonCode  string                 `json:"reasonCode,omitempty"`
	DurationMS  *int64                 `json:"durationMs,omitempty"`
	Credentials []CredentialResolution `json:"credentialResolutions,omitempty"`
	Refresh     *CredentialRefresh     `json:"credentialRefresh,omitempty"`
}

type CredentialResolution struct {
	Role               string `json:"role"`
	Refresh            bool   `json:"refresh,omitempty"`
	secrets.Resolution `json:"resolution"`
}

type CredentialRefresh struct {
	InitialAuthentication string `json:"initialAuthentication"`
	CacheInvalidated      bool   `json:"cacheInvalidated"`
	Resolution            string `json:"resolution"`
	AuthenticationRetry   string `json:"authenticationRetry"`
}

const (
	stageConfig = iota
	stageSource
	stageDestination
	stageDNS
	stageAddress
	stageTCP
	stageTLS
	stageCredential
	stageAuthentication
	stageProtocol
	stageResult
	stageOperational
	stageHealth
)

type diagnosticRun struct {
	tlsMode                                 string
	operation, providerID, operationalState string
	protocolDetected                        bool
	Diagnostic
	mu              sync.Mutex
	finished        bool
	tcpStarted      time.Time
	protocolStarted time.Time
}

func newDiagnostic(result *v1.HealthResult) *diagnosticRun {
	d := &diagnosticRun{Diagnostic: Diagnostic{
		ExecutionID: result.Id, CorrelationID: result.Id, CheckedAt: result.Timestamp.AsTime(),
		ExecutionSource:     DiagnosticSource{Type: "Core", Name: "Alauda Core"},
		NetworkReachability: "NotVerified", VerificationLevel: "None",
	}}
	for _, name := range []string{"ConfigurationValidation", "ExecutionSourceValidation", "SecurityPolicy", "DnsResolution", "ResolvedAddressPolicy", "TcpConnectivity", "TlsValidation", "SecretResolution", "ServiceAuthentication", "ProtocolValidation", "ResultValidation", "OperationalValidation", "FinalHealthEvaluation"} {
		d.Stages = append(d.Stages, DiagnosticStage{Name: name, Status: "NotExecuted"})
	}
	return d
}

func (d *diagnosticRun) stage(index int, status, reason string, start time.Time) {
	s := &d.Stages[index]
	s.Status, s.ReasonCode = status, reason
	if !start.IsZero() {
		ms := time.Since(start).Milliseconds()
		s.DurationMS = &ms
	}
}

func (d *diagnosticRun) identify(target Target, configuration map[string]string) {
	source := target.Source
	if source == "" {
		source = "Core"
	}
	data, _ := json.Marshal(struct {
		Target                           DiagnosticTarget
		Instance, Endpoint, Path, Source string
		Timeout, Interval                int32
		Metadata                         map[string]string
	}{d.Target, target.Check.InstanceId, target.Check.EndpointId, target.Path, source, target.Check.TimeoutSeconds, target.Check.IntervalSeconds, configuration})
	key := sha256.Sum256(data)
	d.ConfigurationID = hex.EncodeToString(key[:])
}

func (d *diagnosticRun) beginTCP(start time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return false
	}
	if d.Stages[stageTCP].Status == "NotExecuted" {
		d.tcpStarted = start
		d.stage(stageTCP, "Running", "", time.Time{})
	}
	return true
}

func (d *diagnosticRun) attemptedTCP(start time.Time, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished || d.Stages[stageTCP].Status == "Passed" {
		return
	}
	if err == nil {
		d.stage(stageTCP, "Passed", "", start)
		d.NetworkReachability, d.VerificationLevel = "Reachable", "TCP"
		d.NetworkLatencyMS = d.Stages[stageTCP].DurationMS
		d.protocolStarted = time.Now()
		return
	}
	_, reason, _, state := networkError(err, false)
	d.stage(stageTCP, failureStage(reason), reason, start)
	if state == "Unhealthy" {
		d.NetworkReachability = "ConnectionFailed"
	}
}

func (d *diagnosticRun) recordDNS(start time.Time, result *v1.HealthResult) {
	if result.Success || result.Metadata["reasonCode"] == "AssertionFailed" {
		d.stage(stageDNS, "Passed", "", start)
		d.VerificationLevel = "Protocol"
		return
	}
	reason := result.Metadata["reasonCode"]
	d.stage(stageDNS, failureStage(reason), reason, start)
}

func (d *diagnosticRun) protocolResult(p provider, result *v1.HealthResult, start time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p.VerificationLevel == "Network" || d.operation == OperationConnect || d.operation == OperationTLSHandshake {
		d.stage(stageProtocol, "NotApplicable", "", time.Time{})
		return
	}
	if d.Stages[stageTCP].Status != "Passed" || d.Stages[stageTLS].ReasonCode != "" {
		return
	}
	if !d.protocolStarted.IsZero() {
		start = d.protocolStarted
	}
	if result.Success || d.protocolDetected && d.Stages[stageResult].Status == "Failed" {
		d.VerificationLevel = p.VerificationLevel
		d.stage(stageProtocol, "Passed", "", start)
		return
	}
	reason := result.Metadata["reasonCode"]
	switch reason {
	case "ConnectionTimeout":
		reason = "ProtocolTimeout"
	case "ProtocolError":
		reason = "ProtocolMismatch"
	case "SocketError":
		reason = "InvalidProtocolResponse"
	case "AuthenticationRequired":
		d.stage(stageProtocol, "Blocked", reason, start)
		return
	case "CertificateExpiring":
		d.VerificationLevel = p.VerificationLevel
	}
	d.stage(stageProtocol, failureStage(reason), reason, start)
}

func failureStage(reason string) string {
	switch reason {
	case "ConnectionTimeout", "DnsTimeout", "ProtocolTimeout":
		return "Timeout"
	case "ExecutionCancelled":
		return "Cancelled"
	default:
		return "Failed"
	}
}

func (d *diagnosticRun) finish(result *v1.HealthResult) {
	d.finished = true
	// Transport libraries can wrap a rejected dial in a generic network error.
	// Keep the authoritative denial in the persisted observation.
	if d.Policy != nil && d.Policy.Decision == "Denied" && result.ErrorType != "policy_denied" {
		fail(result, "policy_denied", "PolicyDenied", "The current outbound policy denied the connection.", "Unknown")
	}
	d.DurationMS, d.Message = result.LatencyMs, result.ErrorMessage
	d.HealthStatus, d.ReasonCode = result.Metadata["status"], result.Metadata["reasonCode"]
	if d.Stages[stageTCP].Status == "Running" {
		d.stage(stageTCP, failureStage(d.ReasonCode), d.ReasonCode, d.tcpStarted)
		if d.HealthStatus == "Unhealthy" {
			d.NetworkReachability = "ConnectionFailed"
		}
	}
	if reason := d.Stages[stageProtocol].ReasonCode; reason != "" && result.ErrorType != "policy_denied" {
		d.ReasonCode = reason
	}
	switch {
	case result.Success || d.ReasonCode == "LatencyWarning" || d.ReasonCode == "CertificateExpiring" && d.HealthStatus == "Degraded":
		d.ExecutionStatus = "Passed"
	case d.ReasonCode == "PolicyDenied" || d.ReasonCode == "AgentUnavailable" || d.ReasonCode == "ExecutionCapacity" || d.ReasonCode == "AuthenticationRequired":
		d.ExecutionStatus = "Blocked"
	case d.ReasonCode == "ExecutionCancelled":
		d.ExecutionStatus = "Cancelled"
	default:
		d.ExecutionStatus = "Failed"
	}
	switch d.ReasonCode {
	case "PolicyDenied":
		d.RecommendedActionCode = "ReviewEffectivePolicy"
	case "ConnectionTimeout", "ConnectionRefused", "HostUnreachable", "NetworkUnreachable", "SocketError", "ConnectionReset":
		d.RecommendedActionCode = "ReviewConnectivity"
	case "DnsResolutionFailed", "DnsTimeout":
		d.RecommendedActionCode = "ReviewDns"
	case "AuthenticationRequired":
		d.RecommendedActionCode = "ReviewAuthenticationRequirements"
	case "ProtocolMismatch", "ProtocolTimeout", "InvalidProtocolResponse", "UnsupportedHealthProtocol", "UnexpectedHttpStatus", "TlsNotSupported", "TlsHandshakeFailed", "TlsValidationFailed", "CertificateExpired", "CertificateExpiring":
		d.RecommendedActionCode = "ReviewProtocol"
	case "InvalidConfiguration":
		d.RecommendedActionCode = "ReviewConfiguration"
	case "AgentUnavailable", "ExecutionCapacity":
		d.RecommendedActionCode = "ReviewExecutor"
	}
	if d.Stages[stageTLS].ReasonCode != "" {
		d.ReasonCode = d.Stages[stageTLS].ReasonCode
	}
	if d.ReasonCode == "LatencyWarning" && d.operationalState == "Healthy" {
		d.operationalState = "Degraded"
	}
	d.finishEvidence(result)
	d.stage(stageHealth, "Passed", d.HealthStatus, time.Now())
	if d.AuthenticationMode != "" {
		d.CredentialDiagnostic = secrets.Explain(d.ReasonCode)
		order := []string{"ConfigurationValidation", "ExecutionSourceValidation", "SecurityPolicy", "DestinationAuthorization", "DnsResolution", "ResolvedAddressPolicy", "TcpConnectivity", "TlsValidation", "SecretResolution", "ServiceAuthentication", "ProtocolValidation", "ResultValidation", "OperationalValidation", "FinalHealthEvaluation"}
		slices.SortStableFunc(d.Stages, func(a, b DiagnosticStage) int { return slices.Index(order, a.Name) - slices.Index(order, b.Name) })
	} else {
		d.stage(stageCredential, "NotApplicable", "", time.Time{})
		d.stage(stageAuthentication, "NotApplicable", "", time.Time{})
	}
	encoded, _ := json.Marshal(d.Diagnostic)
	result.Metadata["diagnostics"] = string(encoded)
}

func ResultDiagnostic(result *v1.HealthResult) *Diagnostic {
	var diagnostic Diagnostic
	if json.Unmarshal([]byte(result.GetMetadata()["diagnostics"]), &diagnostic) != nil || diagnostic.ExecutionID == "" {
		return nil
	}
	return &diagnostic
}
