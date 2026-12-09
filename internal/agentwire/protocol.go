// Package agentwire contains the closed credentialless polling protocol.
package agentwire

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/company/service-registry/internal/buildinfo"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

var Version = buildinfo.Current().Version

const Protocol = "1"
const Prefix = "/agent/v1/"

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
	health.LocalRevisions
	Executor  string `json:"executorId"`
	Check     string `json:"configurationId"`
	Version   string `json:"version"`
	Readiness string `json:"readiness"`
	Timeout   int    `json:"timeoutSeconds"`
}
type Job struct {
	Agent       string              `json:"agentId"`
	Environment string              `json:"environmentId"`
	Issued      time.Time           `json:"issuedAt"`
	Request     health.LocalRequest `json:"request"`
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
}

func (r Report) Valid(objective string) bool {
	if r.Operational != "Unknown" && r.Operational != "NotApplicable" || r.Protocol != "Unknown" && r.Protocol != "NotApplicable" {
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
	case "TCP":
		if len(r.Capabilities) != 1 || r.Capabilities[0] != "TCP" {
			return false
		}
	case "TLS":
		if len(r.Capabilities) != 2 || r.Capabilities[0] != "TCP" || r.Capabilities[1] != "TLS" || r.TLS != "Passed" {
			return false
		}
	default:
		return false
	}
	switch r.Code {
	case "Verified", "ConnectionRefused", "ConnectionTimeout", "TlsCertificateInvalid", "TlsHandshakeFailed", "TlsValidationFailed", "CertificateExpired", "ConnectionReset", "NetworkUnreachable", "HostUnreachable", "SecurityPolicyDenied", "AgentLocalPolicyDenied", "ExecutionFailed", "ConfigurationRevisionMismatch":
	default:
		return false
	}
	switch r.Outcome {
	case "Passed":
		return r.Code == "Verified" && r.Reachability == "Reachable" && (r.Level == "TCP" && objective == health.LocalTCPVerification || r.Level == "TLS" && objective == health.LocalTLSVerification)
	case "Blocked":
		return (r.Code == "SecurityPolicyDenied" || r.Code == "AgentLocalPolicyDenied" || r.Code == "ConfigurationRevisionMismatch") && r.Level == "None" && r.Reachability == "Blocked"
	case "Failed", "Unknown":
		return r.Code != "Verified" && (r.Level == "None" || r.Level == "TCP") && (r.Reachability == "Unknown" || r.Reachability == "Unreachable" || r.Reachability == "Reachable" && r.Level == "TCP")
	}
	return false
}
