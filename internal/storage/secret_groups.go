package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

type SecretGroup struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Environment string              `json:"environmentId,omitempty"`
	Enabled     bool                `json:"enabled"`
	Revision    int64               `json:"revision"`
	CreatedAt   string              `json:"createdAtUtc"`
	UpdatedAt   string              `json:"updatedAtUtc"`
	References  []secrets.Reference `json:"references"`
	Usages      []string            `json:"usages"`
	UsedBy      int                 `json:"usedBy"`
}

func (d *Database) SecretGroups(ctx context.Context) ([]SecretGroup, error) {
	return d.SecretGroupPage(ctx, "", "", "", 0, 0)
}

func (d *Database) SecretGroupPage(ctx context.Context, search, environment, status string, limit, offset int) ([]SecretGroup, error) {
	query := "SELECT id FROM secret_groups WHERE 1=1"
	var args []any
	if search != "" {
		query += " AND (LOWER(name) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?))"
		args = append(args, "%"+search+"%", "%"+search+"%")
	}
	if environment != "" {
		query += " AND (environment_id='' OR environment_id=?)"
		args = append(args, environment)
	}
	if status != "" {
		query += " AND enabled=?"
		args = append(args, secretEnabled(status == "Enabled"))
	}
	query += " ORDER BY name,id"
	if limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	rows, err := d.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]SecretGroup, 0, len(ids))
	for _, id := range ids {
		group, err := d.SecretGroup(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, group)
	}
	return out, nil
}

