package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (d *Database) DirectHealthEnvelope(ctx context.Context, id string) (string, error) {
	var envelope string
	err := d.QueryRow(ctx, "SELECT direct_credential_envelope FROM health_checks WHERE id=? AND deleted_at IS NULL", id).Scan(&envelope)
	return envelope, err
}

func (d *Database) DirectHealthCredentialStatus(ctx context.Context, id string) (configured bool, revision string, err error) {
	err = d.QueryRow(ctx, "SELECT direct_credential_envelope<>'',updated_at FROM health_checks WHERE id=? AND deleted_at IS NULL", id).Scan(&configured, &revision)
	return configured, revision, err
}

func (d *Database) SetDirectHealthEnvelope(ctx context.Context, actor AdminActor, id, revision, envelope string) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err = exactlyOne(tx.ExecContext(ctx, `UPDATE health_checks SET direct_credential_envelope=?,updated_at=?
		WHERE id=? AND updated_at=? AND deleted_at IS NULL`, envelope, now, id, revision)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAdminConflict
		}
		return err
	}
	action := "health.direct.replace"
	if envelope == "" {
		action = "health.direct.remove"
	}
	if err = adminAudit(ctx, tx, actor, action, "health_check", id, "", "success", nil, nil); err != nil {
		return err
	}
	return tx.Commit()
}
