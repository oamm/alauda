package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
)

type consumerInsightsDTO struct {
	TrackingEnabled                      bool   `json:"trackingEnabled"`
	KnownConsumerCount                   int    `json:"knownConsumerCount"`
	IdentifiedDiscoveryCount             string `json:"identifiedDiscoveryCount"`
	UnidentifiedDiscoveryCount           string `json:"unidentifiedDiscoveryCount"`
	UnattributedDiscoveryCount           string `json:"unattributedDiscoveryCount"`
	HistoricalUnclassifiedDiscoveryCount string `json:"historicalUnclassifiedDiscoveryCount"`
}

func consumerInsights(opts insightsOptions, s storage.ConsumerSummary) *consumerInsightsDTO {
	return &consumerInsightsDTO{
		TrackingEnabled: opts.Enabled && opts.ConsumerTracking.Enabled, KnownConsumerCount: s.Known,
		IdentifiedDiscoveryCount:             strconv.FormatInt(s.Identified, 10),
		UnidentifiedDiscoveryCount:           strconv.FormatInt(s.Unidentified, 10),
		UnattributedDiscoveryCount:           strconv.FormatInt(s.Unattributed, 10),
		HistoricalUnclassifiedDiscoveryCount: strconv.FormatInt(s.Historical, 10),
	}
}

func (a *publicContractAPI) relationships(w http.ResponseWriter, r *http.Request, serviceKey string, outgoing bool) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	params := r.URL.Query()
	var environmentID string
	if key := params.Get("environment"); key != "" {
		env, err := a.environments.GetByKey(r.Context(), key)
		if err != nil {
			publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
			return
		}
		if !environmentAllowed(r, env.Id) {
			publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
			return
		}
		environmentID = env.Id
	}
	service, err := a.services.GetByName(r.Context(), serviceKey)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist.")
		return
	}
	visible, err := a.services.ServiceVisible(r.Context(), service.Id, environmentID)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	if !visible {
		publicError(w, 404, "service_not_found", "Service does not exist in the visible scope.", nil)
		return
	}
	size, page := 10, 1
	for key, dest := range map[string]*int{"page": &page, "pageSize": &size} {
		if value := params.Get(key); value != "" {
			*dest, err = strconv.Atoi(value)
			if err != nil {
				publicError(w, 400, "validation_failed", "Invalid pagination.", nil)
				return
			}
		}
	}
	if page < 1 || page > 100000 || size < 1 || size > 100 {
		publicError(w, 400, "validation_failed", "Use a positive page up to 100000 and pageSize from 1 through 100.", nil)
		return
	}
	var totals storage.ConsumerRelationshipTotals
	q := storage.ConsumerRelationshipQuery{ServiceID: service.Id, EnvironmentID: environmentID,
		Outgoing: outgoing, Search: strings.TrimSpace(params.Get("search")), Sort: params.Get("sort"),
		Kind: params.Get("consumerType"), PageSize: size, Offset: (page - 1) * size, Totals: &totals}
	for _, bound := range []struct {
		key string
		dst *time.Time
	}{{"observedFrom", &q.ObservedFrom}, {"observedTo", &q.ObservedTo}} {
		if value := params.Get(bound.key); value != "" {
			*bound.dst, err = time.Parse(time.RFC3339Nano, value)
			if err != nil {
				publicError(w, 400, "validation_failed", "Observation bounds must use RFC3339.", nil)
				return
			}
		}
	}
	if !q.ObservedFrom.IsZero() && !q.ObservedTo.IsZero() && q.ObservedFrom.After(q.ObservedTo) {
		publicError(w, 400, "validation_failed", "observedFrom must not be after observedTo.", nil)
		return
	}
	if err := storage.ValidateConsumerRelationshipQuery(q); err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	items, total, err := a.services.ConsumerRelationships(r.Context(), q)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	summary, err := a.services.ConsumerSummary(r.Context(), service.Id, environmentID)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	res := make([]map[string]any, 0, len(items))
	for _, item := range items {
		relationship := map[string]any{
			"firstDiscoveredAt": item.First, "lastDiscoveredAt": item.Last,
			"discoveryCount": strconv.FormatInt(item.Count, 10), "identityTrust": "SELF_REPORTED",
		}
		if outgoing {
			relationship["serviceId"] = item.ServiceID
			relationship["serviceName"] = item.Name
			relationship["displayName"] = item.DisplayName
		} else {
			relationship["consumerName"] = item.Name
			relationship["consumerNamespace"] = item.Namespace
			relationship["consumerType"] = "EXTERNAL"
			if item.ServiceID != "" {
				relationship["consumerType"] = "REGISTERED"
				relationship["registeredServiceId"] = item.ServiceID
				relationship["displayName"] = item.DisplayName
			}
		}
		if item.Category != nil {
			relationship["category"] = item.Category
		}
		res = append(res, relationship)
	}
	insight := insightsJSON(a.insights, summary.Activity, time.Now().UTC())
	insight.ConsumerInsights = consumerInsights(a.insights, summary)
	writeJSON(w, 200, map[string]any{
		"items": res, "pagination": map[string]int{"page": page, "pageSize": size, "total": total},
		"discoveryInsights": insight,
		"totals":            totals,
	})
}

func consumerInsightsProto(opts insightsOptions, s storage.ConsumerSummary) *v1.ConsumerInsights {
	return &v1.ConsumerInsights{
		TrackingEnabled:    opts.Enabled && opts.ConsumerTracking.Enabled,
		KnownConsumerCount: int64(s.Known), IdentifiedDiscoveryCount: s.Identified,
		UnidentifiedDiscoveryCount: s.Unidentified, UnattributedDiscoveryCount: s.Unattributed,
		HistoricalUnclassifiedDiscoveryCount: s.Historical,
	}
}
