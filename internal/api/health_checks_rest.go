package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func registerHealthChecksREST(mux *http.ServeMux, repo *storage.HealthRepository) {
	mux.HandleFunc("/api/v1/health/checks", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		v := r.URL.Query()
		q := storage.HealthChecksQuery{Search: strings.TrimSpace(v.Get("search")), ServiceID: v.Get("serviceId"), EnvironmentID: v.Get("environmentId"), InstanceID: v.Get("instanceId"), EndpointID: v.Get("endpointId"), LatestStatus: v.Get("latestStatus"), TargetSource: v.Get("targetSource"), Page: 1, PageSize: 25}
		q.CheckID, q.Type, q.ExecutionSource, q.MonitorStatus = v.Get("checkId"), v.Get("type"), v.Get("executionSource"), v.Get("monitorStatus")
		if raw := v.Get("summary"); raw != "" {
			value, err := strconv.ParseBool(raw)
			if err != nil {
				writeAPIError(w, 400, "Invalid summary")
				return
			}
			q.Summarize = value
		}
		switch q.LatestStatus {
		case "", "healthy", "degraded", "unhealthy", "unknown":
		default:
			writeAPIError(w, 400, "Invalid latest status")
			return
		}
		if q.TargetSource != "" && q.TargetSource != "direct" && q.TargetSource != "registered" {
			writeAPIError(w, 400, "Invalid target source")
			return
		}
		if q.Type != "" && v1.HealthCheckType_value[q.Type] == 0 {
			writeAPIError(w, 400, "Invalid check type")
			return
		}
		switch q.MonitorStatus {
		case "", "healthy", "degraded", "unhealthy", "unknown", "pending", "disabled":
		default:
			writeAPIError(w, 400, "Invalid monitor status")
			return
		}
		if q.ExecutionSource != "" && q.ExecutionSource != "Core" && q.ExecutionSource != "Agent" {
			writeAPIError(w, 400, "Invalid execution source")
			return
		}
		if len(q.Search) > 256 {
			writeAPIError(w, 400, "Search is limited to 256 bytes")
			return
		}
		if raw := v.Get("page"); raw != "" {
			page, err := strconv.Atoi(raw)
			if err != nil || page < 1 {
				writeAPIError(w, 400, "Invalid page")
				return
			}
			q.Page = page
		}
		if raw := v.Get("pageSize"); raw != "" {
			size, err := strconv.Atoi(raw)
			if err != nil || (size != 25 && size != 50 && size != 100) {
				writeAPIError(w, 400, "Invalid pageSize")
				return
			}
			q.PageSize = size
		}
		if raw, ok := v["enabled"]; ok && len(raw) > 0 {
			value, err := strconv.ParseBool(raw[0])
			if err != nil {
				writeAPIError(w, 400, "Invalid enabled")
				return
			}
			q.Enabled = &value
		}
		if principal, ok := auth.PrincipalFromContext(r.Context()); ok {
			q.AllowedEnvironmentIDs = principal.EnvironmentIDs
		}
		result, err := repo.QueryHealthChecks(r.Context(), q)
		if err != nil {
			writeAPIError(w, 500, "Unable to query health checks")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
}
