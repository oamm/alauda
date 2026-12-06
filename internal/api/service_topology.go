package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

type topologyMetadata struct {
	Depth           int    `json:"depth"`
	DefaultDepth    int    `json:"defaultDepth"`
	MaxDepth        int    `json:"maxDepth"`
	MaxNodes        int    `json:"maxNodes"`
	MaxEdges        int    `json:"maxEdges"`
	NodeCount       int    `json:"nodeCount"`
	EdgeCount       int    `json:"edgeCount"`
	Direction       string `json:"direction"`
	Environment     string `json:"environment,omitempty"`
	ScopeLabel      string `json:"scopeLabel"`
	Truncated       bool   `json:"truncated"`
	TrackingEnabled bool   `json:"trackingEnabled"`
}

func topologyRequest(params url.Values, limits config.ServiceTopologyConfig, now time.Time) (storage.TopologyQuery, error) {
	q := storage.TopologyQuery{Depth: limits.DefaultDepth, MaxDepth: limits.MaxDepth, MaxNodes: limits.DefaultMaxNodes, MaxEdges: limits.MaxEdges,
		Direction: "both", IncludeExternal: true}
	for key, values := range params {
		if len(values) != 1 || values[0] == "" {
			return q, errors.New("Topology query parameters require one nonempty value.")
		}
		value := values[0]
		switch key {
		case "direction":
			if value != "both" && value != "incoming" && value != "outgoing" {
				return q, errors.New("Direction must be both, incoming, or outgoing.")
			}
			q.Direction = value
		case "depth":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > limits.MaxDepth {
				return q, errors.New("Depth exceeds the configured topology range.")
			}
			q.Depth = n
		case "maxNodes":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > limits.MaxNodes {
				return q, errors.New("MaxNodes exceeds the configured topology range.")
			}
			q.MaxNodes = n
		case "includeExternal":
			if value != "true" && value != "false" {
				return q, errors.New("IncludeExternal must be true or false.")
			}
			q.IncludeExternal = value == "true"
		case "lastObservedWithin":
			periods := map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}
			period, ok := periods[value]
			if !ok {
				return q, errors.New("LastObservedWithin must be 24h, 7d, or 30d.")
			}
			q.Since = now.Add(-period)
		case "environment":
			if !validPublicKey(value) {
				return q, errors.New("Environment key is invalid.")
			}
			q.Namespace = value
		case "expand":
			q.Expand = strings.Split(value, ",")
			if len(q.Expand) > 50 {
				return q, errors.New("Use up to 50 service IDs for expansion.")
			}
			for _, id := range q.Expand {
				if len(id) > 36 || !validPublicKey(id) {
					return q, errors.New("Expansion service ID is invalid.")
				}
			}
		default:
			return q, errors.New("Unknown topology query parameter.")
		}
	}
	return q, nil
}

func (a *publicContractAPI) serviceTopology(w http.ResponseWriter, r *http.Request, serviceKey string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		publicError(w, 400, "validation_failed", "Invalid topology query.", nil)
		return
	}
	q, err := topologyRequest(params, a.topologyLimits, time.Now().UTC())
	if err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	ctx := r.Context()
	if principal, ok := auth.PrincipalFromContext(ctx); ok {
		q.IncludeReportedHealth = auth.HasScope(principal.Scopes, auth.ScopeHealthRead)
	}
	label := "All environments"
	if principal, ok := auth.PrincipalFromContext(ctx); ok && len(principal.EnvironmentIDs) > 0 {
		label = "Authorized environments"
	}
	if q.Namespace != "" {
		env, err := a.environments.GetByKey(ctx, q.Namespace)
		if err != nil {
			publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
			return
		}
		if !environmentAllowed(r, env.Id) {
			publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
			return
		}
		q.EnvironmentID, label = env.Id, env.Name
	}
	root, err := a.services.GetByName(ctx, serviceKey)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist in the visible scope.")
		return
	}
	visible, err := a.services.ServiceVisible(ctx, root.Id, q.EnvironmentID)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	if !visible {
		publicError(w, 404, "service_not_found", "Service does not exist in the visible scope.", nil)
		return
	}
	graph, err := a.services.ServiceTopology(ctx, root, q)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	writeJSON(w, 200, struct {
		storage.ServiceTopology
		Metadata topologyMetadata `json:"metadata"`
	}{graph, topologyMetadata{
		Depth: q.Depth, DefaultDepth: a.topologyLimits.DefaultDepth, MaxDepth: q.MaxDepth, MaxNodes: q.MaxNodes, MaxEdges: q.MaxEdges,
		NodeCount: len(graph.Nodes), EdgeCount: len(graph.Edges), Direction: q.Direction, Environment: q.Namespace, ScopeLabel: label,
		Truncated: graph.Truncated, TrackingEnabled: a.insights.Enabled && a.insights.ConsumerTracking.Enabled,
	}})
}
