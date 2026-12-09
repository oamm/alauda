package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	StatusOperational = "Operational"
	StatusDegraded    = "Degraded"
	StatusUnavailable = "Unavailable"
	StatusUnknown     = "Unknown"
	StatusNoData      = "No data"
	statusLimit       = 250
)

type StatusFilter struct {
	AllMonitored  bool
	CheckIDs      []string
	Public        bool
	Days          int
	Range         string
	Tolerance     time.Duration
	DisableAgents bool
	GroupPublic   bool
	Environment   string
	Category      string
	Search        string
}

// StatusDay is the historical interval DTO. Date remains for daily clients.
type StatusDay struct {
	Date             string    `json:"date"`
	Status           string    `json:"status"`
	Passed           int       `json:"passed"`
	Degraded         int       `json:"degraded"`
	Failed           int       `json:"failed"`
	Unknown          int       `json:"unknown"`
	Start            time.Time `json:"startUtc"`
	End              time.Time `json:"endUtc"`
	Successful       int       `json:"successfulChecks"`
	Unsuccessful     int       `json:"failedChecks"`
	CheckSuccessRate *float64  `json:"checkSuccessRate,omitempty"`
}

type StatusItem struct {
	Name               string      `json:"name"`
	Description        string      `json:"description,omitempty"`
	Category           string      `json:"category,omitempty"`
	Status             string      `json:"status"`
	AffectsOverall     bool        `json:"affectsOverallStatus"`
	Days               []StatusDay `json:"days"`
	CheckSuccessRate   *float64    `json:"checkSuccessRate,omitempty"`
	CoveredDays        int         `json:"coveredDays"`
	ConclusiveRate     *float64    `json:"conclusiveRate,omitempty"`
	ConclusiveResults  int         `json:"conclusiveResults"`
	RecordedResults    int         `json:"recordedResults"`
	LastCompletedCheck *time.Time  `json:"lastCompletedCheckUtc,omitempty"`
}

type InternalStatusItem struct {
	StatusItem
	ComponentID     string `json:"componentId,omitempty"`
	CheckID         string `json:"checkId"`
	ServiceID       string `json:"serviceId"`
	EnvironmentID   string `json:"environmentId"`
	EnvironmentName string `json:"-"`
	ServiceName     string `json:"-"`
}

type statusRange struct {
	size  time.Duration
	count int
}

var statusRanges = map[string]statusRange{
	"1h": {5 * time.Minute, 12}, "6h": {15 * time.Minute, 24}, "24h": {time.Hour, 24},
	"7d": {6 * time.Hour, 28}, "30d": {24 * time.Hour, 30}, "90d": {24 * time.Hour, 90},
}

func IsStatusHistoryRange(value string) bool { _, ok := statusRanges[value]; return ok }

func StatusHistoryRange(value string, days int) string {
	if value != "" {
		return value
	}
	if IsStatusRange(days) {
		return fmt.Sprintf("%dd", days)
	}
	return "24h"
}

func statusTimeline(filter StatusFilter, now time.Time) []StatusDay {
	r, ok := statusRanges[StatusHistoryRange(filter.Range, filter.Days)]
	if !ok {
		return nil
	}
	start := now.UTC().Truncate(r.size).Add(-time.Duration(r.count-1) * r.size)
	timeline := make([]StatusDay, r.count)
	for i := range timeline {
		at := start.Add(time.Duration(i) * r.size)
		timeline[i] = StatusDay{Date: at.Format(time.DateOnly), Status: StatusNoData, Start: at, End: at.Add(r.size)}
	}
	timeline[len(timeline)-1].End = now.UTC()
	return timeline
}

func statusPercent(numerator, denominator int) *float64 {
	if denominator == 0 {
		return nil
	}
	percentage := 100 * float64(numerator) / float64(denominator)
	return &percentage
}

