package storage

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func (r *AvailabilityRepository) addObservationCoverage(ctx context.Context, req *v1.GetAvailabilityRequest, end time.Time, summaries ...*v1.AvailabilitySummary) error {
	const maxSamples = 10000
	query := `SELECT hr.health_check_id,hr.timestamp,hr.success,hr.metadata,hc.metadata,hc.interval_seconds
		FROM health_results hr
		JOIN health_checks hc ON hc.id=hr.health_check_id
		JOIN service_instances i ON i.id=hr.instance_id
		JOIN service_deployments d ON d.id=i.deployment_id
		WHERE julianday(hr.timestamp)>=julianday(?) AND julianday(hr.timestamp)<=julianday(?)`
	args := []any{end.Add(-31 * 24 * time.Hour).Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)}
	for _, filter := range []struct{ column, value string }{
		{"d.environment_id", req.GetEnvironmentId()}, {"d.service_id", req.GetServiceId()},
		{"d.id", req.GetDeploymentId()}, {"i.id", req.GetInstanceId()},
	} {
		if filter.value != "" {
			query += " AND " + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	query, args = appendEnvironmentAccess(ctx, query, "d.environment_id", args)
	rows, err := r.db.Query(ctx, query+" ORDER BY julianday(hr.timestamp) DESC,hr.id DESC LIMIT ?", append(args, maxSamples+1)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var covered, disrupted []availabilityInterval
	next := map[string]time.Time{}
	var read int
	var cutoff time.Time
	for rows.Next() {
		var check, raw, resultMeta, checkMeta string
		var intervalSeconds int
		var succeeded bool
		if err := rows.Scan(&check, &raw, &succeeded, &resultMeta, &checkMeta, &intervalSeconds); err != nil {
			return err
		}
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			continue
		}
		read++
		if read > maxSamples {
			cutoff = at
			break
		}
		limit := at.Add(time.Duration(intervalSeconds) * time.Second)
		if following, ok := next[check]; ok && following.Before(limit) {
			limit = following
		}
		next[check] = at
		var result, config map[string]string
		_ = json.Unmarshal([]byte(resultMeta), &result)
		_ = json.Unmarshal([]byte(checkMeta), &config)
		if config["impact"] == "informational" || !limit.After(at) {
			continue
		}
		status := result["status"]
		if status == "Unknown" || status == "Pending" || status == "Disabled" {
			continue
		}
		span := availabilityInterval{start: at, end: limit}
		covered = append(covered, span)
		if !succeeded || status == "Unhealthy" || status == "Degraded" {
			disrupted = append(disrupted, span)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, summary := range summaries {
		start := summary.WindowStart.AsTime()
		if !cutoff.IsZero() && !start.After(cutoff.Add(24*time.Hour)) {
			// Too many samples to reconstruct this window, including preceding intervals.
			continue
		}
		total := unionCoverage(covered, start, end)
		coverage := float64(total) / float64(end.Sub(start)) * 100
		summary.MonitoringCoveragePercent = &coverage
		if total > 0 {
			available := float64(total-unionCoverage(disrupted, start, end)) / float64(total) * 100
			summary.ObservedAvailabilityPercent = &available
		}
	}
	return nil
}

func unionCoverage(spans []availabilityInterval, start, end time.Time) time.Duration {
	intervals := make([]availabilityInterval, 0, len(spans))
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
