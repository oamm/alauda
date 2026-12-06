package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type RetentionDataset struct {
	Key        string `json:"datasetKey"`
	Name       string `json:"name"`
	Strategy   string `json:"cleanupStrategy"`
	Protection string `json:"protection"`
	table      string
	date       string
	predicate  string
	hours      int
}

const protectRaw = `NOT EXISTS(SELECT 1 FROM incidents i WHERE i.resolution_evidence_health_result_id=hr.id)
 AND NOT EXISTS(SELECT 1 FROM health_checks hc WHERE hc.id=hr.health_check_id AND hc.enabled=1 AND hc.deleted_at IS NULL
 AND hr.id=(SELECT latest.id FROM health_results latest WHERE latest.health_check_id=hc.id ORDER BY julianday(latest.timestamp) DESC, latest.id DESC LIMIT 1))`

var retentionDatasets = []RetentionDataset{
	{"health-executions", "Health executions", "AggregateAndPurge", "Latest active check results and incident evidence are kept. Removed executions are merged into UTC hourly and daily aggregates.", "health_results", "julianday(hr.timestamp)", protectRaw, 720},
	{"health-hourly", "Hourly health aggregates", "RollupAndPurge", "Hourly counts must be covered by the corresponding UTC daily aggregate.", "health_aggregate_hourly", "hr.bucket_us", "1=1", 2160},
	{"health-daily", "Daily health aggregates", "Purge", "UTC daily buckets are deleted independently of current health state.", "health_aggregate_daily", "hr.bucket_us", "NOT EXISTS(SELECT 1 FROM health_aggregate_hourly h WHERE h.health_check_id=hr.health_check_id AND h.bucket_us>=hr.bucket_us AND h.bucket_us<hr.bucket_us+86400000000)", 8760},
	{"application-observations", "Application health observations", "Purge", "Only expired reports older than the configured retention window are eligible.", "reported_health", "hr.expires_at_us", "1=1", 720},
	{"operational-events", "Operational events", "Purge", "Only known operational event resource types are eligible. Administrative audit entries are stored separately.", "events", "julianday(hr.timestamp)", "LOWER(hr.resource_type) IN ('service','deployment','instance','endpoint','health_check','incident','environment')", 2160},
	{"resolved-incidents", "Resolved incidents", "ProtectedPurge", "Open incidents and resolved incidents referenced by alert attempts are kept.", "incidents", "julianday(hr.resolved_at)", "hr.state='INCIDENT_STATE_RESOLVED' AND NOT EXISTS(SELECT 1 FROM alert_attempts a WHERE a.incident_id=hr.id)", 8760},
	{"security-audit", "Security audit", "Preserve", "Administrative audit is retained indefinitely.", "audit_logs", "julianday(hr.timestamp)", "1=0", 0},
}

type RetentionPolicy struct {
	RetentionDataset
	Hours       int        `json:"retentionHours"`
	Enabled     bool       `json:"cleanupEnabled"`
	Version     int64      `json:"version"`
	UpdatedAt   string     `json:"updatedAtUtc"`
	UpdatedBy   string     `json:"updatedBy"`
	LastCleanup *time.Time `json:"lastCleanupAtUtc,omitempty"`
}

type RetentionChange struct {
	Hours     int    `json:"retentionHours"`
	Enabled   bool   `json:"cleanupEnabled"`
	Version   int64  `json:"version"`
	Reason    string `json:"reason"`
	Confirmed bool   `json:"confirmed"`
}

type RetentionImpact struct {
	Receipt            string          `json:"previewReceipt,omitempty"`
	Current            RetentionPolicy `json:"current"`
	Proposed           RetentionChange `json:"proposed"`
	CalculatedAt       time.Time       `json:"calculatedAtUtc"`
	Cutoff             *time.Time      `json:"cutoffUtc"`
	Eligible           int             `json:"eligibleRecords"`
	Protected          int             `json:"protectedRecords"`
	PendingAggregation int             `json:"pendingAggregation"`
	AtLeast            bool            `json:"atLeast"`
	OldestAffected     *time.Time      `json:"oldestAffectedUtc"`
	OldestRetained     *time.Time      `json:"oldestRetainedUtc"`
}

func retentionDataset(key string) (RetentionDataset, error) {
	for _, definition := range retentionDatasets {
		if definition.Key == key {
			return definition, nil
		}
	}
	return RetentionDataset{}, sql.ErrNoRows
}

