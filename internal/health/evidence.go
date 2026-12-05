package health

import (
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

const (
	ObjectiveKey         = "verificationObjective"
	NetworkObjective     = "NetworkReachability"
	SecureObjective      = "SecureConnectivity"
	ProtocolObjective    = "ProtocolAvailability"
	OperationalObjective = "OperationalHealth"
	DNSObjective         = "DNSResolution"
	LegacyObjective      = "Legacy"
)

type Evidence struct {
	Objective              string   `json:"verificationObjective"`
	Level                  string   `json:"verificationLevel"`
	Capabilities           []string `json:"verifiedCapabilities"`
	Reachability           string   `json:"reachability"`
	Protocol               string   `json:"protocolAvailability"`
	Operational            string   `json:"operationalHealth"`
	Outcome                string   `json:"checkOutcome"`
	Code                   string   `json:"diagnosticCode"`
	AuthenticationRequired bool     `json:"authenticationRequired"`
	TLSValidation          string   `json:"tlsValidation"`
}

// Definition advertises capabilities of the actual probe, not the endpoint kind.
func objectives(p provider) []string {
	switch p.ID {
	case "dns":
		return []string{DNSObjective}
	case "tls":
		return []string{NetworkObjective, SecureObjective}
	}
	out := []string{NetworkObjective}
	if p.ID == "http" || p.ID == "https" || p.ID == "redis" || p.ID == "grpc" {
		out = append(out, SecureObjective)
	}
	if p.VerificationLevel != "Network" {
		out = append(out, ProtocolObjective)
	}
	if p.VerificationLevel == "Functional" || p.ID == "redis" || p.ID == "postgres" {
		out = append(out, OperationalObjective)
	}
	return out
}

func defaultObjective(p provider) string {
	switch p.ID {
	case "tls":
		return SecureObjective
	case "dns":
		return DNSObjective
	}
	if p.VerificationLevel == "Network" {
		return NetworkObjective
	}
	return ProtocolObjective
}

func tlsEnabled(p provider, config map[string]string) bool {
	switch p.ID {
	case "tls", "https":
		return true
	case "http":
		return config["scheme"] == "https"
	case "redis", "grpc":
		return config["tls"] != "false"
	}
	return false
}

func validateObjective(p provider, data map[string]string) error {
	objective := data[ObjectiveKey]
	if objective == "" {
		return nil
	}
	for _, allowed := range objectives(p) {
		if objective == allowed && (objective != SecureObjective || tlsEnabled(p, data)) {
			return nil
		}
	}
	return &ConfigurationError{ObjectiveKey, "Select an objective supported by the provider and transport."}
}

func (d *diagnosticRun) tlsResult(start time.Time, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return
	}
	if err == nil {
		d.stage(stageTLS, "Passed", "", start)
		return
	}
	_, reason, _, _ := networkError(err, false)
	if reason == "SocketError" || reason == "ConnectionReset" {
		reason = "TlsHandshakeFailed"
	}
	d.stage(stageTLS, failureStage(reason), reason, start)
}

func (d *diagnosticRun) detected() {
	if d != nil {
		d.protocolDetected = true
	}
}

func (d *diagnosticRun) operational(status string) {
	if d != nil {
		d.operationalState = status
		d.detected()
	}
}

