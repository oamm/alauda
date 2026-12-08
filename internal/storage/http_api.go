package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/company/service-registry/internal/httpaccess"
)

const httpAPISetting = "http_api_transport"

// InitializeHTTPAPI persists bootstrap once. Empty lists are intentional, not missing.
func (d *Database) InitializeHTTPAPI(ctx context.Context, bootstrap httpaccess.Policy) error {
	networks, err := httpaccess.Normalize(bootstrap.Networks)
	if err != nil {
		return err
	}
	bootstrap.Networks = networks
	bootstrap.Revision = 1
	raw, err := json.Marshal(bootstrap)
	if err != nil {
		return err
	}
	_, err = d.Exec(ctx, "INSERT INTO application_settings(setting_key,document,revision) VALUES(?,?,1) ON CONFLICT(setting_key) DO NOTHING", httpAPISetting, string(raw))
	if err != nil {
		return err
	}
	_, err = d.HTTPAPI(ctx)
	return err
}
func readHTTPAPI(ctx context.Context, query func(context.Context, string, ...any) *sql.Row) (httpaccess.Policy, error) {
	var out httpaccess.Policy
	var raw string
	var revision int64
	if err := query(ctx, "SELECT document,revision FROM application_settings WHERE setting_key=?", httpAPISetting).Scan(&raw, &revision); err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, errors.New("invalid persisted HTTP transport policy")
	}
	canonical, err := httpaccess.Normalize(out.Networks)
	if err != nil || revision < 1 {
		return httpaccess.Policy{}, errors.New("invalid persisted HTTP transport policy")
	}
	out.Networks = canonical
	out.Revision = revision
	return out, nil
}
func (d *Database) HTTPAPI(ctx context.Context) (httpaccess.Policy, error) {
	return readHTTPAPI(ctx, d.QueryRow)
}

func (d *Database) SaveHTTPAPI(ctx context.Context, actor AdminActor, next httpaccess.Policy, confirmed bool) (httpaccess.Policy, error) {
	networks, err := httpaccess.Normalize(next.Networks)
	if err != nil {
		return httpaccess.Policy{}, fmt.Errorf("%w: %v", ErrAdminInvalid, err)
	}
	if next.Revision < 1 {
		return httpaccess.Policy{}, ErrAdminInvalid
	}
	next.Networks = networks
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return httpaccess.Policy{}, err
	}
	defer tx.Rollback()
	before, err := readHTTPAPI(ctx, tx.QueryRowContext)
	if err != nil {
		return httpaccess.Policy{}, err
	}
	if before.Revision != next.Revision {
		return httpaccess.Policy{}, ErrAdminConflict
	}
	expansion := next.AllowHTTP && !before.AllowHTTP
	prior := map[string]bool{}
	for _, raw := range before.Networks {
		prior[raw] = true
	}
	if next.AllowHTTP {
		for _, raw := range next.Networks {
			if !prior[raw] {
				expansion = true
			}
		}
	}
	if expansion && !confirmed {
		return httpaccess.Policy{}, fmt.Errorf("%w: Confirm enabling or expanding unencrypted API access.", ErrAdminInvalid)
	}
	next.Revision++
	raw, err := json.Marshal(next)
	if err != nil {
		return httpaccess.Policy{}, err
	}
	result, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=? WHERE setting_key=? AND revision=?", string(raw), next.Revision, httpAPISetting, before.Revision)
	if err != nil {
		return httpaccess.Policy{}, err
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return httpaccess.Policy{}, errors.Join(ErrAdminConflict, err)
	}
	if err := adminAudit(ctx, tx, actor, "transport.http-api.update", "application_setting", httpAPISetting, "HTTP source policy replaced", "success", before, next); err != nil {
		return httpaccess.Policy{}, err
	}
	if err := tx.Commit(); err != nil {
		return httpaccess.Policy{}, err
	}
	return next, nil
}
