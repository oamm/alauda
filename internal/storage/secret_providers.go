package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

type providerDocument struct {
	secrets.Provider
	Ciphertext string `json:"credentialEnvelope,omitempty"`
}

func decodeProvider(raw string, out *secrets.Provider) error {
	var document providerDocument
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		return err
	}
	*out = document.Provider
	out.CredentialEnvelope = document.Ciphertext
	return nil
}

func (d *Database) SecretProvider(ctx context.Context, id string) (secrets.Provider, error) {
	var p secrets.Provider
	var raw, status string
	var at, success sql.NullString
	err := d.QueryRow(ctx, `SELECT document,verified_at,verification,(SELECT MAX(timestamp) FROM audit_logs WHERE resource_type='secret_provider' AND resource_id=p.id AND action='secret_provider.verify.Connected') FROM secret_providers p WHERE id=?`, id).Scan(&raw, &at, &status, &success)
	if err == nil {
		err = decodeProvider(raw, &p)
		p.Verification = status
		if success.Valid {
			t, err := time.Parse(time.RFC3339Nano, success.String)
			if err == nil {
				p.LastSuccess = &t
			}
		}
		if at.Valid {
			t, _ := time.Parse(time.RFC3339Nano, at.String)
			p.VerifiedAt = &t
		}
	}
	return p, err
}
func (d *Database) SecretEntry(ctx context.Context, id string) (secrets.Entry, error) {
	var e secrets.Entry
	var p, r string
	err := d.QueryRow(ctx, "SELECT p.document,r.document FROM secret_references r JOIN secret_providers p ON r.provider_id=p.id WHERE r.id=?", id).Scan(&p, &r)
	if err == nil {
		err = decodeProvider(p, &e.Provider)
	}
	if err == nil {
		err = json.Unmarshal([]byte(r), &e.Reference)
	}
	return e, err
}
func (d *Database) SecretBinding(ctx context.Context, id string) (secrets.Binding, error) {
	var b secrets.Binding
	var raw, updated string
	err := d.QueryRow(ctx, "SELECT b.document,h.updated_at FROM health_secret_bindings b JOIN health_checks h ON h.id=b.check_id WHERE b.check_id=? AND h.deleted_at IS NULL", id).Scan(&raw, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	if err = json.Unmarshal([]byte(raw), &b); err != nil {
		return b, err
	}
	if b.Updated != updated {
		return b, secrets.Code("SecretBindingRevisionMismatch")
	}
	return b, nil
}
func secretEnabled(v bool) int {
	if v {
		return 1
	}
	return 0
}
func (d *Database) CandidateSecretEntries(ctx context.Context, environment, service string) ([]secrets.Entry, error) {
	rows, err := d.Query(ctx, "SELECT p.document,r.document FROM secret_references r JOIN secret_providers p ON r.provider_id=p.id WHERE r.environment_id=? AND r.service_id=? AND r.enabled=1 AND p.enabled=1 ORDER BY r.name,r.id", environment, service)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []secrets.Entry
	for rows.Next() {
		var e secrets.Entry
		var p, r string
		if err = rows.Scan(&p, &r); err != nil {
			return nil, err
		}
		if err = decodeProvider(p, &e.Provider); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(r), &e.Reference); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
func (d *Database) SecretIDs(ctx context.Context, refs bool, offset, limit int, search, environment, status, provider string) ([]string, error) {
	q := "SELECT id FROM secret_providers WHERE 1=1"
	if refs {
		q = "SELECT id FROM secret_references WHERE 1=1"
	}
	var args []any
	if search != "" {
		q += " AND LOWER(name) LIKE LOWER(?)"
		args = append(args, "%"+search+"%")
	}
	if environment != "" {
		q += " AND environment_id=?"
		args = append(args, environment)
	}
	if status != "" {
		q += " AND enabled=?"
		args = append(args, secretEnabled(status == "Enabled"))
	}
	if provider != "" && refs {
		q += " AND provider_id=?"
		args = append(args, provider)
	}
	q += " ORDER BY name,id LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (d *Database) SecretUsages(ctx context.Context, id string) ([]string, error) {
	rows, err := d.Query(ctx, "SELECT check_id FROM health_secret_bindings WHERE credential_id=? OR username_id=? ORDER BY check_id", id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func (d *Database) SaveSecretProvider(ctx context.Context, actor AdminActor, p secrets.Provider, profile secrets.Profile, remove bool) (secrets.Provider, error) {
	return d.SaveSecretProviderWithCredentials(ctx, actor, p, profile, remove, nil)
}

func (d *Database) SaveSecretProviderWithCredentials(ctx context.Context, actor AdminActor, p secrets.Provider, profile secrets.Profile, remove bool, seal func(secrets.Provider) (string, error)) (secrets.Provider, error) {
	if !remove && !p.Valid(profile) {
		if p.ID == "" || p.Enabled {
			return p, ErrAdminInvalid
		}
		existing, err := d.SecretProvider(ctx, p.ID)
		if err != nil || existing.Revision != p.Revision {
			return p, ErrAdminConflict
		}
		existing.Enabled = false
		p = existing
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if !remove {
		if p.Valid(profile) {
			p.Type, p.Method = profile.Type, profile.Method
		}
		p.Lifecycle, err = secretLifecycle(ctx, tx, actor, p.ID, false)
		if err != nil {
			return p, err
		}
	}
	prior := p.Revision
	p.Revision++
	p.VerifiedAt = nil
	p.LastSuccess = nil
	p.ReferenceCount = 0
	p.Verification = ""
	create := !remove && p.ID == "" && prior == 0
	if create {
		p.ID = uuid.NewString()
	}
	if !remove && seal != nil {
		p.CredentialEnvelope, err = seal(p)
		if err != nil {
			return p, err
		}
	}
	if !remove && p.Enabled && profile.Direct && p.CredentialEnvelope == "" {
		return p, ErrAdminInvalid
	}
	raw, _ := json.Marshal(providerDocument{Provider: p, Ciphertext: p.CredentialEnvelope})
	var result sql.Result
	action := "update"
	switch {
	case remove:
		action = "delete"
		result, err = tx.ExecContext(ctx, "DELETE FROM secret_providers WHERE id=? AND revision=? AND NOT EXISTS (SELECT 1 FROM secret_references WHERE provider_id=?)", p.ID, prior, p.ID)
	case create:
		action = "create"
		result, err = tx.ExecContext(ctx, "INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled) VALUES(?,?,?,?,?,?)", p.ID, p.Revision, string(raw), p.Name, p.Environment, secretEnabled(p.Enabled))
	default:
		result, err = tx.ExecContext(ctx, "UPDATE secret_providers SET document=?,revision=?,name=?,environment_id=?,enabled=?,verification='',verified_at=NULL WHERE id=? AND revision=?", string(raw), p.Revision, p.Name, p.Environment, secretEnabled(p.Enabled), p.ID, prior)
	}
	return p, finishSecretMutation(ctx, tx, actor, result, err, action, "secret_provider", p.ID, p.Revision)
}
func (d *Database) SaveSecretReference(ctx context.Context, actor AdminActor, r secrets.Reference, profile secrets.Profile, action string) (secrets.Reference, error) {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	prior := r.Revision
	var result sql.Result
	if action == "delete" {
		result, err = tx.ExecContext(ctx, "DELETE FROM secret_references WHERE id=? AND revision=? AND NOT EXISTS (SELECT 1 FROM health_secret_bindings WHERE credential_id=? OR username_id=?)", r.ID, prior, r.ID, r.ID)
	} else {
		if action == "approve" {
			var raw string
			if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_references WHERE id=? AND revision=?", r.ID, prior).Scan(&raw); err != nil {
				return r, err
			}
			if err = json.Unmarshal([]byte(raw), &r); err != nil {
				return r, err
			}
		}
		var p secrets.Provider
		var raw string
		if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", r.ProviderID).Scan(&raw); err != nil {
			return r, err
		}
		if err = decodeProvider(raw, &p); err != nil {
			return r, err
		}
		if !r.Valid(p) || !p.Valid(profile) || !profile.AllowsProviderEnvironment(r.ProviderEnvironment) || !p.Enabled && (r.Enabled || prior == 0) {
			return r, ErrAdminInvalid
		}
		if err = validateNetworkScope(ctx, tx, r.Destination.Environment, r.Destination.Service); err != nil {
			return r, err
		}
		r.Lifecycle, err = secretLifecycle(ctx, tx, actor, r.ID, true)
		if err != nil {
			return r, err
		}
		r.Revision++
		r.UsedBy = 0
		r.Approval = ""
		if action == "approve" {
			if !r.Enabled || !p.Enabled {
				return r, ErrAdminInvalid
			}
			r.Approval = (secrets.Entry{Provider: p, Reference: r}).Stamp(profile)
			if (secrets.Entry{Provider: p, Reference: r}).Authorize(profile, r.Destination) != nil {
				return r, ErrAdminInvalid
			}
		}
		if r.ID == "" && prior == 0 {
			r.ID = uuid.NewString()
			action = "create"
			b, _ := json.Marshal(r)
			result, err = tx.ExecContext(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,environment_id,service_id,enabled) VALUES(?,?,?,?,?,?,?,?)", r.ID, r.ProviderID, r.Revision, string(b), r.Name, r.Destination.Environment, r.Destination.Service, secretEnabled(r.Enabled))
		} else {
			b, _ := json.Marshal(r)
			result, err = tx.ExecContext(ctx, "UPDATE secret_references SET provider_id=?,revision=?,document=?,name=?,environment_id=?,service_id=?,enabled=? WHERE id=? AND revision=?", r.ProviderID, r.Revision, string(b), r.Name, r.Destination.Environment, r.Destination.Service, secretEnabled(r.Enabled), r.ID, prior)
		}
	}
	return r, finishSecretMutation(ctx, tx, actor, result, err, action, "secret_reference", r.ID, prior+1)
}
func finishSecretMutation(ctx context.Context, tx *Tx, actor AdminActor, res sql.Result, err error, action, kind, id string, revision any) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrAdminConflict
	}
	status := "success"
	if strings.HasPrefix(action, "verify.") && action != "verify.Connected" {
		status = "failure"
	}
	if err = adminAudit(ctx, tx, actor, kind+"."+action, kind, id, "Credential access metadata changed.", status, nil, map[string]any{"revision": revision}); err != nil {
		return err
	}
	return tx.Commit()
}
func (d *Database) VerifySecretProvider(ctx context.Context, actor AdminActor, p secrets.Provider, status string) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE secret_providers SET verified_at=?,verification=? WHERE id=? AND revision=?", time.Now().UTC().Format(time.RFC3339Nano), status, p.ID, p.Revision)
	return finishSecretMutation(ctx, tx, actor, res, err, "verify."+status, "secret_provider", p.ID, p.Revision)
}
func (d *Database) SaveSecretBinding(ctx context.Context, actor AdminActor, b secrets.Binding, previous string, remove bool) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var res sql.Result
	expectedUpdated := b.Updated
	if err = tx.QueryRowContext(ctx, "SELECT updated_at FROM health_checks WHERE id=? AND deleted_at IS NULL", b.CheckID).Scan(&b.Updated); err != nil {
		return err
	}
	if !remove && expectedUpdated != "" && expectedUpdated != b.Updated {
		return ErrAdminConflict
	}
	rawBefore := ""
	var old secrets.Binding
	err = tx.QueryRowContext(ctx, "SELECT document FROM health_secret_bindings WHERE check_id=?", b.CheckID).Scan(&rawBefore)
	if err == nil {
		if err = json.Unmarshal([]byte(rawBefore), &old); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if previous != old.Revision {
		return ErrAdminConflict
	}
	b.Revision = uuid.NewString()
	raw, _ := json.Marshal(b)
	switch {
	case remove:
		res, err = tx.ExecContext(ctx, "DELETE FROM health_secret_bindings WHERE check_id=? AND document=?", b.CheckID, rawBefore)
	case previous == "":
		res, err = tx.ExecContext(ctx, "INSERT INTO health_secret_bindings(check_id,credential_id,username_id,document) VALUES(?,?,?,?)", b.CheckID, b.CredentialID, nullIfEmpty(b.UsernameID), string(raw))
	default:
		res, err = tx.ExecContext(ctx, "UPDATE health_secret_bindings SET credential_id=?,username_id=?,document=? WHERE check_id=? AND document=?", b.CredentialID, nullIfEmpty(b.UsernameID), string(raw), b.CheckID, rawBefore)
	}
	return finishSecretMutation(ctx, tx, actor, res, err, "bind", "health_check", b.CheckID, b.Revision)
}
func (d *Database) SecretEvent(ctx context.Context, e secrets.Event) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status := "success"
	if e.Outcome != "Passed" && e.Outcome != "Attempted" {
		status = "denied"
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: e.Actor, CorrelationID: e.ExecutionID}, e.Action, "secret_access", e.Reference, "Authenticated monitoring.", status, nil, e); err != nil {
		return err
	}
	return tx.Commit()
}
