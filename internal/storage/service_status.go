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
	Date                             string           `json:"date"`
	Status                           string           `json:"status"`
	Passed                           int              `json:"-"`
	Degraded                         int              `json:"-"`
	Failed                           int              `json:"-"`
	Unknown                          int              `json:"-"`
	Start                            time.Time        `json:"startUtc"`
	End                              time.Time        `json:"endUtc"`
	Successful                       int              `json:"-"`
	Unsuccessful                     int              `json:"-"`
	CheckSuccessRate                 *float64         `json:"checkSuccessRate,omitempty"`
	Outcomes                         OutcomeCounts    `json:"outcomes"`
	Recorded                         int              `json:"recordedResults"`
	Conclusive                       int              `json:"conclusiveResults"`
	ConclusiveRate                   *float64         `json:"conclusiveRate,omitempty"`
	Reason                           string           `json:"reason"`
	Partial                          bool             `json:"partial,omitempty"`
	FirstObservation                 string           `json:"firstObservationUtc,omitempty"`
	LastObservation                  string           `json:"lastObservationUtc,omitempty"`
	EvidenceStart                    *time.Time       `json:"evidenceStartUtc,omitempty"`
	Coverage                         *float64         `json:"monitoringCoverage,omitempty"`
	Durations                        *StatusDurations `json:"durations,omitempty"`
	available, unavailable, impaired float64
	unknownTime                      float64
	unstamped, stamped, required     int
	requiredStatus                   string
	retainedFrom                     time.Time
}

// Durations are bounded evidence on the displayed interval, in seconds.
type StatusDurations struct {
	Operational float64 `json:"operationalSeconds"`
	Degraded    float64 `json:"degradedSeconds"`
	Unavailable float64 `json:"unavailableSeconds"`
	Unknown     float64 `json:"unknownSeconds"`
	Unobserved  float64 `json:"unobservedSeconds"`
}

type StatusItem struct {
	Name               string      `json:"name"`
	Description        string      `json:"description,omitempty"`
	Category           string      `json:"category,omitempty"`
	Status             string      `json:"status"`
	AffectsOverall     bool        `json:"affectsOverallStatus"`
	Days               []StatusDay `json:"days"`
	CheckSuccessRate   *float64    `json:"checkSuccessRate,omitempty"`
	CoveredDays        int         `json:"-"`
	ConclusiveRate     *float64    `json:"conclusiveRate,omitempty"`
	ConclusiveResults  int         `json:"conclusiveResults"`
	RecordedResults    int         `json:"recordedResults"`
	LastCompletedCheck *time.Time  `json:"lastCompletedCheckUtc,omitempty"`
	Coverage           *float64    `json:"monitoringCoverage,omitempty"`
	Availability       *float64    `json:"historicalAvailability,omitempty"`
	CurrentReason      string      `json:"currentReason"`
}

