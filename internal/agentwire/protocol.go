// Package agentwire contains the closed credentialless polling protocol.
package agentwire

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

var Version = buildinfo.Current().Version

const Protocol = "1"
const Prefix = "/agent/v1/"

const (
	EnrollmentRequired           = "EnrollmentRequired"
	IdentityUnreadable           = "IdentityUnreadable"
	IdentityRejected             = "IdentityRejected"
	AgentRevoked                 = "AgentRevoked"
	AgentDisabled                = "AgentDisabled"
	CredentialExpired            = "CredentialExpired"
	CoreUnreachable              = "CoreUnreachable"
	CoreTLSValidationFailed      = "CoreTLSValidationFailed"
	CoreRequestRejected          = "CoreRequestRejected"
	HeartbeatStale               = "HeartbeatStale"
	LocalExecutionDisabled       = "LocalExecutionDisabled"
	ExecutionPolicyUnavailable   = "ExecutionPolicyUnavailable"
	ExecutionPolicyInvalid       = "ExecutionPolicyInvalid"
	ExecutionPolicyScopeMismatch = "ExecutionPolicyScopeMismatch"
)

var Digest = regexp.MustCompile("^[0-9a-f]{64}$")
var Label = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9 ._-]{0,62}$")

func ID(s string) bool { u, e := uuid.Parse(s); return e == nil && u != uuid.Nil && u.String() == s }

var endpointPath = regexp.MustCompile(`^(/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)*/?$`)

func Origin(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !endpointPath.MatchString(u.Path) || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(raw, "?#\\") {
		return "", errors.New("Core requires an HTTPS origin")
	}
	return "https://" + u.Host + strings.TrimSuffix(u.Path, "/"), nil
}

type Identity struct {
	ID          string `json:"agentId"`
	Name        string `json:"name"`
	Environment string `json:"environmentId"`
	Credential  string `json:"credential"`
	Core        string `json:"core,omitempty"`
}
type Session struct {
	Token   string `json:"token"`
	Expires int64  `json:"expiresAt"`
}
type Enrollment struct {
	Host         string `json:"hostname"`
	Architecture string `json:"architecture"`
	Version      string `json:"version"`
}
type Beat struct {
	CentralPolicy *health.AgentDeploymentCeiling `json:"centralPolicy,omitempty"`
	Destinations  []health.DeploymentDestination `json:"destinations,omitempty"`
	health.LocalRevisions
	Executor    string                   `json:"executorId"`
	Check       string                   `json:"configurationId"`
	HostPin     string                   `json:"hostPin,omitempty"`
	DNSName     string                   `json:"dnsName,omitempty"`
	Environment string                   `json:"environmentId,omitempty"`
	Definitions []health.LocalDefinition `json:"definitions,omitempty"`
	DNS         bool                     `json:"dnsSupported,omitempty"`
	HTTP        bool                     `json:"httpSupported,omitempty"`
	Hostname    string                   `json:"hostname,omitempty"`
	Version     string                   `json:"version"`
	Readiness   string                   `json:"readiness"`
	Timeout     int                      `json:"timeoutSeconds"`
}

func LocalReadinessReason(readiness string) string {
	switch readiness {
	case "Restricted":
		return LocalExecutionDisabled
	case "Invalid policy":
		return ExecutionPolicyInvalid
	case ExecutionPolicyUnavailable:
		return ExecutionPolicyUnavailable
	default:
		return ""
	}
}

func (b Beat) ValidReadyPolicy() bool {
	if !Digest.MatchString(b.Policy) || !ID(b.Executor) || !health.ValidAgentDefinitions(b.Definitions) || !health.ValidDeploymentDestinations(b.Destinations) {
		return false
	}
	if b.CentralPolicy != nil && (!b.CentralPolicy.Valid() || b.Timeout < 1 || b.Timeout > 30) {
		return false
	}
	if b.Check == "" {
		return b.Configuration == "" && b.HostPin == "" && b.DNSName == "" && b.Environment == "" &&
			(len(b.Definitions)+len(b.Destinations) == 0 && b.CentralPolicy == nil && b.Timeout == 0 ||
				(len(b.Definitions)+len(b.Destinations) > 0 || b.CentralPolicy != nil) && b.Timeout >= 1 && b.Timeout <= 30)
	}
	return Digest.MatchString(b.Configuration) && ID(b.Check) && b.Timeout >= 1 && b.Timeout <= 30 &&
		(b.HostPin == "" || health.AgentAddress(b.HostPin)) && (b.Environment == "" || ID(b.Environment)) &&
		(b.DNSName == "" || b.HostPin != "" && health.AgentHostname(b.DNSName))
}

