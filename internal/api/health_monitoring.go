package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

type healthPreviewInput struct {
	InstanceID      string            `json:"instanceId"`
	EndpointID      string            `json:"endpointId,omitempty"`
	Type            string            `json:"type"`
	TimeoutSeconds  int32             `json:"timeoutSeconds"`
	IntervalSeconds int32             `json:"intervalSeconds,omitempty"`
	ExecutionSource string            `json:"executionSource,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

func registerHealthMonitoring(mux *http.ServeMux, db *storage.Database, executor *health.Executor) {
	repo := storage.NewHealthRepository(db)
	mux.HandleFunc("/api/v1/health/providers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, 200, map[string]any{"providers": health.Definitions()})
	})
	mux.HandleFunc("/api/v1/health/test/run", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var input healthPreviewInput
		if !decodePublic(w, r, &input) {
			return
		}
		fields := map[string][]string{}
		if input.InstanceID == "" {
			fields["instanceId"] = []string{"Select a registered instance."}
		}
		if input.TimeoutSeconds < 1 || input.TimeoutSeconds > 300 {
			fields["timeoutSeconds"] = []string{"Use 1 to 300 seconds."}
		}
		if input.IntervalSeconds < 0 {
			fields["intervalSeconds"] = []string{"Use a positive interval."}
		}
		if input.ExecutionSource != "" && input.ExecutionSource != "Core" && input.ExecutionSource != "Agent" {
			fields["executionSource"] = []string{"Select Core or Agent."}
		}
		if len(fields) > 0 {
			publicError(w, 400, "validation_failed", "Review the health check configuration.", fields)
			return
		}
		typ := v1.HealthCheckType(v1.HealthCheckType_value[input.Type])
		if typ == v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED {
			typ = health.ParseProviderType(strings.ToLower(input.Type))
		}
		if err := health.ValidateConfiguration(typ, input.Metadata); err != nil {
			var field *health.ConfigurationError
			if errors.As(err, &field) {
				fields[field.Field] = []string{field.Message}
			}
			publicError(w, 400, "validation_failed", err.Error(), fields)
			return
		}
		target, serviceID, err := repo.PreviewHealthTarget(r.Context(), input.InstanceID, input.EndpointID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				field := "instanceId"
				if input.EndpointID != "" {
					field = "endpointId"
				}
				publicError(w, 404, "target_not_found", "The registered target is unavailable.", map[string][]string{field: {"Choose a registered target available in this scope."}})
				return
			}
			publicLookupError(w, err, "target_not_found", "The registered target is unavailable.")
			return
		}
		target.Check.Type, target.Check.Metadata, target.Check.TimeoutSeconds = typ, input.Metadata, input.TimeoutSeconds
		target.Check.IntervalSeconds = input.IntervalSeconds
		result := executor.Execute(r.Context(), health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: serviceID, Source: input.ExecutionSource})
		writeJSON(w, 200, map[string]any{
			"status": result.Metadata["status"], "reasonCode": result.Metadata["reasonCode"], "message": result.ErrorMessage,
			"executionSource": result.Metadata["executionSource"], "verificationLevel": result.Metadata["verificationLevel"], "durationMs": result.LatencyMs,
			"checkedAt":   result.Timestamp.AsTime().UTC(),
			"diagnostics": health.ResultDiagnostic(result),
		})
	})
}
