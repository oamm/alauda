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
	statusLimit       = 250
)

type StatusFilter struct {
	AllMonitored bool
	CheckIDs     []string
	Public       bool
	Days         int
	GroupPublic  bool
	Environment  string
	Category     string
	Search       string
}

// StatusDay contains counts of conclusive and inconclusive evidence, never raw
// results. A day may have both observations and gaps.
type StatusDay struct {
	Date     string `json:"date"`
	Status   string `json:"status"`
	Passed   int    `json:"passed"`
	Degraded int    `json:"degraded"`
	Failed   int    `json:"failed"`
	Unknown  int    `json:"unknown"`
}

type StatusItem struct {
	Name             string      `json:"name"`
	Description      string      `json:"description,omitempty"`
	Category         string      `json:"category,omitempty"`
	Status           string      `json:"status"`
	AffectsOverall   bool        `json:"affectsOverallStatus"`
	Days             []StatusDay `json:"days"`
	CheckSuccessRate *float64    `json:"checkSuccessRate,omitempty"`
	CoveredDays      int         `json:"coveredDays"`
}

type InternalStatusItem struct {
	StatusItem
	ComponentID   string `json:"componentId,omitempty"`
	CheckID       string `json:"checkId"`
	ServiceID     string `json:"serviceId"`
	EnvironmentID string `json:"environmentId"`
}