type Job struct {
	CentralPolicy   bool                `json:"centralPolicy,omitempty"`
	Agent           string              `json:"agentId"`
	Environment     string              `json:"environmentId"`
	Issued          time.Time           `json:"issuedAt"`
	Monitor         string              `json:"monitorId,omitempty"`
	MonitorRevision string              `json:"monitorRevision,omitempty"`
	PolicyRevision  string              `json:"authorizationRevision,omitempty"`
	Request         health.LocalRequest `json:"request"`
}
type Report struct {
	Capabilities []string `json:"verifiedCapabilities"`
	Duration     *int32   `json:"durationMs"`
	Latency      *int64   `json:"networkLatencyMs"`
	Operational  string   `json:"operationalHealth"`
	Protocol     string   `json:"protocolAvailability"`
	TLS          string   `json:"tlsValidation"`
	ID           string   `json:"executionId"`
	Outcome      string   `json:"checkOutcome"`
	Reachability string   `json:"reachability"`
	Level        string   `json:"verificationLevel"`
	Code         string   `json:"diagnosticCode"`
	DNS          string   `json:"dnsStatus,omitempty"`
	Addresses    string   `json:"addressValidation,omitempty"`
}

func (r Report) Valid(objective string) bool {
	switch r.DNS {
	case "", "Passed", "Failed", "Timeout":
	default:
		return false
	}
	switch r.Addresses {
	case "", "Passed", "Denied", "Failed":
	default:
		return false
	}
	if r.Addresses != "" && r.DNS != "Passed" ||
		r.Code == "DnsResolutionFailed" && r.DNS != "Failed" || r.Code == "DnsTimeout" && r.DNS != "Timeout" {
		return false
	}
	http := objective == health.LocalHTTPVerification
	dns := objective == health.LocalDNSVerification
	if r.Operational != "Unknown" && r.Operational != "NotApplicable" || r.Protocol != "Unknown" && r.Protocol != "NotApplicable" && !(http && r.Protocol == "Detected") {
		return false
	}
	if r.Duration != nil && (*r.Duration < 0 || *r.Duration > 31000) || r.Latency != nil && (*r.Latency < 0 || *r.Latency > 31000) {
		return false
	}
	switch r.TLS {
	case "Passed", "Failed", "NotApplicable", "NotExecuted", "Timeout", "Skipped":
	default:
		return false
	}
	switch r.Level {
	case "None":
		if len(r.Capabilities) != 0 {
			return false
		}
	case "DNS":
		if !dns || r.DNS != "Passed" || r.Addresses != "" || !slices.Equal(r.Capabilities, []string{"DNS"}) {
			return false
		}
	case "TCP":
		if len(r.Capabilities) != 1 || r.Capabilities[0] != "TCP" {
			return false
		}
	case "TLS":
		if len(r.Capabilities) != 2 || r.Capabilities[0] != "TCP" || r.Capabilities[1] != "TLS" || r.TLS != "Passed" {
			return false
		}
	case "Protocol":
		if !http || r.Protocol != "Detected" || !(slices.Equal(r.Capabilities, []string{"TCP", "Protocol"}) ||
			slices.Equal(r.Capabilities, []string{"TCP", "TLS", "Protocol"}) && r.TLS == "Passed") {
			return false
		}
	default:
		return false
	}
	switch r.Code {
	case "UnexpectedHttpStatus", "AuthenticationRequired", "AuthorizationDenied":
		if !http || r.Level != "Protocol" {
			return false
		}
	case "Verified", "ConnectionRefused", "ConnectionTimeout", "TlsCertificateInvalid", "TlsHandshakeFailed", "TlsValidationFailed", "CertificateExpired", "ConnectionReset", "NetworkUnreachable", "HostUnreachable", "SecurityPolicyDenied", "AgentLocalPolicyDenied", "ExecutionFailed", "ConfigurationRevisionMismatch", "DnsResolutionFailed", "DnsTimeout":
	default:
		return false
	}
	switch r.Outcome {
	case "Passed":
		if dns {
			return r.Level == "DNS" && r.Code == "Verified" && r.Reachability == "Unknown" &&
				r.Protocol == "NotApplicable" && r.TLS == "NotApplicable"
		}
		return r.Code == "Verified" && r.Reachability == "Reachable" && (r.Level == "TCP" && objective == health.LocalTCPVerification || r.Level == "TLS" && objective == health.LocalTLSVerification || http && r.Level == "Protocol")
	case "Blocked":
		return (r.Code == "SecurityPolicyDenied" || r.Code == "AgentLocalPolicyDenied" || r.Code == "ConfigurationRevisionMismatch") && r.Level == "None" && r.Reachability == "Blocked"
	case "Failed", "Unknown":
		return r.Code != "Verified" && (r.Level == "None" || r.Level == "TCP" || http && (r.Level == "TLS" || r.Level == "Protocol")) &&
			(r.Reachability == "Unknown" || r.Reachability == "Unreachable" || r.Reachability == "Reachable" && r.Level != "None")
	}
	return false
}

