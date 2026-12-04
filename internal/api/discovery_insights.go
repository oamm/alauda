package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type insightsOptions = config.DiscoveryInsightsConfig

type discoveryInsightsDTO struct {
	TrackingEnabled  bool                 `json:"trackingEnabled"`
	LastDiscoveredAt *time.Time           `json:"lastDiscoveredAt"`
	DiscoveryCount   string               `json:"discoveryCount"`
	ActivityStatus   *string              `json:"activityStatus"`
	ConsumerInsights *consumerInsightsDTO `json:"consumerInsights,omitempty"`
}

func insightsDescription(opts insightsOptions, activity discovery.Activity, now time.Time) discovery.Insights {
	return discovery.Describe(activity, now, opts.Enabled, opts.RecentlyDiscoveredThreshold, opts.InactiveThreshold)
}

func insightsJSON(opts insightsOptions, activity discovery.Activity, now time.Time) discoveryInsightsDTO {
	insight := insightsDescription(opts, activity, now)
	result := discoveryInsightsDTO{TrackingEnabled: insight.TrackingEnabled, DiscoveryCount: strconv.FormatInt(activity.Count, 10)}
	if !activity.Last.IsZero() {
		at := activity.Last.UTC()
		result.LastDiscoveredAt = &at
	}
	if insight.Status != "" {
		result.ActivityStatus = &insight.Status
	}
	return result
}

func insightsProto(opts insightsOptions, activity discovery.Activity, now time.Time) *v1.DiscoveryInsights {
	insight := insightsDescription(opts, activity, now)
	result := &v1.DiscoveryInsights{TrackingEnabled: insight.TrackingEnabled, DiscoveryCount: activity.Count, ActivityStatus: insight.Status}
	if !activity.Last.IsZero() {
		result.LastDiscoveredAt = timestamppb.New(activity.Last)
	}
	return result
}

func catalogQuery(opts insightsOptions, now time.Time, size int, offset int, environmentID, activity, order string) (storage.ServiceCatalogQuery, error) {
	q := storage.ServiceCatalogQuery{
		EnvironmentID: environmentID, PageSize: size, Offset: offset,
		Activity: activity, Sort: order, TrackingEnabled: opts.Enabled,
		RecentCutoff: now.Add(-opts.RecentlyDiscoveredThreshold), InactiveCutoff: now.Add(-opts.InactiveThreshold),
	}
	switch activity {
	case "", discovery.Recent, discovery.Idle, discovery.Inactive, discovery.Never:
	default:
		return q, errors.New("discoveryActivity must be RECENT, IDLE, INACTIVE or NEVER_DISCOVERED")
	}
	if order != "" && !slices.Contains(storage.ServiceCatalogSorts, order) {
		return q, errors.New("unsupported service sort")
	}
	return q, nil
}

func readServiceCatalog(w http.ResponseWriter, r *http.Request, db *storage.Database, opts insightsOptions, environmentID string, nested bool) {
	size, offset, ok := publicPage(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	values := r.URL.Query()
	q, err := catalogQuery(opts, now, size, offset, environmentID, values.Get("discoveryActivity"), values.Get("sort"))
	if err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	q.Search, q.Tag = strings.TrimSpace(values.Get("search")), strings.TrimSpace(values.Get("tag"))
	q.Health = strings.ToLower(values.Get("health"))
	switch q.Health {
	case "", "healthy", "degraded", "unhealthy", "unknown":
	default:
		publicError(w, 400, "validation_failed", "Unsupported health filter.", nil)
		return
	}
	if ids := values.Get("ids"); ids != "" {
		q.IDs = strings.Split(ids, ",")
		if len(q.IDs) > 200 {
			publicError(w, 400, "validation_failed", "Use at most 200 service IDs.", nil)
			return
		}
		for _, id := range q.IDs {
			if !validPublicKey(id) {
				publicError(w, 400, "validation_failed", "Invalid service ID.", nil)
				return
			}
		}
	}
	health := storage.NewHealthRepository(db)
	var snapshot storage.HealthStatusSnapshot
	if q.Health != "" || q.Sort == "health" {
		snapshot, err = health.CurrentHealth(r.Context(), environmentID)
		if err != nil {
			publicStorageError(w, err)
			return
		}
		q.HealthStates = snapshot.Services
	}
	items, next, total, err := storage.NewServiceRepository(db).QueryCatalog(r.Context(), q)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	if q.HealthStates == nil && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.Service.Id)
		}
		snapshot, err = health.CurrentHealthForServices(r.Context(), environmentID, ids)
		if err != nil {
			publicStorageError(w, err)
			return
		}
	}
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		data := publicServiceData(item.Service)
		data["healthStatus"] = healthOrUnknown(snapshot.Services[item.Service.Id])
		data["discoveryInsights"] = insightsJSON(opts, item.Activity, now)
		result = append(result, data)
	}
	response := map[string]any{"services": result, "nextPageToken": next, "totalSize": total}
	if nested {
		response["pagination"] = map[string]any{"nextPageToken": next, "totalSize": total}
	}
	writeJSON(w, 200, response)
}