type InternalStatusItem struct {
	StatusItem
	ComponentID     string   `json:"componentId,omitempty"`
	CheckID         string   `json:"checkId"`
	EvidenceChecks  []string `json:"evidenceCheckIds"`
	ServiceID       string   `json:"serviceId"`
	EnvironmentID   string   `json:"environmentId"`
	EnvironmentName string   `json:"-"`
	ServiceName     string   `json:"-"`
	informational   bool
	warning         bool
	requiredChecks  int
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
	start := now.UTC().Add(-time.Nanosecond).Truncate(r.size).Add(-time.Duration(r.count-1) * r.size)
	timeline := make([]StatusDay, r.count)
	for i := range timeline {
		at := start.Add(time.Duration(i) * r.size)
		timeline[i] = StatusDay{Date: at.Format(time.DateOnly), Status: StatusNoData, Start: at, End: at.Add(r.size)}
	}
	last := &timeline[len(timeline)-1]
	last.Partial = now.Before(last.End)
	last.End = now.UTC()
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
	var interval, covered, operational float64
	var known bool
	var incomplete bool
	full := len(item.Days) > 0
	for i := range item.Days {
		b := &item.Days[i]
		conclusive := b.Successful + b.Unsuccessful
		b.Recorded = b.Outcomes.Total()
		b.Conclusive = conclusive
		b.CheckSuccessRate = statusPercent(b.Successful, conclusive)
		b.ConclusiveRate = statusPercent(conclusive, b.Recorded)
		if conclusive > 0 && b.Date != lastCoveredDate {
			item.CoveredDays++
			lastCoveredDate = b.Date
		}
		successful += b.Successful
		item.ConclusiveResults += conclusive
		item.RecordedResults += b.Recorded
		b.classify()
		seconds := b.End.Sub(b.Start).Seconds()
		interval += seconds
		if b.Durations != nil {
			known = true
			covered += b.available + b.impaired + b.unavailable
			operational += b.available
		} else if b.Recorded != 0 || !b.retainedFrom.IsZero() && b.Start.Before(b.retainedFrom) {
			incomplete = true
			full = false
		}
		full = full && b.Durations != nil && b.Durations.Unknown+b.Durations.Unobserved < 0.001
	}
	item.CheckSuccessRate = statusPercent(successful, item.ConclusiveResults)
	item.ConclusiveRate = statusPercent(item.ConclusiveResults, item.RecordedResults)
	if known && !incomplete && interval > 0 {
		item.Coverage = statusFraction(covered, interval)
	}
	if full {
		item.Availability = statusFraction(operational, interval)
	}
}

func statusFraction(numerator, denominator float64) *float64 {
	if denominator <= 0 {
		return nil
	}
	value := min(100, 100*numerator/denominator)
	return &value
}