func summarizeStatusHistory(item *StatusItem) {
	var successful int
	var lastCoveredDate string
	for i := range item.Days {
		b := &item.Days[i]
		conclusive := b.Passed + b.Degraded + b.Failed
		b.Unsuccessful = conclusive - b.Successful
		b.CheckSuccessRate = statusPercent(b.Successful, conclusive)
		if conclusive > 0 && b.Date != lastCoveredDate {
			item.CoveredDays++
			lastCoveredDate = b.Date
		}
		successful += b.Successful
		item.ConclusiveResults += conclusive
		item.RecordedResults += conclusive + b.Unknown
		switch {
		case b.Degraded > 0 || b.Passed > 0 && b.Failed > 0:
			b.Status = StatusDegraded
		case b.Failed > 0:
			b.Status = StatusUnavailable
		case b.Unknown > 0:
			b.Status = StatusUnknown
		case b.Passed > 0:
			b.Status = StatusOperational
		default:
			b.Status = StatusNoData
		}
	}
	item.CheckSuccessRate = statusPercent(successful, item.ConclusiveResults)
	item.ConclusiveRate = statusPercent(item.ConclusiveResults, item.RecordedResults)
}

func (d *Database) ServiceStatus(ctx context.Context, filter StatusFilter, now time.Time) ([]InternalStatusItem, bool, error) {
	timeline := statusTimeline(filter, now)
	if len(timeline) == 0 {
		return nil, false, ErrAdminInvalid
	}
	now = now.UTC()
	r := statusRanges[StatusHistoryRange(filter.Range, filter.Days)]
	start := timeline[0].Start
	historyStart := start
	var retentionHours int
	if err := d.QueryRow(ctx, "SELECT COALESCE(MAX(hours),0) FROM retention_policies WHERE dataset='health-executions' AND cleanup_enabled=TRUE").Scan(&retentionHours); err != nil {
		return nil, false, err
	}
	if retentionHours > 0 && retentionHours <= int(r.size.Hours()*float64(r.count))+1 {
		if cutoff := now.Add(-time.Duration(retentionHours) * time.Hour); cutoff.After(start) {
			historyStart = cutoff
		}
	}
	name := "COALESCE(NULLIF(hc.status_name,''),hc.name)"
	category := "COALESCE(c.name,'')"
	scope := "hc.status_visibility IN ('internal','public')"
	if filter.AllMonitored && !filter.Public {
		scope = "1=1"
	}
	if filter.Public {
		name = "hc.status_name"
		category = "''"
		if filter.GroupPublic {
			category = "hc.status_public_category"
		}
		scope = `hc.status_visibility = 'public' AND hc.status_name <> '' AND hc.status_published_at IS NOT NULL
			AND hc.status_published_revision = hc.updated_at
			AND scope.target_enabled`
	}

	publishedAt := `CASE WHEN hc.status_visibility='public' AND hc.status_published_revision=hc.updated_at
		THEN hc.status_published_at END`
	if !filter.Public && filter.AllMonitored && len(filter.CheckIDs) > 0 {
		publishedAt = "NULL"
	}
	selected := fmt.Sprintf(`SELECT hc.id, scope.service_id, scope.environment_id, hc.status_affects_overall AS affects,
		%s AS name, hc.status_description AS description, %s AS category, hc.interval_seconds, hc.timeout_seconds,
		scope.environment_name, COALESCE(NULLIF(scope.service_name,''),hc.name) AS service_name, hc.measurement_started_at,
		%s AS published_at,
		(hc.enabled=1 AND scope.target_enabled AND scope.scheduling_enabled
			AND (a.id IS NULL OR (? AND a.status='Enabled' AND a.readiness='Ready' AND a.heartbeat>?
				AND (a.identity_mode='Legacy' OR a.certificate_expires>?)
				AND EXISTS (SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=a.id AND m.environment_id=scope.environment_id)))) AS active
		FROM health_checks hc
		JOIN health_check_scope scope ON scope.check_id=hc.id
		LEFT JOIN service_categories c ON c.id=scope.category_id
		LEFT JOIN monitoring_agents a ON a.assigned_check=hc.id
		WHERE hc.deleted_at IS NULL AND %s
		AND (hc.endpoint_id IS NULL OR hc.endpoint_id='' OR scope.endpoint_id<>'')`, name, category, publishedAt, scope)
	args := []any{!filter.DisableAgents, now.Unix() - agentHeartbeatWindow, now.Unix()}
	if !filter.Public {
		selected, args = appendEnvironmentAccess(ctx, selected, "scope.environment_id", args)
		if filter.Environment != "" {
			selected += " AND scope.environment_id=?"
			args = append(args, filter.Environment)
		}
		if filter.Category != "" {
			selected += " AND scope.category_id=?"
			args = append(args, filter.Category)
		}
		if filter.Search != "" {
			search := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(filter.Search)
			selected += " AND LOWER(" + name + ") LIKE LOWER(?) ESCAPE '!'"
			args = append(args, "%"+search+"%")
		}
	}
	if len(filter.CheckIDs) > 0 {
		if len(filter.CheckIDs) > 250 {
			return nil, false, ErrAdminInvalid
		}
		selected += " AND hc.id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(filter.CheckIDs)), ",") + ")"
		for _, id := range filter.CheckIDs {
			args = append(args, id)
		}
	}
	selected += " ORDER BY category, name, hc.id LIMIT ?"
	args = append(args, statusLimit+1)

	epoch := "CAST(strftime('%s',hr.timestamp) AS INTEGER)"
	operational := "CASE WHEN json_valid(hr.metadata) THEN json_extract(hr.metadata,'$.operationalHealth') END"
	outcome := "CASE WHEN json_valid(hr.metadata) THEN json_extract(hr.metadata,'$.checkOutcome') END"
	reason := "CASE WHEN json_valid(hr.metadata) THEN json_extract(hr.metadata,'$.reasonCode') END"
	if d.provider == "postgres" {
		epoch = "CAST(FLOOR(EXTRACT(EPOCH FROM alauda_admin_time(hr.timestamp))) AS BIGINT)"
		operational = "(hr.metadata::jsonb ->> 'operationalHealth')"
		outcome = "(hr.metadata::jsonb ->> 'checkOutcome')"
		reason = "(hr.metadata::jsonb ->> 'reasonCode')"
	}
	// Only explicit operational evidence counts. Legacy connectivity success
	// and failed objectives alone cannot establish operational health.
	status := fmt.Sprintf(`CASE
		WHEN hr.error_type='policy_denied' OR %s IN ('Blocked','Unknown','NotExecuted') THEN 'Unknown'
		WHEN %s='Healthy' THEN 'Operational'
		WHEN %s='Degraded' THEN 'Degraded'
		WHEN %s='Unhealthy' THEN 'Unavailable'
		ELSE 'Unknown' END`, outcome, operational, operational, operational)
	evidence := fmt.Sprintf(`COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),eligible.environment_id)=eligible.environment_id
		AND hr.health_check_id=eligible.id AND julianday(hr.timestamp)<=julianday(?)
		AND (eligible.measurement_started_at IS NULL OR julianday(hr.timestamp)>=julianday(eligible.measurement_started_at))
		AND (eligible.published_at IS NULL OR julianday(hr.timestamp)>julianday(eligible.published_at))
		AND COALESCE(%s,'') NOT IN ('Pending','Running','Cancelled','Canceled')
		AND COALESCE(hr.error_type,'') NOT IN ('pending','running','cancelled','canceled','execution_cancelled','execution_canceled')
		AND COALESCE(%s,'') <> 'ExecutionCancelled'`, outcome, reason)
	bucketNumber := fmt.Sprintf("%s / %d", epoch, int64(r.size/time.Second))

	query := fmt.Sprintf(`WITH eligible AS (%s), history AS (
		  SELECT eligible.id, %s AS bucket, %s AS status, %s AS outcome
		  FROM eligible JOIN health_results hr ON %s AND julianday(hr.timestamp)>=julianday(?)
		), daily AS (
		  SELECT id,bucket,SUM(CASE WHEN status='Operational' THEN 1 ELSE 0 END) AS passed,
		  SUM(CASE WHEN status='Degraded' THEN 1 ELSE 0 END) AS degraded,
		  SUM(CASE WHEN status='Unavailable' THEN 1 ELSE 0 END) AS failed,
		  SUM(CASE WHEN status='Unknown' THEN 1 ELSE 0 END) AS unknown,
		  SUM(CASE WHEN status<>'Unknown' AND outcome='Passed' THEN 1 ELSE 0 END) AS successful
		  FROM history GROUP BY id,bucket
		), latest AS (
		  SELECT eligible.id, hr.timestamp AS observed_at, hr.expires_at, %s AS status
		  FROM eligible JOIN health_results hr ON hr.id=(
		    SELECT hr.id FROM health_results hr WHERE %s ORDER BY julianday(hr.timestamp) DESC, hr.id DESC LIMIT 1
		  )
		)
		SELECT eligible.id,eligible.service_id,eligible.environment_id,eligible.name,eligible.description,
		  eligible.category,eligible.affects,eligible.active,eligible.interval_seconds,
		  eligible.timeout_seconds,eligible.service_name,eligible.environment_name,
		  latest.observed_at,latest.expires_at,latest.status,daily.bucket,
		  COALESCE(daily.passed,0),COALESCE(daily.degraded,0),COALESCE(daily.failed,0),COALESCE(daily.unknown,0),COALESCE(daily.successful,0)
		FROM eligible LEFT JOIN daily ON daily.id=eligible.id LEFT JOIN latest ON latest.id=eligible.id
		ORDER BY eligible.category,eligible.name,eligible.id,daily.bucket`, selected, bucketNumber, status, outcome, evidence, status, evidence)
	endRaw := now.Format(time.RFC3339Nano)
	rows, err := d.Query(ctx, query, append(args, endRaw, historyStart.Format(time.RFC3339Nano), endRaw)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	items := make([]InternalStatusItem, 0)
	var last string
	var current *InternalStatusItem
	for rows.Next() {
		var item InternalStatusItem
		var active bool
		var interval, timeout int
		var observedAt, expiresAt, currentStatus sql.NullString
		var bucketNumber sql.NullInt64
		var bucket StatusDay
		if err := rows.Scan(&item.CheckID, &item.ServiceID, &item.EnvironmentID, &item.Name, &item.Description,
			&item.Category, &item.AffectsOverall, &active, &interval, &timeout, &item.ServiceName, &item.EnvironmentName,
			&observedAt, &expiresAt, &currentStatus, &bucketNumber, &bucket.Passed, &bucket.Degraded, &bucket.Failed, &bucket.Unknown, &bucket.Successful); err != nil {
			return nil, false, err
		}
		if last != item.CheckID {
			item.Status = StatusUnknown
			observed, obsErr := time.Parse(time.RFC3339Nano, observedAt.String)
			expires, expErr := time.Parse(time.RFC3339Nano, expiresAt.String)
			if obsErr == nil {
				item.LastCompletedCheck = &observed
			}
			if active && obsErr == nil && interval > 0 && now.Before(observed.Add(time.Duration(interval+timeout)*time.Second+filter.Tolerance)) &&
				(!expiresAt.Valid || expiresAt.String == "" || expErr == nil && now.Before(expires)) {
				item.Status = currentStatus.String
			}
			item.Days = append([]StatusDay(nil), timeline...)
			items = append(items, item)
			last, current = item.CheckID, &items[len(items)-1]
		}
		if bucketNumber.Valid {
			index := int(bucketNumber.Int64 - start.Unix()/int64(r.size/time.Second))
			if index < 0 || index >= len(timeline) {
				continue
			}
			bucket.Date, bucket.Start, bucket.End = timeline[index].Date, timeline[index].Start, timeline[index].End
			current.Days[index] = bucket
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	limited := len(items) > statusLimit
	if limited {
		items = items[:statusLimit]
	}
	for i := range items {
		summarizeStatusHistory(&items[i].StatusItem)
	}
	return items, limited, nil
}
