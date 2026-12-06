package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

type reportedHealthInput struct {
	ReporterService  string                `json:"reporterService"`
	ReporterInstance string                `json:"reporterInstance"`
	Environment      string                `json:"environment"`
	ObservedAt       time.Time             `json:"observedAt"`
	Checks           []storage.Observation `json:"checks"`
}

var reportReasons = map[string]bool{
	"Success": true, "ReportedFailure": true, "ReportedDegradation": true, "NoObservation": true,
	"ConnectionRefused": true, "ConnectionTimeout": true, "DnsResolutionFailed": true, "TlsValidationFailed": true,
	"CertificateExpired": true, "UnexpectedHttpStatus": true, "AuthenticationRequired": true, "ProtocolError": true,
	"UnsupportedHealthProtocol": true, "PolicyDenied": true,
}

func registerReportedHealth(mux *http.ServeMux, db *storage.Database) {
	repo := storage.NewHealthRepository(db)
	mux.HandleFunc("/api/v1/health/reporter-bindings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var input struct {
			ApplicationKeyID   string   `json:"applicationKeyId"`
			InstanceID         string   `json:"instanceId"`
			TargetServiceIDs   []string `json:"targetServiceIds,omitempty"`
			EvidenceTTLSeconds int      `json:"evidenceTtlSeconds,omitempty"`
		}
		if !decodePublic(w, r, &input) {
			return
		}
		if !validPublicKey(input.ApplicationKeyID) || !validPublicKey(input.InstanceID) {
			publicError(w, 400, "validation_failed", "Application key and instance IDs are required.", nil)
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || len(principal.EnvironmentIDs) > 0 || !auth.HasScope(principal.Scopes, auth.ScopeAdmin) {
			publicError(w, 403, "permission_denied", "An unrestricted Alauda administrator must bind reporters.", nil)
			return
		}
		if input.EvidenceTTLSeconds == 0 {
			input.EvidenceTTLSeconds = 300
		}
		if input.EvidenceTTLSeconds < 60 || input.EvidenceTTLSeconds > 3600 || len(input.TargetServiceIDs) > 128 {
			publicError(w, 400, "validation_failed", "Use 60 to 3600 seconds and at most 128 authorized targets.", nil)
			return
		}
		for _, id := range input.TargetServiceIDs {
			if !validPublicKey(id) {
				publicError(w, 400, "validation_failed", "Targets must be registered service IDs.", nil)
				return
			}
		}
		if err := repo.BindReporter(r.Context(), input.ApplicationKeyID, input.InstanceID, input.TargetServiceIDs, input.EvidenceTTLSeconds); err != nil {
			if errors.Is(err, storage.ErrHealthReporterBinding) {
				publicError(w, 404, "resource_not_found", "The key or instance does not exist.", nil)
				return
			}
			publicStorageError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/health/reports", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		principal, ok := auth.PrincipalFromContext(r.Context())
		if !ok || principal.ApplicationKeyID == "" || !auth.HasScope(principal.Scopes, auth.ScopeHealthReport) {
			publicError(w, 403, "permission_denied", "A bound health reporting application key is required.", nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var input reportedHealthInput
		if !decodePublic(w, r, &input) {
			return
		}
		now := time.Now().UTC()
		if !validPublicKey(input.ReporterService) || !validPublicKey(input.ReporterInstance) || !validPublicKey(input.Environment) ||
			len(input.Checks) < 1 || len(input.Checks) > 32 || input.ObservedAt.Before(now.Add(-2*time.Minute)) || input.ObservedAt.After(now.Add(30*time.Second)) {
			publicError(w, 400, "validation_failed", "Use registered identities, 1 through 32 checks and a recent observation time.", nil)
			return
		}
		seen := map[[2]string]bool{}
		for _, check := range input.Checks {
			id := [2]string{check.TargetService, check.Name}
			validStatus := check.Status == "Healthy" || check.Status == "Degraded" || check.Status == "Unhealthy" || check.Status == "Unknown"
			if seen[id] || !validPublicKey(check.Name) || !validPublicKey(check.TargetService) || !validStatus || !reportReasons[check.ReasonCode] ||
				(check.Status == "Healthy") != (check.ReasonCode == "Success") || check.DurationMS < 0 || check.DurationMS > 300000 {
				publicError(w, 400, "validation_failed", "An observation has an invalid identifier, status, reason or duration.", nil)
				return
			}
			if check.EvidenceLevel != "" && check.EvidenceLevel != "Operational" && (check.EvidenceLevel != "None" || check.Status != "Unknown") ||
				check.TargetInstanceID != "" && !validPublicKey(check.TargetInstanceID) ||
				check.TargetEndpointID != "" && (!validPublicKey(check.TargetEndpointID) || check.TargetInstanceID == "") ||
				(check.TargetInstanceID != "" || check.TargetEndpointID != "") && check.EvidenceLevel == "" {
				publicError(w, 400, "validation_failed", "Contextual observations need a registered target and a supported evidence level.", nil)
				return
			}
			seen[id] = true
		}
		accepted, err := repo.RecordObservations(r.Context(), principal.ApplicationKeyID, input.ReporterService, input.ReporterInstance, input.Environment, input.ObservedAt.UTC(), now, input.Checks)
		if err != nil {
			if errors.Is(err, storage.ErrHealthReportRate) {
				w.Header().Set("Retry-After", "10")
				publicError(w, 429, "health_report_rate_limit", "Wait before sending another health report.", nil)
				return
			}
			if errors.Is(err, storage.ErrHealthReporterBinding) {
				publicError(w, 403, "permission_denied", "The reporter or target is outside the authorized identity and environment.", nil)
				return
			}
			publicStorageError(w, err)
			return
		}
		if accepted > 0 {
			slog.Info("Application health observations accepted", "applicationKeyId", principal.ApplicationKeyID, "environment", input.Environment, "accepted", accepted)
		}
		writeJSON(w, 202, map[string]int{"accepted": accepted, "ignored": len(input.Checks) - accepted})
	})
}

func (a *publicContractAPI) reportedHealth(w http.ResponseWriter, r *http.Request, key string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	ctx := r.Context()
	var envID string
	if scope := r.URL.Query().Get("environment"); scope != "" {
		env, err := a.environments.GetByKey(ctx, scope)
		if err != nil {
			publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
			return
		}
		if !environmentAllowed(r, env.Id) {
			publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
			return
		}
		envID = env.Id
	}
	svc, err := a.services.GetByName(ctx, key)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist in this scope.")
		return
	}
	visible, err := a.services.ServiceVisible(ctx, svc.Id, envID)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	if !visible {
		publicError(w, 404, "service_not_found", "Service does not exist in this scope.", nil)
		return
	}
	items, err := storage.NewHealthRepository(a.db).ReportedObservations(ctx, svc.Id, envID, time.Now().UTC())
	if err != nil {
		publicStorageError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