func (d *Database) SecretGroup(ctx context.Context, id string) (SecretGroup, error) {
	var g SecretGroup
	err := d.QueryRow(ctx, "SELECT id,name,description,environment_id,enabled,revision,created_at,updated_at FROM secret_groups WHERE id=?", id).
		Scan(&g.ID, &g.Name, &g.Description, &g.Environment, &g.Enabled, &g.Revision, &g.CreatedAt, &g.UpdatedAt)
	if err != nil {
		return g, err
	}
	g.References = []secrets.Reference{}
	rows, err := d.Query(ctx, `SELECT m.alias,r.document FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id
  WHERE m.group_id=? ORDER BY LOWER(m.alias),m.secret_id`, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var alias, raw string
		var ref secrets.Reference
		if err = rows.Scan(&alias, &raw); err == nil {
			err = json.Unmarshal([]byte(raw), &ref)
		}
		if err != nil {
			rows.Close()
			return g, err
		}
		ref.GroupID, ref.Alias = id, alias
		if ref.Source == "" {
			ref.Source = "External"
		}
		g.References = append(g.References, ref)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	g.Usages = []string{}
	rows, err = d.Query(ctx, `SELECT DISTINCT h.id,CASE WHEN scope.direct THEN '' ELSE scope.service_name || ' / ' END || h.name || ' (' || scope.environment_name || ')' AS consumer
  FROM health_secret_bindings b JOIN health_checks h ON h.id=b.check_id JOIN health_check_scope scope ON scope.check_id=h.id
  WHERE b.group_id=? OR b.username_group_id=? OR EXISTS (
   SELECT 1 FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id
   WHERE m.group_id=? AND r.service_id<>'' AND (r.id=b.credential_id OR r.id=b.username_id))
  ORDER BY consumer,h.id`, id, id, id)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	for rows.Next() {
		var checkID, consumer string
		if err = rows.Scan(&checkID, &consumer); err != nil {
			return g, err
		}
		g.Usages = append(g.Usages, consumer)
	}
	g.UsedBy = len(g.Usages)
	return g, rows.Err()
}

func (d *Database) SaveSecretGroup(ctx context.Context, actor AdminActor, g SecretGroup, remove bool) (SecretGroup, error) {
	g.Name, g.Description = strings.TrimSpace(g.Name), strings.TrimSpace(g.Description)
	if !remove && (g.Name == "" || !statusText(g.Name, 100) || !statusText(g.Description, 500) || len(g.References) == 0 || len(g.References) > 256) {
		return g, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return g, err
	}
	defer tx.Rollback()
	if !remove && g.Environment != "" {
		if err = validateSecretEnvironment(ctx, tx, g.Environment); err != nil {
			return g, err
		}
	}
	action, now := "update", time.Now().UTC().Format(time.RFC3339Nano)
	creating := g.ID == ""
	if creating {
		if remove || g.Revision != 0 {
			return g, ErrAdminInvalid
		}
		action = "create"
		g.ID = uuid.NewString()
		if _, err = tx.ExecContext(ctx, `INSERT INTO secret_groups(id,name,description,environment_id,enabled,revision,created_at,updated_at,created_by,updated_by)
   VALUES(?,?,?,?,?,1,?,?,?,?)`, g.ID, g.Name, g.Description, g.Environment, secretEnabled(g.Enabled), now, now, actor.Name, actor.Name); err != nil {
			return g, err
		}
	} else {
		res, err := tx.ExecContext(ctx, "UPDATE secret_groups SET revision=revision+1 WHERE id=? AND revision=?", g.ID, g.Revision)
		if err != nil {
			return g, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return g, ErrAdminConflict
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT secret_id,alias FROM secret_group_members WHERE group_id=?", g.ID)
	if err != nil {
		return g, err
	}
	existing := map[string]string{}
	for rows.Next() {
		var id, alias string
		if err = rows.Scan(&id, &alias); err != nil {
			rows.Close()
			return g, err
		}
		existing[id] = alias
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	chosen, aliases := map[string]string{}, map[string]bool{}
	if !remove {
		for _, member := range g.References {
			alias := strings.TrimSpace(member.Alias)
			key := strings.ToLower(alias)
			if member.ID == "" || chosen[member.ID] != "" || aliases[key] || !secrets.ValidAlias(alias) {
				return g, ErrAdminInvalid
			}
			if _, err = tx.ExecContext(ctx, "UPDATE secret_references SET revision=revision WHERE id=?", member.ID); err != nil {
				return g, err
			}
			var enabled bool
			var environment, service, provider string
			if err = tx.QueryRowContext(ctx, "SELECT enabled,environment_id,service_id,COALESCE(provider_id,'') FROM secret_references WHERE id=?", member.ID).Scan(&enabled, &environment, &service, &provider); err != nil {
				return g, err
			}
			if existing[member.ID] == "" && (!enabled || service != "") || environment != "" && g.Environment != environment && (service == "" || existing[member.ID] == "") {
				return g, ErrAdminInvalid
			}
			if g.Environment != "" && provider != "" {
				var raw string
				var connection secrets.Provider
				if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", provider).Scan(&raw); err != nil {
					return g, err
				}
				if err = decodeProvider(raw, &connection); err != nil {
					return g, err
				}
				if _, mapped := connection.Mapping(g.Environment); !mapped {
					return g, ErrAdminInvalid
				}
			}
			chosen[member.ID], aliases[key] = alias, true
		}
	}
	for id, alias := range existing {
		if chosen[id] == "" {
			var used bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_secret_bindings b JOIN secret_references r ON r.id=? WHERE
    (b.group_id=? AND b.credential_id=r.id) OR (b.username_group_id=? AND b.username_id=r.id)
    OR (r.service_id<>'' AND (b.credential_id=r.id OR b.username_id=r.id)))`, id, g.ID, g.ID).Scan(&used); err != nil {
				return g, err
			}
			if used {
				return g, fmt.Errorf("%w: a removed group member is referenced by a health check", ErrAdminConflict)
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM secret_group_members WHERE group_id=? AND secret_id=?", g.ID, id); err != nil {
				return g, err
			}
		} else if chosen[id] != alias {
			if _, err = tx.ExecContext(ctx, "UPDATE secret_group_members SET alias=? WHERE group_id=? AND secret_id=?", "~"+id, g.ID, id); err != nil {
				return g, err
			}
		}
	}
	if remove {
		action = "delete"
		if _, err = tx.ExecContext(ctx, "DELETE FROM secret_groups WHERE id=?", g.ID); err != nil {
			return g, err
		}
	} else {
		if !creating {
			if _, err = tx.ExecContext(ctx, "UPDATE secret_groups SET name=?,description=?,environment_id=?,enabled=?,updated_at=?,updated_by=? WHERE id=?",
				g.Name, g.Description, g.Environment, secretEnabled(g.Enabled), now, actor.Name, g.ID); err != nil {
				return g, err
			}
		}
		for id, alias := range chosen {
			if _, err = tx.ExecContext(ctx, `INSERT INTO secret_group_members(group_id,secret_id,alias) VALUES(?,?,?)
    ON CONFLICT(group_id,secret_id) DO UPDATE SET alias=excluded.alias`, g.ID, id, alias); err != nil {
				return g, err
			}
		}
	}
	if err = adminAudit(ctx, tx, actor, "secret_group."+action, "secret_group", g.ID, "Secret group membership changed.", "success", nil, nil); err != nil {
		return g, err
	}
	if err = tx.Commit(); err != nil || remove {
		return g, err
	}
	return d.SecretGroup(ctx, g.ID)
}

func validateSecretEnvironment(ctx context.Context, tx *Tx, id string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM environments WHERE id=? AND enabled=1 AND deleted_at IS NULL)", id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrAdminInvalid
	}
	return nil
}