func (b *StatusDay) classify() {
	seconds := b.End.Sub(b.Start).Seconds()
	covered := b.available + b.impaired + b.unavailable
	if b.retainedFrom.After(b.Start) {
		floor := b.retainedFrom
		if floor.After(b.End) {
			floor = b.End
		}
		b.EvidenceStart = &floor
	}
	if b.required <= 1 && b.stamped > 0 && b.unstamped == 0 && seconds > 0 &&
		(b.retainedFrom.IsZero() || !b.Start.Before(b.retainedFrom)) {
		b.Coverage = statusFraction(covered, seconds)
		b.Durations = &StatusDurations{b.available, b.impaired, b.unavailable, b.unknownTime, max(0, seconds-covered-b.unknownTime)}
	}
	switch {
	case b.Recorded == 0 && covered == 0:
		b.Status, b.Reason = StatusNoData, "NoObservations"
		if !b.retainedFrom.IsZero() && !b.End.After(b.retainedFrom) {
			b.Reason = "OutsideRetention"
		}
	case b.Degraded > 0 || b.Passed > 0 && b.Failed > 0 || b.impaired > 0 || b.available > 0 && b.unavailable > 0:
		b.Status, b.Reason = StatusDegraded, "MixedEvidence"
	case b.Failed > 0 || b.unavailable > 0:
		b.Status, b.Reason = StatusUnavailable, "ConfirmedFailure"
	case (b.Passed > 0 || b.available > 0) && b.Unknown <= b.Passed && (b.Coverage == nil || covered*2 >= seconds):
		b.Status, b.Reason = StatusOperational, "OperationalEvidence"
	default:
		b.Status, b.Reason = StatusUnknown, "InsufficientEvidence"
		if b.Outcomes.Blocked == b.Recorded {
			b.Reason = "ExecutionBlocked"
		} else if b.Outcomes.NotExecuted == b.Recorded {
			b.Reason = "MonitoringUnavailable"
		} else if b.Coverage != nil && covered*2 < seconds {
			b.Reason = "ObservationGaps"
		}
	}
	if b.requiredStatus != "" && b.requiredStatus != b.Status {
		b.Status, b.Reason = b.requiredStatus, "RequiredMonitorEvidence"
	}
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
	var retentionCut time.Time
	var retentionHours int
	if err := d.QueryRow(ctx, "SELECT COALESCE(MAX(hours),0) FROM retention_policies WHERE dataset='health-executions' AND cleanup_enabled=TRUE").Scan(&retentionHours); err != nil {
		return nil, false, err
	}
	if retentionHours > 0 && retentionHours <= 87600 {
		retentionCut = retentionCutoff(RetentionDataset{Key: "health-executions"}, now, retentionHours)
		if retentionCut.After(start) {
			historyStart = retentionCut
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

	publishedAt := evidencePublishedAtSQL
	selected := fmt.Sprintf(`SELECT hc.id, scope.service_id, scope.environment_id, hc.status_affects_overall AS affects,
		%s AS name, hc.status_description AS description, %s AS category, hc.interval_seconds, hc.timeout_seconds,
		scope.environment_name, COALESCE(NULLIF(scope.service_name,''),hc.name) AS service_name, hc.measurement_started_at,
		COALESCE(json_extract(hc.metadata,'$.impact'),'') AS impact,
		%s AS published_at,
		(hc.enabled=1 AND scope.target_enabled AND scope.scheduling_enabled
			AND (a.id IS NULL OR (? AND a.status='Enabled' AND a.readiness='Ready' AND a.heartbeat>?
				AND (a.identity_mode='Legacy' OR a.certificate_expires>?)
				AND EXISTS (SELECT 1 FROM monitoring_agent_environments m WHERE m.agent_id=a.id AND m.environment_id=scope.environment_id)))) AS active
		FROM health_checks hc
		JOIN health_check_scope scope ON scope.check_id=hc.id
		LEFT JOIN service_categories c ON c.id=scope.category_id
		LEFT JOIN monitoring_agents a ON a.id=hc.execution_agent_id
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

	epoch := "CAST(strftime('%s',substr(hr.timestamp,1,19)) AS INTEGER)"
	if d.provider == "postgres" {
		epoch = "CAST(EXTRACT(EPOCH FROM CAST(substr(hr.timestamp,1,19) AS TIMESTAMP)) AS BIGINT)"
	}
	instant := evidenceTimeSQL("hr.timestamp")
	// The range CTE bounds both result loading and the overlap calculation.
	// The extra day is the maximum supported inference from a recorded cadence.
	bounds := make([]string, 0, len(timeline))
	for i, bucket := range timeline {
		bounds = append(bounds, "(CAST(? AS INTEGER),CAST(? AS DOUBLE PRECISION),CAST(? AS DOUBLE PRECISION))")
		args = append(args, i, float64(bucket.Start.UnixNano())/1e9, float64(bucket.End.UnixNano())/1e9)
	}
	applicable := `COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),eligible.environment_id)=eligible.environment_id AND ` +
		statusMeasurementSQL("eligible.measurement_started_at") + " AND " + statusPublicationSQL("eligible.published_at") + " AND " + completedEvidenceSQL
	historyJoin := ""
	historyStatus, historyOutcome, historyCadence, historyApplicable := availabilityEvidenceSQL, monitoringOutcomeSQL, cadenceEvidenceSQL, applicable
	if d.provider == "postgres" {
		// Decode each result's diagnostic fields together before classifying the evidence.
		// The PostgreSQL translation of json_extract otherwise reparses metadata for every field access.
		historyJoin = ` CROSS JOIN LATERAL jsonb_to_record(CASE WHEN jsonb_typeof(hr.metadata::jsonb)='object' THEN hr.metadata::jsonb END)
			AS evidence("registryEnvironmentId" text,"checkOutcome" text,"reasonCode" text,"operationalHealth" text,"monitorIntervalSeconds" text)`
		fields := strings.NewReplacer(
			"json_extract(hr.metadata,'$.registryEnvironmentId')", `evidence."registryEnvironmentId"`,
			outcomeMetadataSQL, `evidence."checkOutcome"`,
			outcomeReasonSQL, `evidence."reasonCode"`,
			"json_extract(hr.metadata,'$.operationalHealth')", `evidence."operationalHealth"`,
			"json_extract(hr.metadata,'$.monitorIntervalSeconds')", `evidence."monitorIntervalSeconds"`,
		)
		historyStatus, historyOutcome, historyCadence, historyApplicable = fields.Replace(historyStatus), fields.Replace(historyOutcome), fields.Replace(historyCadence), fields.Replace(historyApplicable)
	}
	// Fence the current-evidence lookups before expanding checks into timeline buckets.
	// Otherwise PostgreSQL can inline the correlated subqueries into the bucket join.
	query := fmt.Sprintf(`WITH eligible AS (%s), bounds(bucket,starts,ends) AS (VALUES %s), instant(now_key) AS (VALUES (CAST(? AS TEXT))), normalized AS (
	 SELECT eligible.id,hr.id AS result_id, %s AS observed_key,
	 %s AS observed_second, %s + CAST(substr(%s,21,9) AS DOUBLE PRECISION)/1000000000 AS observed,
	 %s AS status, %s AS outcome,
	 %s AS cadence
	 FROM eligible JOIN health_results hr ON hr.health_check_id=eligible.id%s
	 WHERE julianday(hr.timestamp)>=julianday(?) AND julianday(hr.timestamp)<=julianday(?)
	 AND %s < (SELECT now_key FROM instant) AND %s >= ? AND %s
	), sequenced AS (
	 SELECT normalized.*, LEAD(observed) OVER (PARTITION BY id ORDER BY observed_key,result_id) AS following
	 FROM normalized
	), observations AS (
	 SELECT id, CAST(observed_second / %d AS INTEGER) AS bucket,
	 SUM(CASE WHEN status='Operational' THEN 1 ELSE 0 END) AS passed,
	 SUM(CASE WHEN status='Degraded' THEN 1 ELSE 0 END) AS degraded,
	 SUM(CASE WHEN status='Unavailable' THEN 1 ELSE 0 END) AS failed,
	 SUM(CASE WHEN status='Unknown' THEN 1 ELSE 0 END) AS unknown,
	 SUM(CASE WHEN status<>'Unknown' AND outcome='Passed' THEN 1 ELSE 0 END) AS successful,
	 SUM(CASE WHEN status<>'Unknown' AND outcome='Failed' THEN 1 ELSE 0 END) AS unsuccessful,
	 SUM(CASE WHEN outcome='Passed' THEN 1 ELSE 0 END) AS executions_passed,
	 SUM(CASE WHEN outcome='Failed' THEN 1 ELSE 0 END) AS executions_failed,
	 SUM(CASE WHEN outcome='Unknown' THEN 1 ELSE 0 END) AS executions_unknown,
	 SUM(CASE WHEN outcome='Blocked' THEN 1 ELSE 0 END) AS executions_blocked,
	 SUM(CASE WHEN outcome='NotExecuted' THEN 1 ELSE 0 END) AS executions_skipped,
	 SUM(CASE WHEN cadence<=0 OR cadence>86400 THEN 1 ELSE 0 END) AS unstamped,
	 MIN(observed_key) AS first_observed, MAX(observed_key) AS last_observed
	 FROM normalized WHERE observed_key>=? GROUP BY id,bucket
	), segments AS (
	 SELECT id,status,observed, CASE WHEN following < observed+cadence THEN following ELSE observed+cadence END AS until
	 FROM sequenced WHERE cadence>0 AND cadence<=86400
	), duration AS (
 SELECT id,b AS bucket,
	 SUM(CASE WHEN status='Operational' THEN span ELSE 0 END) AS available,
	 SUM(CASE WHEN status='Degraded' THEN span ELSE 0 END) AS impaired,
	 SUM(CASE WHEN status='Unavailable' THEN span ELSE 0 END) AS unavailable,
	 SUM(CASE WHEN status='Unknown' THEN span ELSE 0 END) AS uncertain
	 FROM (SELECT segments.*,bound.bucket AS b,
	 (CASE WHEN until<bound.ends THEN until ELSE bound.ends END) -
	 (CASE WHEN observed>bound.starts THEN observed ELSE bound.starts END) AS span
 FROM segments JOIN bounds bound ON observed<bound.ends AND until>bound.starts AND until>observed) overlap
 WHERE span>0 GROUP BY id,b
	), current_ids AS MATERIALIZED (
	 SELECT eligible.id,
	 (SELECT hr.timestamp FROM health_results hr WHERE hr.health_check_id=eligible.id AND julianday(hr.timestamp)<=julianday(?)
	 AND %s < (SELECT now_key FROM instant) AND %s
	 ORDER BY julianday(hr.timestamp) DESC, %s DESC,hr.id DESC LIMIT 1) AS last_completed,
	 (SELECT hr.id FROM health_results hr WHERE hr.health_check_id=eligible.id AND julianday(hr.timestamp)>=julianday(?)
	 AND julianday(hr.timestamp)<=julianday(?)
	 AND %s < (SELECT now_key FROM instant) AND %s AND (%s)<>'Unknown'
	 ORDER BY julianday(hr.timestamp) DESC, %s DESC,hr.id DESC LIMIT 1) AS current_result
	 FROM eligible
	), current AS MATERIALIZED (
	 SELECT current_ids.id,current_ids.last_completed,hr.timestamp,hr.expires_at,%s AS status
	 FROM current_ids LEFT JOIN health_results hr ON hr.id=current_ids.current_result
	)
	SELECT eligible.id,eligible.service_id,eligible.environment_id,eligible.name,eligible.description,
	 eligible.category,eligible.affects,eligible.active,eligible.interval_seconds,eligible.timeout_seconds,
	 eligible.service_name,eligible.environment_name,eligible.impact,current.last_completed,
	 current.timestamp,current.expires_at,current.status,bounds.bucket,
	 COALESCE(o.passed,0),COALESCE(o.degraded,0),COALESCE(o.failed,0),COALESCE(o.unknown,0),COALESCE(o.successful,0),COALESCE(o.unsuccessful,0),
	 COALESCE(o.executions_passed,0),COALESCE(o.executions_failed,0),COALESCE(o.executions_unknown,0),
	 COALESCE(o.executions_blocked,0),COALESCE(o.executions_skipped,0),COALESCE(o.unstamped,0),
	 o.first_observed,o.last_observed, d.available,d.impaired,d.unavailable,d.uncertain
	 FROM eligible CROSS JOIN bounds LEFT JOIN observations o ON o.id=eligible.id AND o.bucket=bounds.bucket+%d
	 LEFT JOIN duration d ON d.id=eligible.id AND d.bucket=bounds.bucket
	 JOIN current ON current.id=eligible.id
	 ORDER BY eligible.category,eligible.name,eligible.id,bounds.bucket`, selected, strings.Join(bounds, ","), instant, epoch, epoch, instant,
		historyStatus, historyOutcome, historyCadence, historyJoin, instant, instant, historyApplicable, int64(r.size/time.Second),
		instant, applicable, instant, instant, applicable, availabilityEvidenceSQL, instant, availabilityEvidenceSQL,
		start.Unix()/int64(r.size/time.Second))
	loadStart := historyStart.Add(-maxEvidenceCadence)
	if retentionCut.After(loadStart) {
		loadStart = retentionCut
	}
	// The maximum persisted interval is an int32. The per-check freshness
	// comparison below remains authoritative, even for infrequent monitors.
	currentStart := now.Add(-time.Duration(1<<31)*time.Second - 5*time.Minute - filter.Tolerance)
	nowTime := now.Format(time.RFC3339Nano)
	args = append(args, evidenceTimeKey(now), loadStart.Format(time.RFC3339Nano), nowTime, evidenceTimeKey(loadStart),
		evidenceTimeKey(historyStart), nowTime, currentStart.Format(time.RFC3339Nano), nowTime)
	var rows *sql.Rows
	var err error
	if d.provider == "postgres" {
		// The estimated cost can trigger LLVM compilation that consumes most of
		// the request deadline even when only a few monitors are selected.
		// Scope the setting to this read so a pooled connection retains its policy.
		tx, txErr := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if txErr != nil {
			return nil, false, txErr
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "SET LOCAL jit = off"); err != nil {
			return nil, false, err
		}
		rows, err = tx.QueryContext(ctx, d.query(query), args...)
	} else {
		rows, err = d.Query(ctx, query, args...)
	}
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
		var observedAt, conclusiveAt, expiresAt, currentStatus, first, lastObserved sql.NullString
		var impact string
		var index int
		var available, impaired, unavailable, unknownTime sql.NullFloat64
		var bucket StatusDay
		if err := rows.Scan(&item.CheckID, &item.ServiceID, &item.EnvironmentID, &item.Name, &item.Description,
			&item.Category, &item.AffectsOverall, &active, &interval, &timeout, &item.ServiceName, &item.EnvironmentName,
			&impact, &observedAt, &conclusiveAt, &expiresAt, &currentStatus, &index,
			&bucket.Passed, &bucket.Degraded, &bucket.Failed, &bucket.Unknown, &bucket.Successful, &bucket.Unsuccessful,
			&bucket.Outcomes.Passed, &bucket.Outcomes.Failed, &bucket.Outcomes.Unknown, &bucket.Outcomes.Blocked, &bucket.Outcomes.NotExecuted,
			&bucket.unstamped, &first, &lastObserved, &available, &impaired, &unavailable, &unknownTime); err != nil {
			return nil, false, err
		}
		if last != item.CheckID {
			item.Status = StatusUnknown
			item.CurrentReason = "NoObservations"
			item.EvidenceChecks = []string{item.CheckID}
			item.warning, item.informational = impact == "warning", impact == "informational"
			observed, obsErr := time.Parse(time.RFC3339Nano, observedAt.String)
			confirmed, confirmedErr := time.Parse(time.RFC3339Nano, conclusiveAt.String)
			expires, expErr := time.Parse(time.RFC3339Nano, expiresAt.String)
			if obsErr == nil {
				item.LastCompletedCheck = &observed
				item.CurrentReason = "InsufficientEvidence"
			}
			if !active {
				item.CurrentReason = "MonitoringInactive"
			} else if confirmedErr == nil && interval > 0 && now.Before(confirmed.Add(time.Duration(interval+timeout)*time.Second+filter.Tolerance)) &&
				(!expiresAt.Valid || expiresAt.String == "" || expErr == nil && now.Before(expires)) {
				item.Status = currentStatus.String
				item.CurrentReason = "RecentEvidence"
			} else if confirmedErr == nil {
				item.CurrentReason = "StaleObservations"
			}
			item.Days = append([]StatusDay(nil), timeline...)
			items = append(items, item)
			last, current = item.CheckID, &items[len(items)-1]
		}
		period := timeline[index]
		bucket.Date, bucket.Start, bucket.End, bucket.Partial = period.Date, period.Start, period.End, period.Partial
		if historyStart.After(start) {
			bucket.retainedFrom = historyStart
		}
		if first.Valid {
			bucket.FirstObservation, bucket.LastObservation = first.String+"Z", lastObserved.String+"Z"
		}
		bucket.stamped = bucket.Outcomes.Total() - bucket.unstamped
		if available.Valid && bucket.stamped == 0 {
			bucket.stamped = 1 // Fresh evidence carried across the interval boundary.
		}
		bucket.available, bucket.impaired, bucket.unavailable, bucket.unknownTime = available.Float64, impaired.Float64, unavailable.Float64, unknownTime.Float64
		current.Days[index] = bucket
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
