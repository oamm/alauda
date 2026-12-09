package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func registerHealthResultsREST(mux *http.ServeMux, repo *storage.HealthRepository) {
	mux.HandleFunc("/api/v1/health/results", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		v := r.URL.Query()
		q := storage.HealthResultsQuery{From: v.Get("from"), To: v.Get("to"), Search: v.Get("search"), ServiceID: v.Get("serviceId"), EnvironmentID: v.Get("environmentId"), InstanceID: v.Get("instanceId"), EndpointID: v.Get("endpointId"), CheckID: v.Get("checkId"), Type: v.Get("type"), Status: v.Get("status"), Outcome: v.Get("outcome"), PageSize: 25}
		q.ExecutionSource = v.Get("executionSource")
		if raw := v.Get("evidenceChecks"); raw != "" {
			q.EvidenceChecks = strings.Split(raw, ",")
			if len(q.EvidenceChecks) > 250 || q.From == "" || q.To == "" || q.EnvironmentID == "" {
				writeAPIError(w, 400, "Evidence requires a check list, environment and interval")
				return
			}
			for _, id := range q.EvidenceChecks {
				if !statusFilterID.MatchString(id) {
					writeAPIError(w, 400, "Invalid evidence check ID")
					return
				}
			}
		}
		if q.ExecutionSource != "" && q.ExecutionSource != "Core" && q.ExecutionSource != "Agent" {
			writeAPIError(w, 400, "Invalid execution source")
			return
		}
		var from, to time.Time
		for _, bound := range []struct {
			raw    string
			target *time.Time
		}{{q.From, &from}, {q.To, &to}} {
			if bound.raw != "" {
				value, err := time.Parse(time.RFC3339Nano, bound.raw)
				if err != nil {
					writeAPIError(w, 400, "Dates must use RFC3339 format")
					return
				}
				*bound.target = value
			}
		}
		if !from.IsZero() && !to.IsZero() && from.After(to) {
			writeAPIError(w, 400, "From must not be after To")
			return
		}
		for _, field := range []struct {
			name     string
			target   *int
			min, max int
		}{{"port", &q.Port, 1, 65535}, {"pageSize", &q.PageSize, 1, 100}, {"pageToken", &q.Offset, 0, 2147483647}} {
			if raw := v.Get(field.name); raw != "" {
				value, err := strconv.Atoi(raw)
				if err != nil || value < field.min || value > field.max {
					writeAPIError(w, 400, "Invalid "+field.name)
					return
				}
				*field.target = value
			}
		}
		switch q.Outcome {
		case "", "Passed", "Failed", "Unknown", "Blocked", "NotExecuted":
		default:
			writeAPIError(w, 400, "Invalid check outcome")
			return
		}
		if q.Status != "" && q.Status != "healthy" && q.Status != "unhealthy" && q.Status != "unknown" && q.Status != "degraded" {
			writeAPIError(w, 400, "Invalid result status")
			return
		}
		if value, exists := registryv1.HealthCheckType_value[q.Type]; q.Type != "" && (!exists || value == 0) {
			writeAPIError(w, 400, "Invalid check type")
			return
		}
		if sort := v.Get("sort"); sort != "" && sort != "newest" && sort != "oldest" {
			writeAPIError(w, 400, "Invalid sort order")
			return
		}
		q.Oldest = v.Get("sort") == "oldest"
		if principal, ok := auth.PrincipalFromContext(r.Context()); ok {
			q.AllowedEnvironmentIDs = principal.EnvironmentIDs
		}
		items, next, counts, err := repo.HealthResultsWithSummary(r.Context(), q)
		if err != nil {
			writeAPIError(w, 500, "Failed to query health results")
			return
		}
		for i := range items {
			sanitizeHealthMetadata(r.Context(), items[i].Metadata)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(healthResultsResponse{items, next, healthResultsSummary{counts, counts.Total()}})
	})
}

type healthResultsSummary struct {
	storage.OutcomeCounts
	Total int `json:"total"`
}

type healthResultsResponse struct {
	Results       []storage.HealthResultRecord `json:"results"`
	NextPageToken string                       `json:"nextPageToken"`
	Summary       healthResultsSummary         `json:"summary"`
}

func registerServiceMonitoringOverview(mux *http.ServeMux, services *storage.ServiceRepository, repo *storage.HealthRepository) {
	mux.HandleFunc("GET /api/v1/health/service-overview", func(w http.ResponseWriter, r *http.Request) {
		serviceID, environmentID := r.URL.Query().Get("serviceId"), r.URL.Query().Get("environmentId")
		if serviceID == "" {
			publicError(w, 400, "validation_failed", "A service ID is required.", nil)
			return
		}
		if _, err := services.Get(r.Context(), serviceID); err != nil {
			publicLookupError(w, err, "service_not_found", "Service does not exist in the visible scope.")
			return
		}
		visible, err := services.ServiceVisible(r.Context(), serviceID, environmentID)
		if err != nil {
			publicStorageError(w, err)
			return
		}
		if !visible {
			publicError(w, 404, "service_not_found", "Service does not exist in the visible scope.", nil)
			return
		}
		result, err := repo.ServiceMonitoringOverview(r.Context(), serviceID, environmentID)
		if err != nil {
			publicStorageError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
}
