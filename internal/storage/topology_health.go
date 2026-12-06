package storage

import (
	"context"
	"strings"
	"time"
)

type TopologyHealthObservation struct {
	EvidenceSource   string    `json:"evidenceSource"`
	TargetInstanceID string    `json:"targetInstanceId,omitempty"`
	TargetEndpointID string    `json:"targetEndpointId,omitempty"`
	Status           string    `json:"status"`
	Check            string    `json:"check"`
	ReporterInstance string    `json:"reporterInstance"`
	ObservedAt       time.Time `json:"observedAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	DurationMS       int       `json:"durationMs"`
	Conflicting      bool      `json:"conflicting"`
}

// attachTopologyHealth annotates admitted edges only. Reports never create edges.
func (r *ServiceRepository) attachTopologyHealth(ctx context.Context, graph *ServiceTopology, now time.Time) error {
	registered := make(map[string]bool, len(graph.Nodes))
	for _, node := range graph.Nodes {
		registered[node.ID] = node.Type == "REGISTERED"
	}
	values := make([]string, 0, len(graph.Edges))
	args := make([]any, 0, len(graph.Edges)*4+1)
	for i, edge := range graph.Edges {
		if registered[edge.Source] && registered[edge.Target] {
			values = append(values, "(CAST(? AS INTEGER),CAST(? AS TEXT),CAST(? AS TEXT),CAST(? AS TEXT))")
			args = append(args, i, edge.Source, edge.Target, edge.Environment)
		}
	}
	if len(values) == 0 {
		return nil
	}
	args = append(args, now.UnixMicro())
	query := `WITH edges(idx,source,target,environment) AS (VALUES ` + strings.Join(values, ",") + `),
		observations AS (
			SELECT e.idx,h.status,h.check_name,i.name,h.observed_at_us,h.expires_at_us,h.duration_ms,h.target_instance_id,h.target_endpoint_id,
			 ROW_NUMBER() OVER (PARTITION BY e.idx ORDER BY h.observed_at_us DESC,h.check_name,i.id,h.application_key_id) AS rank,
			 MIN(h.status) OVER (PARTITION BY e.idx,h.check_name,h.target_instance_id,h.target_endpoint_id) AS minimum,
			 MAX(h.status) OVER (PARTITION BY e.idx,h.check_name,h.target_instance_id,h.target_endpoint_id) AS maximum
			FROM edges e JOIN reported_health h ON h.target_service_id=e.target
			JOIN application_keys k ON k.id=h.application_key_id AND k.enabled=TRUE
			JOIN environments env ON env.id=h.environment_id AND env.key=e.environment AND env.enabled=TRUE AND env.deleted_at IS NULL
			JOIN service_instances i ON i.id=h.reporter_instance_id AND i.deleted_at IS NULL AND i.enabled=TRUE
			JOIN service_deployments d ON d.id=i.deployment_id AND d.service_id=e.source AND d.environment_id=env.id AND d.deleted_at IS NULL
			WHERE h.expires_at_us>?
		)
		SELECT idx,status,check_name,name,observed_at_us,expires_at_us,duration_ms,target_instance_id,target_endpoint_id,minimum<>maximum FROM observations WHERE rank=1`
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var idx int
		var observed, expires int64
		result := new(TopologyHealthObservation)
		if err := rows.Scan(&idx, &result.Status, &result.Check, &result.ReporterInstance, &observed, &expires, &result.DurationMS, &result.TargetInstanceID, &result.TargetEndpointID, &result.Conflicting); err != nil {
			return err
		}
		result.ObservedAt, result.ExpiresAt = time.UnixMicro(observed).UTC(), time.UnixMicro(expires).UTC()
		result.EvidenceSource = "Application"
		graph.Edges[idx].ReportedHealth = result
	}
	return rows.Err()
}