func (d *Database) InitializeRetention(ctx context.Context, legacyHours int) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE cleanup_schedule SET preview_key=? WHERE id=1 AND preview_key=''", uuid.NewString()+uuid.NewString()); err != nil {
		return err
	}
	if legacyHours == 0 {
		var previous bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM health_results)").Scan(&previous); err != nil {
			return err
		}
		if previous {
			legacyHours = 24
		}
	}

	for _, definition := range retentionDatasets {
		hours := definition.hours
		if definition.Key == "health-executions" && legacyHours > 0 {
			hours = legacyHours
		}
		if definition.Key == "health-hourly" || definition.Key == "health-daily" {
			hours = max(hours, legacyHours)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		res, err := tx.ExecContext(ctx, `INSERT INTO retention_policies(dataset,version,hours,cleanup_enabled,updated_at,updated_by)
 VALUES(?,1,?,FALSE,?,'system') ON CONFLICT(dataset) DO NOTHING`, definition.Key, hours, now)
		if err != nil {
			return err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if added > 0 && definition.Key == "health-executions" && legacyHours > 0 {
			if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "retention.migrate", "retention_policy", definition.Key, "Preserve the deployment's previous health result retention period.", "success", map[string]int{"resultRetentionHours": legacyHours}, map[string]any{"retentionHours": hours, "cleanupEnabled": false}); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func readRetention(ctx context.Context, q rowQuerier, definition RetentionDataset) (RetentionPolicy, error) {
	p := RetentionPolicy{RetentionDataset: definition}
	var last sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT hours,cleanup_enabled,version,updated_at,updated_by,
 (SELECT MAX(finished_us) FROM cleanup_executions WHERE dataset=p.dataset AND status IN ('Completed','Partially completed'))
 FROM retention_policies p WHERE dataset=?`, definition.Key).Scan(&p.Hours, &p.Enabled, &p.Version, &p.UpdatedAt, &p.UpdatedBy, &last)
	if last.Valid {
		at := time.UnixMicro(last.Int64).UTC()
		p.LastCleanup = &at
	}
	return p, err
}

type databaseRows struct{ db *Database }

func (q databaseRows) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return q.db.QueryRow(ctx, query, args...)
}

func (d *Database) Retention(ctx context.Context, key string) (RetentionPolicy, error) {
	def, err := retentionDataset(key)
	if err != nil {
		return RetentionPolicy{}, err
	}
	return readRetention(ctx, databaseRows{d}, def)
}

func (d *Database) ListRetention(ctx context.Context) ([]RetentionPolicy, error) {
	policies := make([]RetentionPolicy, 0, len(retentionDatasets))
	for _, def := range retentionDatasets {
		p, err := readRetention(ctx, databaseRows{d}, def)
		if err != nil {
			return nil, err
		}
		policies = append(policies, p)
	}
	return policies, nil
}

func lockCleanup(ctx context.Context, tx *Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE cleanup_schedule SET version=version WHERE id=1")
	return err
}

func (d *Database) SaveRetention(ctx context.Context, actor AdminActor, key string, change RetentionChange, canActivate bool) (RetentionPolicy, error) {
	def, err := retentionDataset(key)
	if err != nil {
		return RetentionPolicy{}, err
	}
	if def.Strategy == "Preserve" {
		return RetentionPolicy{}, ErrAdminProtected
	}
	change.Reason = strings.TrimSpace(change.Reason)
	if change.Reason == "" || len(change.Reason) > 1000 {
		return RetentionPolicy{}, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return RetentionPolicy{}, err
	}
	defer tx.Rollback()
	if err = lockCleanup(ctx, tx); err != nil {
		return RetentionPolicy{}, err
	}
	before, err := readRetention(ctx, tx, def)
	if err != nil {
		return before, err
	}
	if change.Version != before.Version {
		return before, ErrAdminConflict
	}
	if change.Enabled != before.Enabled && !canActivate {
		return before, ErrAdminPermission
	}
	if (change.Enabled && !before.Enabled || change.Hours > 0 && (before.Hours == 0 || before.Hours > change.Hours)) && !change.Confirmed {
		return before, ErrAdminInvalid
	}
	if err = validateRetention(ctx, tx, key, change); err != nil {
		return before, err
	}
	after := before
	after.Version++
	after.Hours, after.Enabled, after.UpdatedAt, after.UpdatedBy = change.Hours, change.Enabled, time.Now().UTC().Format(time.RFC3339Nano), actor.Name
	if _, err = tx.ExecContext(ctx, "UPDATE retention_policies SET hours=?,cleanup_enabled=?,version=?,updated_at=?,updated_by=? WHERE dataset=?", after.Hours, after.Enabled, after.Version, after.UpdatedAt, after.UpdatedBy, key); err != nil {
		return before, err
	}
	if err = adminAudit(ctx, tx, actor, "retention.update", "retention_policy", key, change.Reason, "success", before, after); err != nil {
		return before, err
	}
	return after, tx.Commit()
}

func validateRetention(ctx context.Context, q rowQuerier, key string, change RetentionChange) error {
	if change.Hours < 0 || change.Hours > 87600 || change.Hours == 0 && change.Enabled {
		return ErrAdminInvalid
	}
	if !strings.HasPrefix(key, "health-") {
		return nil
	}
	previous := 0
	for _, k := range []string{"health-executions", "health-hourly", "health-daily"} {
		hours := change.Hours
		if k != key {
			if err := q.QueryRowContext(ctx, "SELECT hours FROM retention_policies WHERE dataset=?", k).Scan(&hours); err != nil {
				return err
			}
		}
		if hours == 0 {
			hours = 87601
		}
		if hours < previous {
			return fmt.Errorf("%w Daily retention must cover hourly retention, and hourly retention must cover individual executions.", ErrAdminInvalid)
		}
		previous = hours
	}
	return nil
}

func (d *Database) PreviewRetention(ctx context.Context, key string, change RetentionChange) (RetentionImpact, error) {
	p, err := d.Retention(ctx, key)
	result := RetentionImpact{Current: p, Proposed: change, CalculatedAt: time.Now().UTC()}
	if err != nil {
		return result, err
	}
	if p.Strategy == "Preserve" {
		return result, nil
	}
	if err = validateRetention(ctx, databaseRows{d}, key, change); err != nil {
		return result, err
	}
	if change.Hours == 0 {
		return result, nil
	}
	cutoff := retentionCutoff(p.RetentionDataset, result.CalculatedAt, change.Hours)
	result.Cutoff = &cutoff
	date, arg := retentionDate(p.RetentionDataset, cutoff)
	const capRows = 10000
	var total int
	// Select a bounded chronological sample first. This keeps the estimate
	// bounded even when nearly every old record is eligible (or protected).
	sample := "SELECT hr.* FROM " + p.table + " hr WHERE " + p.date + " < " + date + " ORDER BY " + p.date + " LIMIT ?"
	query := "SELECT COUNT(*), COALESCE(SUM(CASE WHEN (" + p.predicate + ") THEN 1 ELSE 0 END),0) FROM (" + sample + ") hr"
	if err = d.QueryRow(ctx, query, arg, capRows+1).Scan(&total, &result.Eligible); err != nil {
		return result, err
	}
	result.Protected = total - result.Eligible
	result.AtLeast = total > capRows
	if key == "health-executions" {
		result.PendingAggregation = result.Eligible
	}
	if !result.AtLeast {
		result.OldestAffected, err = d.retentionBound(ctx, p.RetentionDataset, p.date+" < "+date+" AND ("+p.predicate+")", arg)
		if err != nil {
			return result, err
		}
		result.OldestRetained, err = d.retentionBound(ctx, p.RetentionDataset, "("+p.date+" >= "+date+" OR NOT ("+p.predicate+"))", arg)
	}

	return result, err
}

func (d *Database) retentionBound(ctx context.Context, def RetentionDataset, predicate string, args ...any) (*time.Time, error) {
	query := "SELECT " + strings.TrimSuffix(strings.TrimPrefix(def.date, "julianday("), ")") + " FROM " + def.table + " hr WHERE " + predicate + " ORDER BY " + def.date + " ASC LIMIT 1"
	var at time.Time
	var err error
	if strings.HasSuffix(def.date, "_us") {
		var micros int64
		err = d.QueryRow(ctx, query, args...).Scan(&micros)
		at = time.UnixMicro(micros).UTC()
	} else {
		var raw sql.NullString
		err = d.QueryRow(ctx, query, args...).Scan(&raw)
		if err == nil && !raw.Valid {
			return nil, nil
		}
		at, _ = time.Parse(time.RFC3339Nano, raw.String)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || at.IsZero() {
		return nil, err
	}
	return &at, err
}

func retentionDate(def RetentionDataset, cutoff time.Time) (string, any) {
	if strings.HasSuffix(def.date, "_us") {
		return "?", cutoff.UnixMicro()
	}
	return "julianday(?)", cutoff.UTC().Format(time.RFC3339Nano)
}

func retentionCutoff(def RetentionDataset, now time.Time, hours int) time.Time {
	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	switch def.Key {
	case "health-hourly", "health-executions":
		return cutoff.Truncate(time.Hour)
	case "health-daily":
		return cutoff.Truncate(24 * time.Hour)
	}
	return cutoff
}