func (d *Database) ServiceStatus(ctx context.Context, filter StatusFilter, now time.Time) ([]InternalStatusItem, bool, error) {
	if !IsStatusRange(filter.Days) {
		return nil, false, ErrAdminInvalid
	}
	now = now.UTC()
	start := now.Truncate(24*time.Hour).AddDate(0, 0, 1-filter.Days)
	historyStart := start
	var retentionHours int
	if err := d.QueryRow(ctx, "SELECT COALESCE(MAX(hours),0) FROM retention_policies WHERE dataset='health-executions' AND cleanup_enabled=TRUE").Scan(&retentionHours); err != nil {
		return nil, false, err
	}
	if retentionHours > 0 && retentionHours <= filter.Days*24 {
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
	cutoff := "1=1"
	if filter.Public {
		name = "hc.status_name"
		category = "''"
		if filter.GroupPublic {
			category = "hc.status_public_category"
		}
		scope = `hc.status_visibility = 'public' AND hc.status_name <> '' AND hc.status_published_at IS NOT NULL
			AND hc.status_published_revision = hc.updated_at
			AND i.enabled=1 AND env.enabled=1
			AND (hc.endpoint_id IS NULL OR hc.endpoint_id='' OR ep.enabled=1)`
		cutoff = "julianday(hr.timestamp)>julianday(eligible.published_at)"
	}

	selected := fmt.Sprintf(`SELECT hc.id, d.service_id, d.environment_id, hc.status_affects_overall AS affects,
		%s AS name, hc.status_description AS description, %s AS category, hc.interval_seconds,
		hc.status_published_at AS published_at,
		(hc.enabled=1 AND i.enabled=1 AND env.enabled=1 AND d.health_enabled=1
			AND (hc.endpoint_id IS NULL OR hc.endpoint_id='' OR ep.enabled=1)) AS active
		FROM health_checks hc
		JOIN service_instances i ON i.id=hc.instance_id AND i.deleted_at IS NULL
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL
		LEFT JOIN endpoints ep ON ep.id=hc.endpoint_id AND ep.deleted_at IS NULL AND ep.instance_id=i.id
		LEFT JOIN service_categories c ON c.id=s.category_id
		WHERE hc.deleted_at IS NULL AND %s
		AND (hc.endpoint_id IS NULL OR hc.endpoint_id='' OR ep.id IS NOT NULL)`, name, category, scope)
	var args []any
	if !filter.Public {
		selected, args = appendEnvironmentAccess(ctx, selected, "d.environment_id", args)
		if filter.Environment != "" {
			selected += " AND d.environment_id=?"
			args = append(args, filter.Environment)
		}
		if filter.Category != "" {
			selected += " AND s.category_id=?"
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

	day := "strftime('%Y-%m-%d',hr.timestamp)"
	operational := "CASE WHEN json_valid(hr.metadata) THEN json_extract(hr.metadata,'$.operationalHealth') END"
	outcome := "CASE WHEN json_valid(hr.metadata) THEN json_extract(hr.metadata,'$.checkOutcome') END"
	if d.provider == "postgres" {
		day = "to_char(alauda_admin_time(hr.timestamp) AT TIME ZONE 'UTC','YYYY-MM-DD')"
		operational = "(hr.metadata::jsonb ->> 'operationalHealth')"
		outcome = "(hr.metadata::jsonb ->> 'checkOutcome')"
	}
	// Only explicit operational evidence counts. Legacy connectivity success
	// and failed objectives alone cannot establish operational health.
	status := fmt.Sprintf(`CASE
		WHEN hr.error_type='policy_denied' OR %s IN ('Blocked','Unknown','NotExecuted') THEN 'Unknown'
		WHEN %s='Healthy' THEN 'Operational'
		WHEN %s='Degraded' THEN 'Degraded'
		WHEN %s='Unhealthy' THEN 'Unavailable'
		ELSE 'Unknown' END`, outcome, operational, operational, operational)
	retained := `COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),eligible.environment_id)=eligible.environment_id AND hr.health_check_id=eligible.id AND julianday(hr.timestamp)>=julianday(?)
		AND julianday(hr.timestamp)<=julianday(?) AND %s`
	retained = fmt.Sprintf(retained, cutoff)

	query := fmt.Sprintf(`WITH eligible AS (%s), history AS (
		  SELECT eligible.id, %s AS day, %s AS status
		  FROM eligible JOIN health_results hr ON %s
		), daily AS (
		  SELECT id,day,SUM(CASE WHEN status='Operational' THEN 1 ELSE 0 END) AS passed,
		  SUM(CASE WHEN status='Degraded' THEN 1 ELSE 0 END) AS degraded,
		  SUM(CASE WHEN status='Unavailable' THEN 1 ELSE 0 END) AS failed,
		  SUM(CASE WHEN status='Unknown' THEN 1 ELSE 0 END) AS unknown
		  FROM history GROUP BY id,day
		), latest AS (
		  SELECT eligible.id, hr.timestamp AS observed_at, hr.expires_at, %s AS status
		  FROM eligible JOIN health_results hr ON hr.id=(
		    SELECT hr.id FROM health_results hr WHERE %s ORDER BY julianday(hr.timestamp) DESC, hr.id DESC LIMIT 1
		  )
		)
		SELECT eligible.id,eligible.service_id,eligible.environment_id,eligible.name,eligible.description,
		  eligible.category,eligible.affects,eligible.active,eligible.interval_seconds,
		  latest.observed_at,latest.expires_at,latest.status,daily.day,
		  COALESCE(daily.passed,0),COALESCE(daily.degraded,0),COALESCE(daily.failed,0),COALESCE(daily.unknown,0)
		FROM eligible LEFT JOIN daily ON daily.id=eligible.id LEFT JOIN latest ON latest.id=eligible.id
		ORDER BY eligible.category,eligible.name,eligible.id,daily.day`, selected, day, status, retained, status, retained)
	startRaw, endRaw := start.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)
	rows, err := d.Query(ctx, query, append(args, historyStart.Format(time.RFC3339Nano), endRaw, startRaw, endRaw)...)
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
		var interval int
		var observedAt, expiresAt, currentStatus, bucketDate sql.NullString
		var bucket StatusDay
		if err := rows.Scan(&item.CheckID, &item.ServiceID, &item.EnvironmentID, &item.Name, &item.Description,
			&item.Category, &item.AffectsOverall, &active, &interval, &observedAt, &expiresAt, &currentStatus,
			&bucketDate, &bucket.Passed, &bucket.Degraded, &bucket.Failed, &bucket.Unknown); err != nil {
			return nil, false, err
		}
		if last != item.CheckID {
			item.Status = StatusUnknown
			observed, obsErr := time.Parse(time.RFC3339Nano, observedAt.String)
			expires, expErr := time.Parse(time.RFC3339Nano, expiresAt.String)
			if active && obsErr == nil && interval > 0 && now.Before(observed.Add(time.Duration(interval)*time.Second)) &&
				(!expiresAt.Valid || expiresAt.String == "" || expErr == nil && now.Before(expires)) {
				item.Status = currentStatus.String
			}
			item.Days = make([]StatusDay, filter.Days)
			for i := range item.Days {
				item.Days[i] = StatusDay{Date: start.AddDate(0, 0, i).Format(time.DateOnly), Status: StatusUnknown}
			}
			items = append(items, item)
			last, current = item.CheckID, &items[len(items)-1]
		}
		if bucketDate.Valid {
			date, err := time.Parse(time.DateOnly, bucketDate.String)
			index := int(date.Sub(start).Hours() / 24)
			if err != nil || index < 0 || index >= filter.Days {
				continue
			}
			bucket.Date = bucketDate.String
			switch {
			case bucket.Failed > 0:
				bucket.Status = StatusUnavailable
			case bucket.Degraded > 0:
				bucket.Status = StatusDegraded
			case bucket.Passed > 0 && bucket.Unknown == 0:
				bucket.Status = StatusOperational
			default:
				bucket.Status = StatusUnknown
			}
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
		item := &items[i]
		var successes, conclusive int
		for _, bucket := range item.Days {
			known := bucket.Passed + bucket.Degraded + bucket.Failed
			if known != 0 {
				item.CoveredDays++
			}
			conclusive += known
			successes += bucket.Passed + bucket.Degraded
		}
		if conclusive > 0 {
			rate := 100 * float64(successes) / float64(conclusive)
			item.CheckSuccessRate = &rate
		}
	}
	return items, limited, nil
}
