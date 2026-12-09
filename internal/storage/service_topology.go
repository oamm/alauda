package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

type TopologyQuery struct {
	EnvironmentID, Namespace, Direction string
	Since                               time.Time
	Depth, MaxDepth, MaxNodes, MaxEdges int
	Expand                              []string
	IncludeExternal                     bool
	IncludeReportedHealth               bool
}

type TopologyNode struct {
	ID            string            `json:"id"`
	ServiceID     string            `json:"serviceId,omitempty"`
	Name          string            `json:"name"`
	DisplayName   string            `json:"displayName,omitempty"`
	Namespace     string            `json:"namespace,omitempty"`
	Type          string            `json:"type"`
	HealthStatus  string            `json:"healthStatus,omitempty"`
	InstanceCount *int              `json:"instanceCount,omitempty"`
	Layer         int               `json:"layer"`
	CanExpand     bool              `json:"canExpand"`
	Category      *CategoryIdentity `json:"category,omitempty"`
}

type TopologyEdge struct {
	ID             string                     `json:"id"`
	Source         string                     `json:"source"`
	Target         string                     `json:"target"`
	Environment    string                     `json:"environment"`
	First          time.Time                  `json:"firstDiscoveredAt"`
	Last           time.Time                  `json:"lastDiscoveredAt"`
	Count          string                     `json:"discoveryCount"`
	Trust          string                     `json:"identityTrust"`
	ReportedHealth *TopologyHealthObservation `json:"reportedHealth,omitempty"`
}

type ServiceTopology struct {
	RootNodeID string         `json:"rootNodeId"`
	Nodes      []TopologyNode `json:"nodes"`
	Edges      []TopologyEdge `json:"edges"`
	Truncated  bool           `json:"-"`
}

type topologyObservation struct {
	sourceID, sourceName, namespace, targetID, environmentID, environment string
	first, last, count                                                    int64
}

func topologyID(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + hex.EncodeToString(sum[:])
}

// ServiceTopology reads a batch per frontier and hydrates only admitted nodes.
func (r *ServiceRepository) ServiceTopology(ctx context.Context, root *v1.Service, q TopologyQuery) (ServiceTopology, error) {
	graph := ServiceTopology{
		RootNodeID: root.Id,
		Nodes:      []TopologyNode{{ID: root.Id, ServiceID: root.Id, Name: root.Name, DisplayName: root.DisplayName, Type: "REGISTERED", Namespace: q.Namespace}},
		Edges:      []TopologyEdge{},
	}
	seen := map[string]int{root.Id: 0}
	edges := map[string]bool{}
	expanded := map[string]bool{}
	expansion := map[string]bool{}
	for _, id := range q.Expand {
		expansion[id] = true
	}
	frontier := []string{root.Id}

	for distance := 1; distance <= q.MaxDepth && len(frontier) > 0; distance++ {
		if distance > q.Depth {
			frontier = slices.DeleteFunc(frontier, func(id string) bool { return !expansion[id] })
			if len(frontier) == 0 {
				break
			}
		}
		batch, clipped, err := r.topologyFrontier(ctx, q, frontier)
		if err != nil {
			return graph, err
		}
		graph.Truncated = graph.Truncated || clipped
		active := map[string]bool{}
		for _, id := range frontier {
			active[id], expanded[id] = true, true
		}
		frontier = nil
		for _, row := range batch {
			source := row.sourceID
			if source == "" {
				partition := row.namespace
				if partition == "" {
					partition = row.environmentID
				}
				source = topologyID("external-", row.sourceName, row.namespace, partition)
			}
			target := row.targetID
			edge := topologyID("relationship-", source, target, row.environmentID)
			if edges[edge] {
				continue
			}
			var next string
			layer := distance
			if active[target] && q.Direction != "outgoing" {
				next, layer = source, -distance
				if graph.Nodes[seen[target]].Layer > 0 {
					layer = distance
				}
			} else if active[source] && q.Direction != "incoming" {
				next = target
				if graph.Nodes[seen[source]].Layer < 0 {
					layer = -distance
				}
			}
			if next == "" {
				continue
			}
			_, exists := seen[next]
			if len(graph.Edges) == q.MaxEdges || (!exists && len(graph.Nodes) == q.MaxNodes) {
				graph.Truncated = true
				continue
			}
			if !exists {
				node := TopologyNode{ID: next, ServiceID: next, Type: "REGISTERED", Layer: layer, Namespace: q.Namespace,
					CanExpand: distance < q.MaxDepth}
				if next == source && row.sourceID == "" {
					node.ServiceID, node.Type, node.Name, node.Namespace, node.CanExpand = "", "EXTERNAL", row.sourceName, row.namespace, false
					if node.Namespace == "" {
						node.Namespace = row.environment
					}
				} else {
					frontier = append(frontier, next)
				}
				seen[next] = len(graph.Nodes)
				graph.Nodes = append(graph.Nodes, node)
			}
			edges[edge] = true
			graph.Edges = append(graph.Edges, TopologyEdge{ID: edge, Source: source, Target: target, Environment: row.environment,
				First: time.UnixMicro(row.first).UTC(), Last: time.UnixMicro(row.last).UTC(), Count: strconv.FormatInt(row.count, 10), Trust: "SELF_REPORTED"})
		}
	}
	for i := range graph.Nodes {
		graph.Nodes[i].CanExpand = graph.Nodes[i].CanExpand && !expanded[graph.Nodes[i].ID] && !graph.Truncated
	}
	if err := r.hydrateTopology(ctx, q.EnvironmentID, &graph); err != nil {
		return graph, err
	}
	if q.IncludeReportedHealth {
		return graph, r.attachTopologyHealth(ctx, &graph, time.Now().UTC())
	}
	return graph, nil
}

