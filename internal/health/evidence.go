package health

import (
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

type Evidence struct {
	Operation              string   `json:"operation,omitempty"`
	OperationName          string   `json:"operationName,omitempty"`
	Objective              string   `json:"verificationObjective,omitempty"` // Historical evidence only.
	Level                  string   `json:"verificationLevel"`
	Capabilities           []string `json:"verifiedCapabilities"`
	Reachability           string   `json:"reachability"`
	Protocol               string   `json:"protocolAvailability"`
	Operational            string   `json:"operationalHealth"`
	Outcome                string   `json:"checkOutcome"`
	Code                   string   `json:"diagnosticCode"`
	AuthenticationRequired bool     `json:"authenticationRequired"`
	TLSValidation          string   `json:"tlsValidation"`
	TLSMode                string   `json:"tlsMode,omitempty"`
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
	e := Evidence{Operation: d.operation, OperationName: describeOperation(d.operation).Name, Level: "None", Capabilities: []string{}, Reachability: "Unknown", Protocol: "Unknown", Operational: "Unknown", Outcome: d.ExecutionStatus, Code: d.ReasonCode, TLSValidation: d.Stages[stageTLS].Status, TLSMode: d.tlsMode}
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
	} else if d.protocolDetected && d.ReasonCode == "ProtocolTimeout" {
		d.stage(stageOperational, "Timeout", d.ReasonCode, d.protocolStarted)
	}
	e.AuthenticationRequired = d.protocolDetected && d.ReasonCode == "AuthenticationRequired"
	if d.providerID == "dns" {
		e.Reachability, e.Protocol, e.Operational = "NotApplicable", "NotApplicable", "NotApplicable"
	} else if d.operation == OperationConnect && e.Reachability == "Reachable" {
		e.Protocol, e.Operational = "NotApplicable", "NotApplicable"
	}
	if d.ReasonCode == "PolicyDenied" {
		e.Reachability, e.Protocol, e.Operational, e.Outcome = "Blocked", "Unknown", "Unknown", "Blocked"
		return e
	}
	switch d.ReasonCode {
	case "ExecutionCancelled", "InvalidConfiguration", "UnsupportedHealthProtocol":
		e.Outcome = "NotExecuted"
	case "SecretResolutionFailed", "SecretNotFound", "ProviderCredentialsUnavailable", "SecretBindingRevisionMismatch",
		"SecretBindingDenied", "SecretAccessDenied", "AuthenticationProfileUnavailable", "AuthorizationDenied",
		"SecretProviderUnavailable", "SecretProviderTimeout", "SecretProviderDisabled", "SecretReferenceDisabled":
		e.Outcome = "Blocked"
	}
	networkFailed := d.Stages[stageDNS].Status == "Failed" || d.Stages[stageDNS].Status == "Timeout" || d.Stages[stageTCP].Status == "Failed" || d.Stages[stageTCP].Status == "Timeout"
	if networkFailed && d.providerID != "dns" && e.Reachability != "Reachable" {
		e.Reachability = "Unreachable"
	}

	return e
}

func (d *diagnosticRun) finishEvidence(result *v1.HealthResult) {
	e := d.evidence(result)
	d.Evidence = &e
	if e.Protocol == "Detected" {
		d.Stages[stageProtocol].Status = "Passed"
	}
	d.VerificationLevel = e.Level
	if d.operation == OperationConnect || d.operation == OperationTLSHandshake {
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
