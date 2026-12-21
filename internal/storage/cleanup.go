package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
)

type CleanupSchedule struct {
	Version      int64 `json:"version"`
	Enabled      bool  `json:"enabled"`
	Hour         int   `json:"hour"`
	Minute       int   `json:"minute"`
	IntervalDays int   `json:"intervalDays"`
	BatchSize    int   `json:"batchSize"`
	MaxSeconds   int   `json:"maxSeconds"`
	NextRun      int64 `json:"nextRunUs"`
}

type ScheduleChange struct {
	CleanupSchedule
	Reason    string `json:"reason"`
	Confirmed bool   `json:"confirmed"`
}

type CleanupExecution struct {
	ID              string `json:"id"`
	Dataset         string `json:"datasetKey"`
	Trigger         string `json:"trigger"`
	RequestedBy     string `json:"requestedBy"`
	CorrelationID   string `json:"correlationId"`
	PolicyVersion   int64  `json:"policyVersion"`
	ScheduleVersion int64  `json:"scheduleVersion"`
	Cutoff          int64  `json:"cutoffUs"`
	Created         int64  `json:"createdUs"`
	Started         int64  `json:"startedUs"`
	Finished        int64  `json:"finishedUs"`
	Batches         int    `json:"batches"`
	Deleted         int64  `json:"deleted"`
	Protected       *int64 `json:"protected"`
	Eligible        *int64 `json:"eligible"`
	Status          string `json:"status"`
	Detail          string `json:"detail"`
}

const cleanupFields = "id,dataset,trigger_type,requested_by,correlation_id,policy_version,schedule_version,cutoff_us,created_us,started_us,finished_us,batches,deleted,protected,eligible,status,detail"

func scanCleanup(row scanner) (CleanupExecution, error) {
	var x CleanupExecution
	err := row.Scan(&x.ID, &x.Dataset, &x.Trigger, &x.RequestedBy, &x.CorrelationID, &x.PolicyVersion, &x.ScheduleVersion, &x.Cutoff, &x.Created, &x.Started, &x.Finished, &x.Batches, &x.Deleted, &x.Protected, &x.Eligible, &x.Status, &x.Detail)
	return x, err
}

