package storage

import (
	"context"
	"slices"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func (r *AvailabilityRepository) addObservationCoverage(ctx context.Context, req *v1.GetAvailabilityRequest, end time.Time, summaries ...*v1.AvailabilitySummary) error {
	spans, err := r.observationSpans(ctx, req, end.Add(-31*24*time.Hour), end)
	if err != nil {
		return err
	}
	for _, summary := range summaries {
		start := summary.WindowStart.AsTime()
		if !spans.cutoff.IsZero() && !start.After(spans.cutoff.Add(24*time.Hour)) {
			continue
		}
		total := unionCoverage(spans.covered, start, end)
		coverage := float64(total) / float64(end.Sub(start)) * 100
		summary.MonitoringCoveragePercent = &coverage
		if total > 0 {
			available := float64(total-unionCoverage(spans.disrupted, start, end)) / float64(total) * 100
			summary.ObservedAvailabilityPercent = &available
		}
	}
	return nil
}

type observationIntervals struct {
	covered, disrupted, failed []availabilityInterval
	cutoff                     time.Time
}

func (r *AvailabilityRepository) observationSpans(ctx context.Context, req *v1.GetAvailabilityRequest, from, end time.Time) (observationIntervals, error) {
	const maxSamples = 10000
	query := `SELECT hr.health_check_id,hr.timestamp,` + availabilityEvidenceSQL + `,
		COALESCE(json_extract(hc.metadata,'$.impact'),''),` + cadenceEvidenceSQL + `
		FROM health_results hr
		JOIN health_checks hc ON hc.id=hr.health_check_id
		LEFT JOIN service_instances i ON i.id=hr.instance_id
		LEFT JOIN service_deployments d ON d.id=i.deployment_id
		WHERE julianday(hr.timestamp)>=julianday(?) AND julianday(hr.timestamp)<=julianday(?) AND ` + evidenceTimeSQL("hr.timestamp") + ` < ?
		AND ` + statusMeasurementSQL("hc.measurement_started_at") + ` AND ` + completedEvidenceSQL
	args := []any{from.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), evidenceTimeKey(end)}
	environment := "COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),d.environment_id)"
	if req.GetHealthCheckId() != "" {
		query += " AND hr.health_check_id=? AND COALESCE(hr.instance_id,'')=COALESCE(hc.instance_id,'') AND " + environment + "=COALESCE(hc.direct_environment_id,hc.execution_environment_id)"
		args = append(args, req.GetHealthCheckId())
	} else {
		query += " AND hr.instance_id IS NOT NULL AND " + environment + "=hc.execution_environment_id"
	}
	for _, filter := range []struct{ column, value string }{
		{environment, req.GetEnvironmentId()}, {"d.service_id", req.GetServiceId()},
		{"(SELECT dep.id FROM service_deployments dep WHERE dep.service_id=d.service_id AND dep.environment_id=" + environment + ")", req.GetDeploymentId()}, {"i.id", req.GetInstanceId()},
	} {
		if filter.value != "" {
			query += " AND " + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	query, args = appendEnvironmentAccess(ctx, query, environment, args)
	rows, err := r.db.Query(ctx, query+" ORDER BY julianday(hr.timestamp) DESC,hr.id DESC LIMIT ?", append(args, maxSamples+1)...)
	var spans observationIntervals
	if err != nil {
		return spans, err
	}
	defer rows.Close()
	next := map[string]time.Time{}
	var read int
	for rows.Next() {
		var check, raw, status, impact string
		var intervalSeconds int
		if err := rows.Scan(&check, &raw, &status, &impact, &intervalSeconds); err != nil {
			return spans, err
		}
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			continue
		}
		read++
		if read > maxSamples {
			spans.cutoff = at
			break
		}
		limit := at.Add(time.Duration(intervalSeconds) * time.Second)
		if following, ok := next[check]; ok && following.Before(limit) {
			limit = following
		}
		next[check] = at
		if impact == "informational" || intervalSeconds <= 0 || time.Duration(intervalSeconds)*time.Second > maxEvidenceCadence || !limit.After(at) {
			continue
		}
		if status == StatusUnknown {
			continue
		}
		span := availabilityInterval{start: at, end: limit}
		spans.covered = append(spans.covered, span)
		if status != StatusOperational {
			spans.disrupted = append(spans.disrupted, span)
			if status == StatusUnavailable && impact != "warning" {
				spans.failed = append(spans.failed, span)
			}
		}
	}
	return spans, rows.Err()
}

func unionCoverage(spans []availabilityInterval, start, end time.Time) time.Duration {
	intervals := make([]availabilityInterval, 0, min(64, len(spans)))
	for _, span := range spans {
		if span.start.Before(start) {
			span.start = start
		}
		if span.end.After(end) {
			span.end = end
		}
		if span.end.After(span.start) {
			intervals = append(intervals, span)
		}
	}
	slices.SortFunc(intervals, func(a, b availabilityInterval) int { return a.start.Compare(b.start) })
	var duration time.Duration
	for _, span := range intervals {
		if span.start.Before(start) {
			span.start = start
		}
		if span.end.After(span.start) {
			duration += span.end.Sub(span.start)
			start = span.end
		}
	}
	return duration
}
