package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type StatusVisibility struct {
	Visibility     string `json:"visibility"`
	DisplayName    string `json:"displayName"`
	Description    string `json:"description"`
	PublicCategory string `json:"publicCategory"`
	AffectsOverall bool   `json:"affectsOverallStatus"`
	Revision       int64  `json:"revision"`
	CheckRevision  string `json:"checkRevision"`
	NeedsReview    bool   `json:"needsReview,omitempty"`
}

type PublicStatusSettings struct {
	Enabled         bool   `json:"enabled"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Days            int    `json:"days"`
	GroupByCategory bool   `json:"groupByCategory"`
	Revision        int64  `json:"revision"`
}

const publicStatusSetting = "public-service-status"

func IsStatusRange(days int) bool { return days == 7 || days == 30 || days == 90 }

func statusText(value string, limit int) bool {
	return utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}

type statusRowReader func(context.Context, string, ...any) *sql.Row

func readStatusVisibility(ctx context.Context, db statusRowReader, id string) (StatusVisibility, error) {
	var value StatusVisibility
	var approved string
	err := db(ctx, `SELECT status_visibility,status_name,status_description,status_public_category,
		status_affects_overall,status_revision,updated_at,COALESCE(status_published_revision,'')
		FROM health_checks WHERE id=? AND deleted_at IS NULL`, id).
		Scan(&value.Visibility, &value.DisplayName, &value.Description, &value.PublicCategory,
			&value.AffectsOverall, &value.Revision, &value.CheckRevision, &approved)
	value.NeedsReview = value.Visibility == "public" && approved != value.CheckRevision
	return value, err
}

func (d *Database) StatusVisibility(ctx context.Context, id string) (StatusVisibility, error) {
	return readStatusVisibility(ctx, d.QueryRow, id)
}

func (d *Database) SetStatusVisibility(ctx context.Context, actor AdminActor, id string, value StatusVisibility) (StatusVisibility, error) {
	value.DisplayName = strings.TrimSpace(value.DisplayName)
	value.Description = strings.TrimSpace(value.Description)
	value.PublicCategory = strings.TrimSpace(value.PublicCategory)
	if value.Visibility != "hidden" && value.Visibility != "internal" && value.Visibility != "public" ||
		value.Visibility == "public" && value.DisplayName == "" ||
		!statusText(value.DisplayName, 100) || !statusText(value.Description, 240) || !statusText(value.PublicCategory, 80) {
		return value, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return value, err
	}
	defer tx.Rollback()
	before, err := readStatusVisibility(ctx, tx.QueryRowContext, id)
	if err != nil {
		return value, err
	}
	if before.Revision != value.Revision || before.CheckRevision != value.CheckRevision {
		return value, ErrAdminConflict
	}
	var publishedAt, publishedRevision any
	if value.Visibility == "public" {
		publishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		publishedRevision = value.CheckRevision
	}
	result, err := tx.ExecContext(ctx, `UPDATE health_checks SET status_visibility=?,status_name=?,
		status_description=?,status_public_category=?,status_affects_overall=?,status_revision=status_revision+1,
		status_published_at=?,status_published_revision=?
		WHERE id=? AND deleted_at IS NULL AND updated_at=? AND status_revision=?`,
		value.Visibility, value.DisplayName, value.Description, value.PublicCategory, value.AffectsOverall,
		publishedAt, publishedRevision, id, value.CheckRevision, value.Revision)
	if err != nil {
		return value, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return value, errors.Join(ErrAdminConflict, err)
	}
	value.Revision++
	value.NeedsReview = false
	if err := adminAudit(ctx, tx, actor, "service_status.visibility.update", "health_check", id,
		"Status visibility changed", "success", before, value); err != nil {
		return value, err
	}
	return value, tx.Commit()
}

func readPublicStatusSettings(ctx context.Context, db statusRowReader) (PublicStatusSettings, error) {
	var settings PublicStatusSettings
	var raw string
	var revision int64
	if err := db(ctx, "SELECT document,revision FROM application_settings WHERE setting_key=?", publicStatusSetting).Scan(&raw, &revision); err != nil {
		return settings, err
	}
	err := json.Unmarshal([]byte(raw), &settings)
	settings.Revision = revision
	return settings, err
}

func (d *Database) PublicStatusSettings(ctx context.Context) (PublicStatusSettings, error) {
	return readPublicStatusSettings(ctx, d.QueryRow)
}

func (d *Database) SetPublicStatusSettings(ctx context.Context, actor AdminActor, settings PublicStatusSettings) (PublicStatusSettings, error) {
	settings.Title = strings.TrimSpace(settings.Title)
	settings.Description = strings.TrimSpace(settings.Description)
	if settings.Title == "" || !statusText(settings.Title, 100) || !statusText(settings.Description, 240) || !IsStatusRange(settings.Days) {
		return settings, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return settings, err
	}
	defer tx.Rollback()
	before, err := readPublicStatusSettings(ctx, tx.QueryRowContext)
	if err != nil {
		return settings, err
	}
	if before.Revision != settings.Revision {
		return settings, ErrAdminConflict
	}
	document, err := json.Marshal(settings)
	if err != nil {
		return settings, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=revision+1 WHERE setting_key=? AND revision=?", string(document), publicStatusSetting, before.Revision)
	if err != nil {
		return settings, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return settings, errors.Join(ErrAdminConflict, err)
	}
	settings.Revision++
	if err := adminAudit(ctx, tx, actor, "service_status.public.update", "application_setting", publicStatusSetting,
		"Public status settings changed", "success", before, settings); err != nil {
		return settings, err
	}
	return settings, tx.Commit()
}