func (d *Database) CleanupHistory(ctx context.Context, limit, offset int) ([]CleanupExecution, error) {
	rows, err := d.Query(ctx, "SELECT "+cleanupFields+" FROM cleanup_executions ORDER BY created_us DESC,id DESC LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CleanupExecution{}
	for rows.Next() {
		x, err := scanCleanup(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	return items, rows.Err()
}

func (d *Database) CleanupExecution(ctx context.Context, id string) (CleanupExecution, error) {
	return scanCleanup(d.QueryRow(ctx, "SELECT "+cleanupFields+" FROM cleanup_executions WHERE id=?", id))
}

func (d *Database) CleanupStatus(ctx context.Context) (string, *CleanupExecution, error) {
	var running, pending bool
	if err := d.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cleanup_executions WHERE status='Running'),EXISTS(SELECT 1 FROM cleanup_executions WHERE status='Pending')`).Scan(&running, &pending); err != nil {
		return "", nil, err
	}
	status := "Idle"
	if running {
		status = "Running"
	} else if pending {
		status = "Pending"
	}
	latest, err := scanCleanup(d.QueryRow(ctx, "SELECT "+cleanupFields+" FROM cleanup_executions WHERE finished_us>0 ORDER BY finished_us DESC LIMIT 1"))
	if errors.Is(err, sql.ErrNoRows) {
		return status, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return status, &latest, nil
}

func readSchedule(ctx context.Context, q rowQuerier) (CleanupSchedule, error) {
	var s CleanupSchedule
	err := q.QueryRowContext(ctx, `SELECT version,enabled,hour,minute,interval_days,batch_size,max_seconds,next_run_us FROM cleanup_schedule WHERE id=1`).Scan(&s.Version, &s.Enabled, &s.Hour, &s.Minute, &s.IntervalDays, &s.BatchSize, &s.MaxSeconds, &s.NextRun)
	return s, err
}

func (d *Database) CleanupSchedule(ctx context.Context) (CleanupSchedule, error) {
	return readSchedule(ctx, databaseRows{d})
}

func (s CleanupSchedule) next(now time.Time) int64 {
	at := now.UTC().Truncate(24 * time.Hour).Add(time.Duration(s.Hour)*time.Hour + time.Duration(s.Minute)*time.Minute)
	if !at.After(now) {
		at = at.AddDate(0, 0, s.IntervalDays)
	}
	return at.UnixMicro()
}

func (d *Database) SaveCleanupSchedule(ctx context.Context, actor AdminActor, change ScheduleChange) (CleanupSchedule, error) {
	s := change.CleanupSchedule
	reason := strings.TrimSpace(change.Reason)
	if reason == "" || len(reason) > 1000 || s.Hour < 0 || s.Hour > 23 || s.Minute < 0 || s.Minute > 59 || s.IntervalDays < 1 || s.IntervalDays > 30 || s.BatchSize < 1 || s.BatchSize > 5000 || s.MaxSeconds < 5 || s.MaxSeconds > 1800 {
		return s, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if err = lockCleanup(ctx, tx); err != nil {
		return s, err
	}
	before, err := readSchedule(ctx, tx)
	if err != nil {
		return s, err
	}
	if before.Version != s.Version {
		return s, ErrAdminConflict
	}
	if s.Enabled && !before.Enabled && !change.Confirmed {
		return s, ErrAdminInvalid
	}
	s.Version++
	s.NextRun = 0
	if s.Enabled {
		s.NextRun = s.next(time.Now())
	}
	_, err = tx.ExecContext(ctx, `UPDATE cleanup_schedule SET version=?,enabled=?,hour=?,minute=?,interval_days=?,batch_size=?,max_seconds=?,next_run_us=? WHERE id=1`, s.Version, s.Enabled, s.Hour, s.Minute, s.IntervalDays, s.BatchSize, s.MaxSeconds, s.NextRun)
	if err != nil {
		return s, err
	}
	if err = adminAudit(ctx, tx, actor, "cleanup.schedule", "cleanup_schedule", "global", reason, "success", before, s); err != nil {
		return s, err
	}
	return s, tx.Commit()
}

type CleanupSelection struct {
	Receipt string `json:"previewReceipt"`
	Dataset string `json:"datasetKey"`
	Version int64  `json:"version"`
}
type CleanupRequest struct {
	Datasets        []CleanupSelection `json:"datasets"`
	ScheduleVersion int64              `json:"scheduleVersion"`
	Confirmed       bool               `json:"confirmed"`
	Reason          string             `json:"reason"`
}

func (d *Database) QueueCleanup(ctx context.Context, actor AdminActor, request CleanupRequest) ([]CleanupExecution, error) {
	if !request.Confirmed || strings.TrimSpace(request.Reason) == "" || len(request.Reason) > 1000 || len(request.Datasets) == 0 || len(request.Datasets) > len(retentionDatasets) {
		return nil, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockCleanup(ctx, tx); err != nil {
		return nil, err
	}
	schedule, err := readSchedule(ctx, tx)
	if err != nil {
		return nil, err
	}
	if schedule.Version != request.ScheduleVersion {
		return nil, ErrAdminConflict
	}
	if !schedule.Enabled {
		return nil, ErrAdminProtected
	}
	items := make([]CleanupExecution, 0, len(request.Datasets))
	now := time.Now().UTC()
	for _, selected := range request.Datasets {
		def, err := retentionDataset(selected.Dataset)
		if err != nil {
			return nil, err
		}
		p, err := readRetention(ctx, tx, def)
		if err != nil {
			return nil, err
		}
		if p.Version != selected.Version {
			return nil, ErrAdminConflict
		}
		if !p.Enabled || p.Hours == 0 || def.Strategy == "Preserve" {
			return nil, ErrAdminProtected
		}
		previewAt, err := verifyPreviewReceipt(ctx, tx, actor, p, selected.Receipt, now)
		if err != nil {
			return nil, err
		}
		x, added, err := queueCleanup(ctx, tx, p, schedule, actor, "Manual", now, previewAt)
		if err != nil {
			return nil, err
		}
		if !added {
			return nil, ErrAdminConflict
		}
		if err = adminAudit(ctx, tx, actor, "cleanup.queue", "cleanup_execution", x.ID, request.Reason, "success", nil, x); err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	return items, tx.Commit()
}

func queueCleanup(ctx context.Context, tx *Tx, p RetentionPolicy, s CleanupSchedule, actor AdminActor, trigger string, now, cutoffBase time.Time) (CleanupExecution, bool, error) {
	x := CleanupExecution{ID: uuid.NewString(), Dataset: p.Key, Trigger: trigger, RequestedBy: actor.Name, CorrelationID: actor.CorrelationID, PolicyVersion: p.Version, ScheduleVersion: s.Version, Cutoff: retentionCutoff(p.RetentionDataset, cutoffBase, p.Hours).UnixMicro(), Created: now.UnixMicro(), Status: "Pending"}
	if x.CorrelationID == "" {
		x.CorrelationID = uuid.NewString()
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO cleanup_executions(id,dataset,trigger_type,requested_by,correlation_id,policy_version,schedule_version,cutoff_us,created_us,status)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, x.ID, x.Dataset, x.Trigger, x.RequestedBy, x.CorrelationID, x.PolicyVersion, x.ScheduleVersion, x.Cutoff, x.Created, x.Status)
	if err != nil {
		return x, false, err
	}
	n, err := res.RowsAffected()
	return x, n > 0, err
}

// RunRetention advances persisted work. A short-lived lock on the schedule row
// coordinates instances and serializes each batch with configuration changes.
func (d *Database) RunRetention(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			batchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			more, execution, err := d.cleanupStep(batchCtx)
			cancel()
			delay := 15 * time.Second
			if err != nil && ctx.Err() == nil {
				slog.Warn("Retention batch rolled back", "dataset", execution.Dataset, "execution", execution.ID)
				if execution.ID != "" {
					finalizeCtx, done := context.WithTimeout(ctx, 5*time.Second)
					if endErr := d.failCleanup(finalizeCtx, execution); endErr != nil {
						slog.Warn("Could not record cleanup failure", "execution", execution.ID)
					}
					done()
				}
			} else if more {
				delay = 100 * time.Millisecond
			}
			timer.Reset(delay)
		}
	}
}

func (d *Database) cleanupStep(ctx context.Context) (bool, CleanupExecution, error) {
	var work bool
	if err := d.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cleanup_schedule WHERE id=1 AND enabled=TRUE AND next_run_us<=?)
		OR EXISTS(SELECT 1 FROM cleanup_executions WHERE status IN ('Pending','Running'))`, time.Now().UTC().UnixMicro()).Scan(&work); err != nil || !work {
		return false, CleanupExecution{}, err
	}
	// Multiple replicas can see the same work. The locked transaction below
	// rechecks scheduling, policy and execution state before any mutation.
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return false, CleanupExecution{}, err
	}
	defer tx.Rollback()
	if err = lockCleanup(ctx, tx); err != nil {
		return false, CleanupExecution{}, err
	}
	s, err := readSchedule(ctx, tx)
	if err != nil {
		return false, CleanupExecution{}, err
	}
	now := time.Now().UTC()
	if s.Enabled && s.NextRun <= now.UnixMicro() {
		for _, def := range retentionDatasets {
			p, err := readRetention(ctx, tx, def)
			if err != nil {
				return false, CleanupExecution{}, err
			}
			if p.Enabled && p.Hours > 0 && def.Strategy != "Preserve" {
				x, added, err := queueCleanup(ctx, tx, p, s, AdminActor{Name: "scheduler"}, "Scheduled", now, now)
				if err != nil {
					return false, x, err
				}
				if added {
					actor := AdminActor{Name: x.RequestedBy, CorrelationID: x.CorrelationID}
					if err = adminAudit(ctx, tx, actor, "cleanup.queue", "cleanup_execution", x.ID, "Scheduled cleanup.", "success", nil, x); err != nil {
						return false, x, err
					}
				}
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE cleanup_schedule SET next_run_us=? WHERE id=1", now.Truncate(24*time.Hour).AddDate(0, 0, s.IntervalDays).Add(time.Duration(s.Hour)*time.Hour+time.Duration(s.Minute)*time.Minute).UnixMicro()); err != nil {
			return false, CleanupExecution{}, err
		}
	}
	x, err := scanCleanup(tx.QueryRowContext(ctx, `SELECT `+cleanupFields+` FROM cleanup_executions WHERE status IN ('Pending','Running') ORDER BY CASE WHEN status='Running' THEN 0 ELSE 1 END,created_us,
 CASE dataset WHEN 'health-executions' THEN 0 WHEN 'health-hourly' THEN 1 WHEN 'health-daily' THEN 2 ELSE 3 END,id LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return false, x, tx.Commit()
	}
	if err != nil {
		return false, x, err
	}
	def, err := retentionDataset(x.Dataset)
	if err != nil {
		return false, x, err
	}
	p, err := readRetention(ctx, tx, def)
	if err != nil {
		return false, x, err
	}
	if !s.Enabled || s.Version != x.ScheduleVersion || !p.Enabled || p.Version != x.PolicyVersion || p.Hours <= 0 || def.Strategy == "Preserve" {
		status := "Skipped"
		if x.Started > 0 {
			status = "Cancelled"
		}
		if err = finishCleanup(ctx, tx, x, status, "The effective cleanup configuration changed.", now); err != nil {
			return false, x, err
		}
		return true, x, tx.Commit()
	}
	if x.Started == 0 {
		x.Started = now.UnixMicro()
		if _, err = tx.ExecContext(ctx, "UPDATE cleanup_executions SET started_us=?,status='Running' WHERE id=?", x.Started, x.ID); err != nil {
			return false, x, err
		}
		// Commit the start before a batch so restart and failure reporting use the same job.
		return true, x, tx.Commit()
	}
	deadline := time.UnixMicro(x.Started).Add(time.Duration(s.MaxSeconds) * time.Second)
	if !now.Before(deadline) {
		if err = finishCleanup(ctx, tx, x, "Partially completed", "Execution time limit reached.", now); err != nil {
			return false, x, err
		}
		return true, x, tx.Commit()
	}
	batchCtx, cancelBatch := context.WithDeadline(ctx, deadline)
	defer cancelBatch()
	n, err := cleanupBatch(batchCtx, tx, def, time.UnixMicro(x.Cutoff), s.BatchSize)
	if err != nil {
		return false, x, err
	}
	if n > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE cleanup_executions SET batches=batches+1,deleted=deleted+? WHERE id=?", n, x.ID)
		if err != nil {
			return false, x, err
		}
		x.Batches++
		x.Deleted += n
	}
	if n < int64(s.BatchSize) {
		date, arg := retentionDate(def, time.UnixMicro(x.Cutoff))
		var protected int64
		query := "SELECT COUNT(*) FROM (SELECT 1 FROM " + def.table + " hr WHERE " + def.date + " < " + date + " AND NOT (" + def.predicate + ") LIMIT 10001) protected_sample"
		if err = tx.QueryRowContext(ctx, query, arg).Scan(&protected); err != nil {
			return false, x, err
		}
		if protected <= 10000 {
			x.Protected = &protected
		}
		x.Eligible = &x.Deleted
		if err = finishCleanup(ctx, tx, x, "Completed", "", time.Now()); err != nil {
			return false, x, err
		}
	}
	return true, x, tx.Commit()
}

func finishCleanup(ctx context.Context, tx *Tx, x CleanupExecution, status, detail string, now time.Time) error {
	x.Status, x.Detail, x.Finished = status, detail, now.UnixMicro()
	if _, err := tx.ExecContext(ctx, "UPDATE cleanup_executions SET status=?,detail=?,finished_us=?,protected=?,eligible=? WHERE id=?", x.Status, x.Detail, x.Finished, x.Protected, x.Eligible, x.ID); err != nil {
		return err
	}
	actor := AdminActor{Name: x.RequestedBy, CorrelationID: x.CorrelationID}
	return adminAudit(ctx, tx, actor, "cleanup.finish", "cleanup_execution", x.ID, detail, status, nil, x)
}

func (d *Database) failCleanup(ctx context.Context, failed CleanupExecution) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockCleanup(ctx, tx); err != nil {
		return err
	}
	x, err := scanCleanup(tx.QueryRowContext(ctx, "SELECT "+cleanupFields+" FROM cleanup_executions WHERE id=?", failed.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if x.Status != "Running" || x.Batches != failed.Batches {
		return nil
	}
	status := "Failed"
	if x.Deleted > 0 {
		status = "Partially completed"
	}
	if err = finishCleanup(ctx, tx, x, status, "A cleanup batch failed and was rolled back.", time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

type healthBucket struct {
	check string
	start int64
}
type healthCounts struct{ passed, failed, blocked, unknown, cancelled, latency, count int64 }

func cleanupBatch(ctx context.Context, tx *Tx, def RetentionDataset, cutoff time.Time, limit int) (int64, error) {
	date, arg := retentionDate(def, cutoff)
	if def.Key == "application-observations" {
		const key = "application_key_id,reporter_instance_id,target_service_id,check_name"
		res, err := tx.ExecContext(ctx, "DELETE FROM reported_health WHERE expires_at_us<? AND ("+key+") IN (SELECT "+key+" FROM reported_health WHERE expires_at_us<? ORDER BY expires_at_us,"+key+" LIMIT ?)", arg, arg, limit)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	fields, key := "hr.id", "hr.id"
	switch def.Key {
	case "health-executions":
		fields = "hr.id,hr.health_check_id,hr.timestamp,hr.success,hr.metadata"
	case "health-hourly", "health-daily":
		fields, key = "hr.health_check_id,hr.bucket_us", "hr.health_check_id"
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+fields+" FROM "+def.table+" hr WHERE "+def.date+" < "+date+" AND ("+def.predicate+") ORDER BY "+def.date+","+key+" LIMIT ?", arg, limit)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, limit)
	buckets := make([]healthBucket, 0, limit)
	hourly, daily := map[healthBucket]healthCounts{}, map[healthBucket]healthCounts{}
	for rows.Next() {
		var id string
		switch def.Key {
		case "health-executions":
			var check, at, meta string
			var success bool
			err = rows.Scan(&id, &check, &at, &success, &meta)
			if err == nil {
				var timestamp time.Time
				timestamp, err = time.Parse(time.RFC3339Nano, at)
				if err == nil {
					err = accumulateHealth(hourly, daily, check, timestamp, success, meta)
					ids = append(ids, id)
				}
			}
		case "health-hourly", "health-daily":
			var b healthBucket
			err = rows.Scan(&b.check, &b.start)
			buckets = append(buckets, b)
		default:
			err = rows.Scan(&id)
			ids = append(ids, id)
		}
		if err != nil {
			rows.Close()
			return 0, err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	for _, part := range []struct {
		table  string
		counts map[healthBucket]healthCounts
	}{{"health_aggregate_hourly", hourly}, {"health_aggregate_daily", daily}} {
		if err = upsertHealthBuckets(ctx, tx, part.table, part.counts); err != nil {
			return 0, err
		}
	}
	var deleted int64
	for i := 0; i < len(ids); i += 250 {
		part := ids[i:min(i+250, len(ids))]
		args := make([]any, len(part))
		for j, id := range part {
			args[j] = id
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM "+def.table+" AS hr WHERE hr.id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")+") AND ("+def.predicate+")", args...)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n != int64(len(part)) {
			return 0, errors.New("cleanup candidates changed before deletion")
		}
		deleted += n
	}
	for _, b := range buckets {
		if def.Key == "health-hourly" {
			var covered bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_aggregate_hourly h JOIN health_aggregate_daily d
 ON d.health_check_id=h.health_check_id AND d.bucket_us=? WHERE h.health_check_id=? AND h.bucket_us=?
 AND d.passed>=h.passed AND d.failed>=h.failed AND d.blocked>=h.blocked AND d.unknown_count>=h.unknown_count
 AND d.cancelled>=h.cancelled AND d.latency_sum>=h.latency_sum AND d.latency_count>=h.latency_count)`, time.UnixMicro(b.start).UTC().Truncate(24*time.Hour).UnixMicro(), b.check, b.start).Scan(&covered)
			if err != nil {
				return 0, err
			}
			if !covered {
				return 0, errors.New("hourly aggregate is missing daily coverage")
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+def.table+" WHERE health_check_id=? AND bucket_us=?", b.check, b.start); err != nil {
			return 0, err
		}
		deleted++
	}
	return deleted, nil
}

func upsertHealthBuckets(ctx context.Context, tx *Tx, table string, counts map[healthBucket]healthCounts) error {
	for key, c := range counts {
		sql := fmt.Sprintf(`INSERT INTO %s(health_check_id,bucket_us,passed,failed,blocked,unknown_count,cancelled,latency_sum,latency_count)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(health_check_id,bucket_us) DO UPDATE SET
 passed=%[1]s.passed+excluded.passed,failed=%[1]s.failed+excluded.failed,blocked=%[1]s.blocked+excluded.blocked,
 unknown_count=%[1]s.unknown_count+excluded.unknown_count,cancelled=%[1]s.cancelled+excluded.cancelled,
 latency_sum=%[1]s.latency_sum+excluded.latency_sum,latency_count=%[1]s.latency_count+excluded.latency_count`, table)
		if _, err := tx.ExecContext(ctx, sql, key.check, key.start, c.passed, c.failed, c.blocked, c.unknown, c.cancelled, c.latency, c.count); err != nil {
			return err
		}
	}
	return nil
}

func accumulateHealth(hourly, daily map[healthBucket]healthCounts, check string, at time.Time, success bool, metadata string) error {
	var m struct {
		Status     string `json:"status"`
		Reason     string `json:"reasonCode"`
		Diagnostic string `json:"diagnostics"`
		Outcome    string `json:"checkOutcome"`
	}
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return err
	}
	var diagnostic struct {
		NetworkLatency *int64 `json:"networkLatencyMs"`
	}
	if len(m.Diagnostic) > 0 {
		_ = json.Unmarshal([]byte(m.Diagnostic), &diagnostic)
	}
	for _, target := range []struct {
		buckets map[healthBucket]healthCounts
		width   time.Duration
	}{{hourly, time.Hour}, {daily, 24 * time.Hour}} {
		b := healthBucket{check, at.UTC().Truncate(target.width).UnixMicro()}
		c := target.buckets[b]
		switch {
		case m.Reason == "ExecutionCancelled":
			c.cancelled++
		case m.Outcome == "Passed":
			c.passed++
		case m.Outcome == "Failed":
			c.failed++
		case m.Outcome == "Unknown" || m.Outcome == "NotExecuted":
			c.unknown++
		case m.Outcome == "Blocked" || m.Reason == "PolicyDenied" || m.Reason == "AgentUnavailable" || m.Reason == "ExecutionCapacity" || m.Reason == "AuthenticationRequired":
			c.blocked++
		case success:
			c.passed++
		case m.Status == "Unknown":
			c.unknown++
		default:
			c.failed++
		}
		if diagnostic.NetworkLatency != nil && *diagnostic.NetworkLatency >= 0 {
			c.latency += *diagnostic.NetworkLatency
			c.count++
		}
		target.buckets[b] = c
	}
	return nil
}
