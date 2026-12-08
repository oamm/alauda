package storage

import (
	"context"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

type AvailabilityBucket struct {
	From             time.Time `json:"from"`
	To               time.Time `json:"to"`
	HealthySeconds   float64   `json:"healthySeconds"`
	DegradedSeconds  float64   `json:"degradedSeconds"`
	UnhealthySeconds float64   `json:"unhealthySeconds"`
}

type CheckDurationSample struct {
	Timestamp  string `json:"timestamp"`
	DurationMs int32  `json:"durationMs"`
}

type ServiceMonitoringOverview struct {
	Checks        map[string]int        `json:"checks"`
	LastCheckedAt string                `json:"lastCheckedAt,omitempty"`
	DurationCheck string                `json:"durationCheck,omitempty"`
	Durations     []CheckDurationSample `json:"durations,omitempty"`
	Timeline      []AvailabilityBucket  `json:"timeline,omitempty"`
}

func (r *HealthRepository) ServiceMonitoringOverview(ctx context.Context, serviceID, environmentID string) (ServiceMonitoringOverview, error) {
	result := ServiceMonitoringOverview{Checks: map[string]int{}}
	query := `SELECT CASE WHEN NOT hc.enabled THEN 'disabled' ELSE ` + healthResultStatusSQL + ` END AS state, COUNT(*)
		FROM health_checks hc
		JOIN service_instances i ON i.id=hc.instance_id AND i.deleted_at IS NULL
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
		LEFT JOIN health_results hr ON hr.id=(SELECT latest.id FROM health_results latest WHERE latest.health_check_id=hc.id AND COALESCE(NULLIF(json_extract(latest.metadata,'$.registryEnvironmentId'),''),d.environment_id)=d.environment_id ORDER BY julianday(latest.timestamp) DESC,latest.id DESC LIMIT 1)
		WHERE d.service_id=? AND hc.deleted_at IS NULL`
	args := []any{serviceID}
	if environmentID != "" {
		query += " AND d.environment_id=?"
		args = append(args, environmentID)
	}
	query, args = appendEnvironmentAccess(ctx, query, "d.environment_id", args)
	rows, err := r.db.Query(ctx, query+" GROUP BY 1", args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var state string
		var count int
		if err = rows.Scan(&state, &count); err != nil {
			rows.Close()
			return result, err
		}
		result.Checks[state] = count
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	end := time.Now().UTC()
	latest, _, err := r.QueryHealthResults(ctx, HealthResultsQuery{ServiceID: serviceID, EnvironmentID: environmentID, PageSize: 1, AllowedEnvironmentIDs: environmentAccess(ctx)})
	if err != nil || len(latest) == 0 {
		return result, err
	}
	result.LastCheckedAt, result.DurationCheck = latest[0].Timestamp, latest[0].Check
	samples, _, err := r.QueryHealthResults(ctx, HealthResultsQuery{ServiceID: serviceID, EnvironmentID: environmentID, CheckID: latest[0].CheckID, PageSize: 32,
		From: end.Add(-24 * time.Hour).Format(time.RFC3339Nano), Status: "healthy", AllowedEnvironmentIDs: environmentAccess(ctx)})
	if err != nil {
		return result, err
	}
	for i := len(samples) - 1; i >= 0; i-- {
		if samples[i].LatencyMS != nil {
			result.Durations = append(result.Durations, CheckDurationSample{samples[i].Timestamp, *samples[i].LatencyMS})
		}
	}
	spans, err := NewAvailabilityRepository(r.db).observationSpans(ctx, &v1.GetAvailabilityRequest{ServiceId: serviceID, EnvironmentId: environmentID}, end.Add(-48*time.Hour), end)
	if err == nil {
		result.Timeline = timeBuckets(spans, end)
	}
	return result, err
}

func timeBuckets(spans observationIntervals, end time.Time) []AvailabilityBucket {
	start := end.Add(-24 * time.Hour)
	if len(spans.covered) == 0 || !spans.cutoff.IsZero() && !start.After(spans.cutoff.Add(24*time.Hour)) {
		return nil
	}
	const width = 30 * time.Minute
	var buckets []AvailabilityBucket
	var observed time.Duration
	for from := start; from.Before(end); from = from.Add(width) {
		to := from.Add(width)
		covered := unionCoverage(spans.covered, from, to)
		disrupted := unionCoverage(spans.disrupted, from, to)
		failed := unionCoverage(spans.failed, from, to)
		observed += covered
		buckets = append(buckets, AvailabilityBucket{from, to, (covered - disrupted).Seconds(), (disrupted - failed).Seconds(), failed.Seconds()})
	}
	if observed == 0 {
		return nil
	}
	return buckets
}