func topologyIDs(ids []string) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

func (r *ServiceRepository) topologyFrontier(ctx context.Context, q TopologyQuery, frontier []string) ([]topologyObservation, bool, error) {
	ids, idArgs := topologyIDs(frontier)
	var filters []string
	var filterArgs []any
	if q.Direction != "outgoing" {
		filters = append(filters, "rel.service_id IN "+ids)
		filterArgs = append(filterArgs, idArgs...)
	}
	if q.Direction != "incoming" {
		filters = append(filters, "(consumer.id IS NOT NULL AND rel.consumer_name IN (SELECT name FROM services WHERE id IN "+ids+" AND deleted_at IS NULL))")
		filterArgs = append(filterArgs, idArgs...)
	}
	observations, scopeArgs := relationshipScope(ctx, q.EnvironmentID)
	association, associationArgs := canonicalConsumerAssociation(ctx, q.EnvironmentID)
	args := append(scopeArgs, associationArgs...)
	args = append(args, filterArgs...)
	visible := ""
	if q.EnvironmentID != "" || len(environmentAccess(ctx)) > 0 {
		visible += " AND EXISTS (SELECT 1 FROM service_deployments d WHERE d.service_id=target.id AND d.environment_id=rel.environment_id AND d.deleted_at IS NULL)"
		// An inaccessible registered name must not be exposed as an external consumer.
		visible += " AND (consumer.id IS NOT NULL OR NOT EXISTS (SELECT 1 FROM services hidden WHERE hidden.name=rel.consumer_name AND hidden.deleted_at IS NULL))"
		if allowed := environmentAccess(ctx); len(allowed) > 0 {
			marks, allowedArgs := topologyIDs(allowed)
			visible += " AND NOT EXISTS (SELECT 1 FROM environments hidden_env WHERE hidden_env.key=rel.consumer_namespace AND hidden_env.deleted_at IS NULL AND hidden_env.id NOT IN " + marks + ")"
			args = append(args, allowedArgs...)
		}
	}
	if !q.IncludeExternal {
		visible += " AND consumer.id IS NOT NULL"
	}
	recency := ""
	if !q.Since.IsZero() {
		recency = " HAVING MAX(last_us)>=?"
		args = append(args, q.Since.UnixMicro())
	}
	limit := 2*q.MaxEdges + 1
	args = append(args, limit)
	rows, err := r.db.Query(ctx, `
		WITH observed AS (
		 SELECT COALESCE(consumer.id,'') AS source_id,
			CASE WHEN consumer.id IS NULL THEN rel.consumer_name ELSE '' END AS source_name,
			CASE WHEN consumer.id IS NULL THEN rel.consumer_namespace ELSE '' END AS namespace,
			target.id AS target_id, e.id AS env_id, e.key AS env_key,
			rel.first_discovered_at_us AS first_us, rel.last_discovered_at_us AS last_us, rel.discovery_count
		 FROM discovery_consumer_relationships rel
		 JOIN environments e ON e.id=rel.environment_id AND e.deleted_at IS NULL `+observations+`
		 JOIN services target ON target.id=rel.service_id AND target.deleted_at IS NULL
		 LEFT JOIN services consumer ON consumer.name=rel.consumer_name AND consumer.deleted_at IS NULL AND `+association+`
		 WHERE (`+strings.Join(filters, " OR ")+")"+visible+`
		)
		SELECT source_id, source_name, namespace, target_id, env_id, env_key,
			MIN(first_us), MAX(last_us) AS latest_us, `+sumDiscoveryColumn("discovery_count")+`
		FROM observed GROUP BY source_id,source_name,namespace,target_id,env_id,env_key`+recency+`
		ORDER BY latest_us DESC, source_id, source_name, namespace, target_id, env_id LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var found []topologyObservation
	for rows.Next() {
		var row topologyObservation
		if err := rows.Scan(&row.sourceID, &row.sourceName, &row.namespace, &row.targetID, &row.environmentID, &row.environment, &row.first, &row.last, &row.count); err != nil {
			return nil, false, err
		}
		found = append(found, row)
	}
	return found, len(found) == limit, rows.Err()
}

func (r *ServiceRepository) hydrateTopology(ctx context.Context, environmentID string, graph *ServiceTopology) error {
	var ids []string
	nodes := map[string]*TopologyNode{}
	for i := range graph.Nodes {
		node := &graph.Nodes[i]
		if node.ServiceID != "" {
			ids = append(ids, node.ServiceID)
			nodes[node.ServiceID] = node
		}
	}
	keys, args := topologyIDs(ids)
	scope, scopeArgs := catalogDeployments(ctx, environmentID)
	rows, err := r.db.Query(ctx, `SELECT s.id,s.name,s.display_name,COUNT(DISTINCT i.id),`+categoryIdentityFields+serviceCategoryJoin+
		`LEFT JOIN service_deployments d ON d.service_id=s.id AND `+scope+`
		LEFT JOIN instance_environment_scope m ON m.deployment_id=d.id
        LEFT JOIN service_instances i ON i.id=m.instance_id
		WHERE s.id IN `+keys+" GROUP BY s.id,s.name,s.display_name,c.id", append(scopeArgs, args...)...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, name, display string
		var count int
		identity := new(CategoryIdentity)
		if err := rows.Scan(&id, &name, &display, &count, &identity.ID, &identity.Key, &identity.Name, &identity.IconKey, &identity.ColorKey); err != nil {
			rows.Close()
			return err
		}
		node := nodes[id]
		node.Name, node.DisplayName, node.InstanceCount = name, display, &count
		node.Category = identity
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	health, err := NewHealthRepository(r.db).CurrentHealthForServices(ctx, environmentID, ids)
	if err != nil {
		return err
	}
	for id, node := range nodes {
		node.HealthStatus = health.Services[id]
		if node.HealthStatus == "" {
			node.HealthStatus = "Unknown"
		}
	}
	return nil
}
