package api

import (
	"net/http"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

type healthPreviewInput struct {
	InstanceID     string            `json:"instanceId"`
	EndpointID     string            `json:"endpointId,omitempty"`
	Type           string            `json:"type"`
	TimeoutSeconds int32             `json:"timeoutSeconds"`
	Metadata       map[string]string `json:"metadata,omitempty"`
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
		if input.InstanceID == "" || input.TimeoutSeconds < 1 || input.TimeoutSeconds > 300 {
			publicError(w, 400, "validation_failed", "An instance and timeout from 1 to 300 seconds are required.", nil)
			return
		}
		typ := v1.HealthCheckType(v1.HealthCheckType_value[input.Type])
		if typ == v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED {
			typ = health.ParseProviderType(strings.ToLower(input.Type))
		}
		if err := health.ValidateConfiguration(typ, input.Metadata); err != nil {
			publicError(w, 400, "validation_failed", err.Error(), nil)
			return
		}
		target, serviceID, err := repo.PreviewHealthTarget(r.Context(), input.InstanceID, input.EndpointID)
		if err != nil {
			publicLookupError(w, err, "target_not_found", "The registered target is unavailable.")
			return
		}
		target.Check.Type, target.Check.Metadata, target.Check.TimeoutSeconds = typ, input.Metadata, input.TimeoutSeconds
		result := executor.Execute(r.Context(), health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: serviceID})
		writeJSON(w, 200, map[string]any{
			"status": result.Metadata["status"], "reasonCode": result.Metadata["reasonCode"], "message": result.ErrorMessage,
			"executionSource": result.Metadata["executionSource"], "verificationLevel": result.Metadata["verificationLevel"], "durationMs": result.LatencyMs,
			"checkedAt": result.Timestamp.AsTime().UTC(),
		})
	})
}
