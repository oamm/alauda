package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/company/service-registry/internal/secrets"
)

const secretCacheSetting = "secret_cache"

func readSecretCachePolicy(ctx context.Context, query func(context.Context, string, ...any) *sql.Row) (secrets.CachePolicy, error) {
	var policy secrets.CachePolicy
	var raw string
	var revision int64
	if err := query(ctx, "SELECT document,revision FROM application_settings WHERE setting_key=?", secretCacheSetting).Scan(&raw, &revision); err != nil {
		return policy, err
	}
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return policy, err
	}
	policy.Revision = revision
	return policy, policy.Validate()
}

func (d *Database) SecretCachePolicy(ctx context.Context) (secrets.CachePolicy, error) {
	return readSecretCachePolicy(ctx, d.QueryRow)
}

// Invalidate-all advances the same revision as a policy update, leaving the policy intact.
func (d *Database) SaveSecretCachePolicy(ctx context.Context, actor AdminActor, next *secrets.CachePolicy) (secrets.CachePolicy, error) {
	var policy secrets.CachePolicy
	if next != nil {
		if err := next.Validate(); err != nil {
			return policy, fmt.Errorf("%w: %v", ErrAdminInvalid, err)
		}
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return policy, err
	}
	defer tx.Rollback()
	before, err := readSecretCachePolicy(ctx, tx.QueryRowContext)
	if err != nil {
		return policy, err
	}
	policy = before
	action := "secret.cache.invalidate_all"
	if next != nil {
		if next.Revision != before.Revision {
			return policy, ErrAdminConflict
		}
		policy = *next
		action = "secret.cache.configure"
	}
	policy.Revision++
	raw, err := json.Marshal(policy)
	if err != nil {
		return policy, err
	}
	updated, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=? WHERE setting_key=? AND revision=?", string(raw), policy.Revision, secretCacheSetting, before.Revision)
	if err != nil {
		return policy, err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return policy, err
	}
	if count != 1 {
		return policy, ErrAdminConflict
	}
	if err := adminAudit(ctx, tx, actor, action, "application_setting", secretCacheSetting, "Secret cache revision advanced.", "success", before, policy); err != nil {
		return policy, err
	}
	return policy, tx.Commit()
}

func (d *Database) InvalidateSecretCache(ctx context.Context, actor AdminActor, id string) (int64, error) {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var revision int64
	if err := tx.QueryRowContext(ctx, "UPDATE secret_references SET cache_revision=cache_revision+1 WHERE id=? RETURNING cache_revision", id).Scan(&revision); err != nil {
		return 0, err
	}
	if err := adminAudit(ctx, tx, actor, "secret.cache.invalidate", "secret_reference", id, "Secret cache revision advanced.", "success", nil, nil); err != nil {
		return 0, err
	}
	return revision, tx.Commit()
}
