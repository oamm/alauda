package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

func runAgentDraftPreview(w http.ResponseWriter, r *http.Request, db *storage.Database, executor *health.Executor, id string, target storage.HealthCheckTarget) {
	ctx := r.Context()
	a, err := db.Agent(ctx, id)
	if adminError(w, err) {
		return
	}
	requested := health.DiagnosticSource{Type: "Agent", Name: a.Name, AgentID: a.ID}
	scope, err := health.HealthConnectionScope(health.Target{Check: target.Check, Address: target.Address,
		Port: target.Port, Path: target.Path, EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Source: "Agent"})
	if err != nil {
		publicError(w, 400, "validation_failed", "Review the draft destination and protocol.", nil)
		return
	}
	finish := func(revision string, report *agentwire.Report, code, message string) {
		diagnostic := health.Diagnostic{
			ConfigurationRevision: revision, ExecutionStatus: "Could not start", ExecutionSource: health.DiagnosticSource{Type: "None", Name: "Not executed"},
			RequestedExecutionSource: &requested, ReasonCode: code, Message: message,
			CheckedAt: time.Now().UTC(), HealthStatus: "Unknown", NetworkReachability: "Unknown", VerificationLevel: "None",
			Target: scope.DiagnosticTarget, EnvironmentID: scope.EnvironmentID, ServiceID: scope.ServiceID,
			Stages: []health.DiagnosticStage{
				{Name: "DnsResolution", Status: "NotExecuted"},
				{Name: "ResolvedAddressPolicy", Status: "NotExecuted"},
			},
		}
		if report != nil {
			diagnostic.ReasonCode, diagnostic.ExecutionID = report.Code, report.ID
			if report.DNS != "" {
				diagnostic.Stages[0].Status = report.DNS
			}
			if report.Addresses != "" {
				diagnostic.Stages[1].Status = report.Addresses
			}
			if report.Duration != nil {
				diagnostic.DurationMS = *report.Duration
			}
			if report.Code != "AgentLocalPolicyDenied" && (report.Code != "ExecutionFailed" || report.Duration != nil) {
				diagnostic.ExecutionStatus, diagnostic.ExecutionSource = report.Outcome, requested
				diagnostic.NetworkReachability, diagnostic.VerificationLevel, diagnostic.NetworkLatencyMS = report.Reachability, report.Level, report.Latency
				diagnostic.Evidence = &health.Evidence{
					Outcome: report.Outcome, Code: report.Code, Level: report.Level, Capabilities: report.Capabilities,
					Reachability: report.Reachability, TLSValidation: report.TLS, Protocol: report.Protocol, Operational: report.Operational,
					Operation: health.CheckOperation(target.Check),
				}
			} else {
				diagnostic.Message = "The Agent could not start the installed check. Review its execution policy and logs."
			}
		}
		writeJSON(w, 200, map[string]any{"status": diagnostic.HealthStatus, "reasonCode": diagnostic.ReasonCode,
			"message": diagnostic.Message, "executionSource": diagnostic.ExecutionSource.Type, "verificationLevel": diagnostic.VerificationLevel,
			"checkedAt": diagnostic.CheckedAt, "durationMs": diagnostic.DurationMS, "diagnostics": diagnostic, "evidence": diagnostic.Evidence})
	}
	if !slices.Contains(a.Environments, target.EnvironmentID) {
		finish("", nil, "AgentEnvironmentUnauthorized", storage.ErrAgentEnvironment.Error())
		return
	}
	if a.Connectivity != "Online" || a.Readiness != "Ready" {
		code := a.ReadinessReason
		if code == "" {
			code = "AgentUnavailable"
		}
		finish("", nil, code, "The selected Agent is unavailable. Check its connectivity and its installed policy.")
		return
	}
	// The synchronous preview has a bounded queue window, execution, and report
	// grace period. It can outlast the normal server write deadline.
	const previewTimeout = 51 * time.Second
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(previewTimeout + time.Second))
	job, err := db.QueueAgentDraft(ctx, adminActor(r), executor, a, target)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrAgentDraftConfiguration):
			finish("", nil, "AgentCheckConfigurationUnavailable", err.Error())
		case errors.Is(err, storage.ErrAgentPolicy):
			finish("", nil, "AgentNetworkPolicyDenied", "The current outbound policy denies the selected Agent and destination.")
		case errors.Is(err, storage.ErrAdminConflict), errors.Is(err, sql.ErrNoRows):
			finish("", nil, "AgentExecutionBusy", "The Agent is busy or its policy changed. Retry after its current execution finishes.")
		case agentConfigurationCode(err) != "":
			finish("", nil, agentConfigurationCode(err), err.Error())
		default:
			adminError(w, err)
		}
		return
	}
	wait, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	report, revision, err := db.WaitAgentDraft(wait, a.ID, job)
	if err != nil {
		if ctx.Err() != nil {
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer stop()
			_ = db.CancelPendingAgentDraft(cleanup, a.ID, job)
			return
		}
		finish("", nil, "AgentEvidenceUnavailable", "The Agent did not return evidence before the deadline. Check its connection and effective policy.")
		return
	}
	finish(revision, report, "", "")
}
