package agentstate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
)

const (
	maxPending                = 256
	maxExecutionReceipts      = 4096
	executionReceiptRetention = 24 * time.Hour
)

var ErrOutboxFull = errors.New("Agent result outbox is full")
var ErrInvalidSchedule = errors.New("Invalid or superseded Agent configuration")

type Store struct{ db *sql.DB }

type Work struct {
	Schedule agentwire.Schedule
	Check    agentwire.ScheduledCheck
	ID       string
	Started  int64
}

func Open(path string) (*Store, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err = f.Close(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("Unsafe Agent database")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(absolute)
	if runtime.GOOS == "windows" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath,
		RawQuery: "_busy_timeout=3000&_txlock=immediate&_journal_mode=DELETE&_synchronous=FULL"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) initialize() error {
	if _, err := s.db.Exec("PRAGMA max_page_count=4096"); err != nil {
		return err
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > 2 {
		return errors.New("Unsupported Agent storage schema")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 0 {
		if _, err := tx.Exec(`
			CREATE TABLE schedule(slot INTEGER PRIMARY KEY CHECK(slot=1),agent TEXT NOT NULL,document TEXT NOT NULL,suspended INTEGER NOT NULL DEFAULT 0);
			CREATE TABLE due(check_id TEXT PRIMARY KEY,revision TEXT NOT NULL,at_ms INTEGER NOT NULL);
			CREATE TABLE outbox(id TEXT PRIMARY KEY,agent TEXT NOT NULL,started INTEGER NOT NULL,result TEXT NOT NULL DEFAULT '');
			CREATE INDEX outbox_delivery ON outbox(agent,started);
			CREATE TABLE counters(agent TEXT PRIMARY KEY,gaps INTEGER NOT NULL DEFAULT 0,last_delivery INTEGER NOT NULL DEFAULT 0);
			PRAGMA user_version=1;
		`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(`
			CREATE TABLE execution_receipts(agent TEXT NOT NULL,id TEXT NOT NULL,at_ms INTEGER NOT NULL,PRIMARY KEY(agent,id));
			CREATE INDEX execution_receipt_age ON execution_receipts(at_ms);
			PRAGMA user_version=2;
		`); err != nil {
			return err
		}
	}
	// A reserved execution without a result is an explicit gap after restart.
	if _, err := tx.Exec(`INSERT INTO counters(agent,gaps) SELECT agent,COUNT(*) FROM outbox WHERE result='' GROUP BY agent
		ON CONFLICT(agent) DO UPDATE SET gaps=counters.gaps+excluded.gaps;
		DELETE FROM outbox WHERE result='';`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.Close() }

func readSchedule(ctx context.Context, row func(context.Context, string, ...any) *sql.Row, agent string) (agentwire.Schedule, bool, error) {
	var snapshot agentwire.Schedule
	var raw string
	var suspended bool
	err := row(ctx, "SELECT document,suspended FROM schedule WHERE slot=1 AND agent=?", agent).Scan(&raw, &suspended)
	if err != nil {
		return snapshot, false, err
	}
	return snapshot, suspended, json.Unmarshal([]byte(raw), &snapshot)
}

func (s *Store) AppliedSchedule(ctx context.Context, agent string) (agentwire.Schedule, bool, error) {
	schedule, suspended, err := readSchedule(ctx, s.db.QueryRowContext, agent)
	if errors.Is(err, sql.ErrNoRows) {
		return schedule, false, nil
	}
	return schedule, suspended, err
}

func (s *Store) Apply(ctx context.Context, agent, policy string, grant agentwire.Schedule, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	previous, _, err := readSchedule(ctx, tx.QueryRowContext, agent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	unchanged := grant.Unchanged
	if unchanged {
		if previous.Revision != grant.Revision || grant.Checks != nil || grant.Network != nil {
			return ErrInvalidSchedule
		}
		grant.Unchanged, grant.Checks = false, previous.Checks
		grant.Network = previous.Network
	}
	if !grant.Valid(agent, now) || grant.LocalPolicy != policy || grant.Issued <= previous.Issued {
		return ErrInvalidSchedule
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schedule(slot,agent,document,suspended) VALUES(1,?,?,0)
		ON CONFLICT(slot) DO UPDATE SET agent=excluded.agent,document=excluded.document,suspended=0`, agent, string(raw)); err != nil {
		return err
	}
	// The previously applied schedule and its due rows were saved atomically.
	// A grant renewal with identical definitions only changes its envelope.
	if unchanged && previous.Agent == agent {
		return tx.Commit()
	}
	if previous.Agent != agent {
		if _, err := tx.ExecContext(ctx, "DELETE FROM due"); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT check_id FROM due")
	if err != nil {
		return err
	}
	var removed []string
	current := make(map[string]bool, len(grant.Checks))
	for _, check := range grant.Checks {
		current[check.ID] = true
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !current[id] {
			removed = append(removed, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, check := range removed {
		if _, err := tx.ExecContext(ctx, "DELETE FROM due WHERE check_id=?", check); err != nil {
			return err
		}
	}
	for _, check := range grant.Checks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO due(check_id,revision,at_ms) VALUES(?,?,?)
			ON CONFLICT(check_id) DO UPDATE SET revision=excluded.revision,at_ms=excluded.at_ms WHERE due.revision<>excluded.revision`,
			check.ID, check.Revision, max(now.UnixMilli(), check.FirstDue)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Suspend(ctx context.Context, agent string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE schedule SET suspended=1 WHERE agent=?", agent)
	return err
}

// Claim reserves capacity before any network operation. Skipped time slots are
// not replayed and an interrupted reservation is counted as a data gap.
func (s *Store) Claim(ctx context.Context, agent, policy string, now time.Time) (*Work, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	grant, suspended, err := readSchedule(ctx, tx.QueryRowContext, agent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if suspended || grant.LocalPolicy != policy || !grant.Valid(agent, now) || now.UnixMilli() < grant.Issued {
		return nil, nil
	}
	var id string
	err = tx.QueryRowContext(ctx, "SELECT check_id FROM due WHERE at_ms<=? ORDER BY at_ms,check_id LIMIT 1", now.UnixMilli()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var check agentwire.ScheduledCheck
	for _, candidate := range grant.Checks {
		if candidate.ID == id {
			check = candidate
			break
		}
	}
	if check.ID == "" {
		return nil, ErrInvalidSchedule
	}
	started := now.UnixMilli()
	work := &Work{grant, check, uuid.NewString(), started}
	if err := reserve(ctx, tx, agent, work.ID, started); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE due SET at_ms=? WHERE check_id=?", started+int64(check.Interval)*1000, id); err != nil {
		return nil, err
	}
	return work, tx.Commit()
}

func reserve(ctx context.Context, tx *sql.Tx, agent, id string, started int64) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO outbox(id,agent,started)
		SELECT ?,?,? WHERE (SELECT COUNT(*) FROM outbox)<?`, id, agent, started, maxPending)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count == 0 {
		return ErrOutboxFull
	}
	return err
}

func (s *Store) ReserveLease(ctx context.Context, job agentwire.Job, started time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !agentwire.ID(job.Request.ID) || !job.Request.Deadline.After(started) || started.Before(job.Issued) {
		return ErrInvalidSchedule
	}
	if job.Monitor != "" {
		// Retain a small receipt after delivery, including after a lost start
		// acknowledgment. A retry must never replay an uncertain operation.
		if _, err := tx.ExecContext(ctx, "DELETE FROM execution_receipts WHERE at_ms<?", started.Add(-executionReceiptRetention).UnixMilli()); err != nil {
			return err
		}
		inserted, err := tx.ExecContext(ctx, `INSERT INTO execution_receipts(agent,id,at_ms)
			SELECT ?,?,? WHERE (SELECT COUNT(*) FROM execution_receipts)<?
			ON CONFLICT(agent,id) DO NOTHING`, job.Agent, job.Request.ID, started.UnixMilli(), maxExecutionReceipts)
		if err != nil {
			return err
		}
		count, err := inserted.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrOutboxFull
		}
	}
	if err := reserve(ctx, tx, job.Agent, job.Request.ID, started.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReleaseLease(ctx context.Context, job agentwire.Job) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM outbox WHERE id=? AND agent=? AND result=''", job.Request.ID, job.Agent)
	return err
}

func (s *Store) FinishLease(ctx context.Context, job agentwire.Job, started, finished time.Time, report agentwire.Report) error {
	if report.ID != job.Request.ID || finished.Before(started) {
		return s.Acknowledge(ctx, job.Agent, agentwire.ResultAcknowledgement{ID: job.Request.ID, Disposition: "Rejected"}, finished)
	}
	return s.finish(ctx, job.Agent, agentwire.ScheduledResult{Revision: job.Request.Configuration,
		Started: started.UnixMilli(), Finished: finished.UnixMilli(), Report: report})
}

func (s *Store) Finish(ctx context.Context, work Work, report agentwire.Report, now time.Time) error {
	result := agentwire.ScheduledResult{Grant: work.Schedule.Grant, Check: work.Check.ID, Revision: work.Check.Revision,
		Started: work.Started, Finished: now.UnixMilli(), Report: report}
	if result.Report.ID != work.ID || !result.Valid(work.Schedule, work.Check) {
		return s.Acknowledge(ctx, work.Schedule.Agent, agentwire.ResultAcknowledgement{ID: work.ID, Disposition: "Rejected"}, now)
	}
	return s.finish(ctx, work.Schedule.Agent, result)
}

func (s *Store) finish(ctx context.Context, agent string, result agentwire.ScheduledResult) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE outbox SET result=? WHERE id=? AND agent=? AND result=''", string(data), result.Report.ID, agent)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count != 1 {
		return errors.New("Agent result reservation is unavailable")
	}
	return err
}

func (s *Store) Pending(ctx context.Context, agent string, limit int) ([]agentwire.ScheduledResult, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT result FROM outbox WHERE agent=? AND result<>'' ORDER BY started,id LIMIT ?", agent, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []agentwire.ScheduledResult
	for rows.Next() {
		var raw string
		var result agentwire.ScheduledResult
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

func (s *Store) Acknowledge(ctx context.Context, agent string, ack agentwire.ResultAcknowledgement, now time.Time) error {
	if ack.Disposition != "Stored" && ack.Disposition != "Rejected" {
		return errors.New("Unknown Agent result acknowledgement")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM outbox WHERE id=? AND agent=?", ack.ID, agent)
	if err != nil {
		return err
	}
	removed, err := res.RowsAffected()
	if err != nil || removed == 0 {
		return err
	}
	gap, delivered := 0, now.UnixMilli()
	if ack.Disposition == "Rejected" {
		gap, delivered = 1, 0
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO counters(agent,gaps,last_delivery) VALUES(?,?,?) ON CONFLICT(agent)
		DO UPDATE SET gaps=counters.gaps+excluded.gaps,last_delivery=MAX(counters.last_delivery,excluded.last_delivery)`, agent, gap, delivered); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Status(ctx context.Context, agent string) (agentwire.ScheduleRequest, error) {
	var r agentwire.ScheduleRequest
	grant, _, err := readSchedule(ctx, s.db.QueryRowContext, agent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	r.Applied = grant.Revision
	var total int
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MIN(started),0),
		COALESCE((SELECT gaps FROM counters WHERE agent=?),0),COALESCE((SELECT last_delivery FROM counters WHERE agent=?),0)
		,(SELECT COUNT(*) FROM outbox) FROM outbox WHERE agent=?`, agent, agent, agent).Scan(&r.Pending, &r.Oldest, &r.DataGaps, &r.LastDelivery, &total)
	if err != nil {
		return r, err
	}
	err = s.db.QueryRowContext(ctx, "SELECT page_count*page_size FROM pragma_page_count,pragma_page_size").Scan(&r.StorageBytes)
	r.StorageError = total >= maxPending
	return r, err
}