func (d *diagnosticRun) evidence(result *v1.HealthResult) Evidence {
	objective := d.objective
	if objective == "" {
		objective = LegacyObjective
	}
	e := Evidence{Objective: objective, Level: "None", Capabilities: []string{}, Reachability: "Unknown", Protocol: "Unknown", Operational: "Unknown", Outcome: "Unknown", Code: d.ReasonCode, TLSValidation: d.Stages[stageTLS].Status}
	add := func(level string) { e.Capabilities = append(e.Capabilities, level); e.Level = level }
	if d.Stages[stageDNS].Status == "Passed" {
		add("DNS")
	}
	if d.Stages[stageTCP].Status == "Passed" {
		add("TCP")
		e.Reachability = "Reachable"
	}
	if d.Stages[stageTLS].Status == "Passed" {
		add("TLS")
	}
	if d.protocolDetected {
		add("Protocol")
		e.Protocol = "Detected"
	} else if d.ReasonCode == "ProtocolMismatch" || d.ReasonCode == "ProtocolError" || d.ReasonCode == "InvalidProtocolResponse" && d.Stages[stageTCP].Status == "Passed" && d.Stages[stageTLS].Status != "Failed" {
		e.Protocol = "NotDetected"
	}
	if d.operationalState != "" {
		add("Operational")
		e.Operational = d.operationalState
		started := d.protocolStarted
		if started.IsZero() {
			started = time.Now()
		}
		d.stage(stageOperational, "Passed", "", started)
		if e.Operational == "Unhealthy" {
			d.Stages[stageOperational].Status = "Failed"
		}
	} else if d.protocolDetected && (d.ReasonCode == "AuthenticationRequired" || d.ReasonCode == "AuthorizationDenied") {
		d.stage(stageOperational, "NotExecuted", d.ReasonCode, time.Time{})
	} else if d.protocolDetected && d.objective == OperationalObjective && d.ReasonCode == "ProtocolTimeout" {
		d.stage(stageOperational, "Timeout", d.ReasonCode, d.protocolStarted)
	}
	e.AuthenticationRequired = d.protocolDetected && d.ReasonCode == "AuthenticationRequired"
	if d.providerID == "dns" {
		e.Reachability, e.Protocol, e.Operational = "NotApplicable", "NotApplicable", "NotApplicable"
	} else if d.networkOnly && e.Reachability == "Reachable" {
		e.Protocol, e.Operational = "NotApplicable", "NotApplicable"
	}
	if d.ReasonCode == "PolicyDenied" {
		e.Reachability, e.Protocol, e.Operational, e.Outcome = "Blocked", "Unknown", "Unknown", "Blocked"
		return e
	}
	if d.ReasonCode == "AgentUnavailable" || d.ReasonCode == "ExecutionCapacity" {
		e.Outcome = "Blocked"
		return e
	}
	switch d.ReasonCode {
	case "ExecutionCancelled", "InvalidConfiguration", "UnsupportedHealthProtocol":
		e.Outcome = "NotExecuted"
		if d.protocolDetected {
			e.Outcome = "Unknown"
		}
		return e
	}
	networkFailed := d.Stages[stageDNS].Status == "Failed" || d.Stages[stageDNS].Status == "Timeout" || d.Stages[stageTCP].Status == "Failed" || d.Stages[stageTCP].Status == "Timeout"
	if networkFailed && d.providerID != "dns" && e.Reachability != "Reachable" {
		e.Reachability = "Unreachable"
	}
	if objective == LegacyObjective {
		switch d.ExecutionStatus {
		case "Passed", "Failed", "Blocked":
			e.Outcome = d.ExecutionStatus
		}
		if e.AuthenticationRequired {
			e.Outcome = "Unknown"
		}
		return e
	}
	switch {
	case objective == NetworkObjective && e.Reachability == "Reachable",
		objective == SecureObjective && e.TLSValidation == "Passed",
		objective == ProtocolObjective && e.Protocol == "Detected",
		objective == OperationalObjective && (e.Operational == "Healthy" || e.Operational == "Degraded"),
		objective == DNSObjective && result.Success:
		e.Outcome = "Passed"
	case networkFailed || objective == DNSObjective && !result.Success,
		e.TLSValidation == "Failed" || e.TLSValidation == "Timeout",
		objective == ProtocolObjective && e.Protocol == "NotDetected",
		objective == OperationalObjective && (e.Operational == "Unhealthy" || d.ReasonCode == "ProtocolTimeout" || e.Protocol == "NotDetected"):
		e.Outcome = "Failed"
	}
	return e
}

func (d *diagnosticRun) finishEvidence(result *v1.HealthResult) {
	e := d.evidence(result)
	d.Evidence = &e
	if e.Protocol == "Detected" {
		d.Stages[stageProtocol].Status = "Passed"
	}
	if d.objective == "" {
		return
	}
	d.VerificationLevel = e.Level
	if d.networkOnly || d.objective == SecureObjective || d.objective == NetworkObjective {
		d.stage(stageProtocol, "NotApplicable", "", time.Time{})
		d.stage(stageOperational, "NotApplicable", "", time.Time{})
	}
	d.HealthStatus = e.Operational
	if d.HealthStatus == "NotApplicable" {
		d.HealthStatus = "Unknown"
	}
	d.ExecutionStatus = e.Outcome
	result.Success = e.Outcome == "Passed"
	result.Metadata["status"] = d.HealthStatus
	result.Metadata["checkOutcome"] = e.Outcome
	result.Metadata["verificationLevel"] = e.Level
	result.Metadata["operationalHealth"] = d.HealthStatus
	if result.Success {
		result.ErrorType, result.ErrorMessage = "", ""
	}
}

// EvidenceFromMetadata leaves pre-evidence rows untouched.
func EvidenceFromMetadata(metadata map[string]string) *Evidence {
	return ResultEvidence(&v1.HealthResult{Metadata: metadata})
}

func ResultEvidence(result *v1.HealthResult) *Evidence {
	if d := ResultDiagnostic(result); d != nil {
		return d.Evidence
	}
	return nil
}

func ConfigureNewCheck(typ v1.HealthCheckType, data map[string]string) map[string]string {
	p, ok := providerFor(typ)
	if !ok {
		return data
	}
	if data == nil {
		data = map[string]string{}
	}
	if data[ObjectiveKey] == "" {
		data[ObjectiveKey] = defaultObjective(p)
	}
	data["policyVersion"] = "1"
	return data
}