// ObservationReport limits local executor evidence to the credentialless wire contract.
func ObservationReport(def health.LocalDefinition, diagnostic *health.Diagnostic) Report {
	r := Report{ID: diagnostic.ExecutionID}
	ev := diagnostic.Evidence
	r.Capabilities = ev.Capabilities
	r.Operational = ev.Operational
	r.Protocol = ev.Protocol
	r.TLS = ev.TLSValidation
	r.Duration = &diagnostic.DurationMS
	r.Latency = diagnostic.NetworkLatencyMS
	r.Outcome = ev.Outcome
	r.Level = ev.Level
	r.Reachability = ev.Reachability
	r.Code = ev.Code
	hostname := health.AgentHostname(def.Host)
	if hostname || def.Objective == health.LocalDNSVerification {
		for _, stage := range diagnostic.Stages {
			switch stage.Name {
			case "DnsResolution":
				if stage.Status == "Passed" || stage.Status == "Failed" || stage.Status == "Timeout" {
					r.DNS = stage.Status
				}
			case "ResolvedAddressPolicy":
				if stage.Status == "Passed" || stage.Status == "Denied" || stage.Status == "Failed" {
					r.Addresses = stage.Status
				}
			}
		}
		// Agent reports carry DNS separately from their TCP and TLS levels.
		if hostname && def.Objective != health.LocalDNSVerification && r.DNS == "Passed" && len(r.Capabilities) > 0 && r.Capabilities[0] == "DNS" {
			r.Capabilities = r.Capabilities[1:]
			if r.Level == "DNS" {
				r.Level = "None"
			}
		}
	}
	if def.Objective == health.LocalDNSVerification {
		r.Reachability, r.Operational, r.Protocol, r.TLS = "Unknown", "NotApplicable", "NotApplicable", "NotApplicable"
	}
	if def.Objective == health.LocalHTTPVerification {
		r.Operational = "NotApplicable"
		if r.Outcome == "Blocked" && (r.Code == "AuthorizationDenied" || r.Code == "AuthenticationRequired") {
			r.Outcome = "Failed"
		}
		if len(r.Capabilities) > 0 && r.Capabilities[len(r.Capabilities)-1] == "Operational" {
			r.Capabilities = r.Capabilities[:len(r.Capabilities)-1]
			r.Level = "Protocol"
		}
	}
	if r.Outcome == "Passed" {
		r.Code = "Verified"
	} else if r.Outcome == "Blocked" {
		r.Code = "SecurityPolicyDenied"
	} else {
		switch r.Code {
		case "ConnectionRefused", "ConnectionTimeout", "TlsCertificateInvalid", "TlsHandshakeFailed", "TlsValidationFailed", "CertificateExpired", "ConnectionReset", "NetworkUnreachable", "HostUnreachable", "DnsResolutionFailed", "DnsTimeout", "UnexpectedHttpStatus", "AuthenticationRequired", "AuthorizationDenied":
		default:
			r.Code = "ExecutionFailed"
		}
	}
	if !r.Valid(def.Objective) {
		return Report{ID: r.ID, Operational: "Unknown", Protocol: "Unknown", TLS: "NotExecuted", Outcome: "Unknown", Level: "None", Reachability: "Unknown", Code: "ExecutionFailed"}
	}
	return r
}
