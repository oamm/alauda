package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

type SecretGroup struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	Description    string              `json:"description"`
	Environment    string              `json:"environmentId,omitempty"`
	EnvironmentIDs []string            `json:"environmentIds,omitempty"`
	Enabled        bool                `json:"enabled"`
	Revision       int64               `json:"revision"`
	CreatedAt      string              `json:"createdAtUtc"`
	UpdatedAt      string              `json:"updatedAtUtc"`
	References     []secrets.Reference `json:"references"`
	Usages         []string            `json:"usages"`
	UsedBy         int                 `json:"usedBy"`
}

func (g SecretGroup) Scope() []string {
	return secrets.ScopedEnvironmentIDs(g.Environment, g.EnvironmentIDs)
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
		query += " AND (environment_id='' OR environment_id=? OR " + secretScopeMatch(d.provider, "environment_ids", false) + ")"
		args = append(args, environment, environment)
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
	var scope string
	err := d.QueryRow(ctx, "SELECT id,name,description,environment_id,environment_ids,enabled,revision,created_at,updated_at FROM secret_groups WHERE id=?", id).
		Scan(&g.ID, &g.Name, &g.Description, &g.Environment, &scope, &g.Enabled, &g.Revision, &g.CreatedAt, &g.UpdatedAt)
	if err == nil {
		err = json.Unmarshal([]byte(scope), &g.EnvironmentIDs)
	}
	if err != nil {
		return g, err
	}
	g.References = []secrets.Reference{}
	rows, err := d.Query(ctx, `SELECT m.alias,m.mapping_id,r.document FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id
  WHERE m.group_id=? ORDER BY LOWER(m.alias),m.secret_id`, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var alias, mappingID, raw string
		var ref secrets.Reference
		if err = rows.Scan(&alias, &mappingID, &raw); err == nil {
			err = json.Unmarshal([]byte(raw), &ref)
		}
		if err != nil {
			rows.Close()
			return g, err
		}
		ref.GroupID, ref.Alias, ref.MappingID = id, alias, mappingID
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
	var err error
	g.Environment, g.EnvironmentIDs, err = secrets.NormalizeEnvironmentScope(g.Environment, g.EnvironmentIDs)
	if err != nil {
		return g, ErrAdminInvalid
	}
	scopeJSON, err := json.Marshal(g.EnvironmentIDs)
	if err != nil {
		return g, err
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return g, err
	}
	defer tx.Rollback()
	if !remove {
		for _, id := range g.Scope() {
			if err = validateSecretEnvironment(ctx, tx, id); err != nil {
				return g, err
			}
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
		if _, err = tx.ExecContext(ctx, `INSERT INTO secret_groups(id,name,description,environment_id,environment_ids,enabled,revision,created_at,updated_at,created_by,updated_by)
   VALUES(?,?,?,?,?,?,1,?,?,?,?)`, g.ID, g.Name, g.Description, g.Environment, string(scopeJSON), secretEnabled(g.Enabled), now, now, actor.Name, actor.Name); err != nil {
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
		if !remove {
			var old SecretGroup
			var raw string
			if err := tx.QueryRowContext(ctx, "SELECT environment_id,environment_ids FROM secret_groups WHERE id=?", g.ID).Scan(&old.Environment, &raw); err != nil {
				return g, err
			}
			if err := json.Unmarshal([]byte(raw), &old.EnvironmentIDs); err != nil {
				return g, err
			}
			if !slices.Equal(old.Scope(), g.Scope()) {
				var used bool
				if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_secret_bindings b WHERE group_id=? OR username_group_id=? OR EXISTS (
     SELECT 1 FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id WHERE m.group_id=? AND r.service_id<>''
      AND (r.id=b.credential_id OR r.id=b.username_id)))`, g.ID, g.ID, g.ID).Scan(&used); err != nil {
					return g, err
				}
				if used {
					return g, fmt.Errorf("%w: detach the referencing health checks before changing this group's scope", ErrAdminConflict)
				}
			}
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT mapping_id,secret_id,alias FROM secret_group_members WHERE group_id=?", g.ID)
	if err != nil {
		return g, err
	}
	existing := map[string]secrets.Reference{}
	aliasIDs := map[string]string{}
	for rows.Next() {
		var member secrets.Reference
		if err = rows.Scan(&member.MappingID, &member.ID, &member.Alias); err != nil {
			rows.Close()
			return g, err
		}
		existing[member.MappingID] = member
		aliasIDs[strings.ToLower(member.Alias)] = member.MappingID
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	chosen := map[string]secrets.Reference{}
	aliases, reserved := map[string]bool{}, map[string]bool{}
	for _, member := range g.References {
		if member.MappingID != "" {
			reserved[member.MappingID] = true
		}
	}
	if !remove {
		for _, member := range g.References {
			member.Alias = strings.TrimSpace(member.Alias)
			key := strings.ToLower(member.Alias)
			if member.ID == "" || aliases[key] || !secrets.ValidAlias(member.Alias) {
				return g, ErrAdminInvalid
			}
			if member.MappingID == "" {
				// Legacy callers address the original mapping by secret ID. Preserve
				// its identity across a rename and keep explicitly supplied IDs reserved.
				prior := aliasIDs[key]
				if existing[prior].ID != member.ID || reserved[prior] || chosen[prior].ID != "" {
					prior = member.ID
				}
				if reserved[prior] || chosen[prior].ID != "" || existing[prior].ID != "" && existing[prior].ID != member.ID {
					prior = uuid.NewString()
				}
				member.MappingID = prior
			} else if existing[member.MappingID].ID != member.ID {
				return g, ErrAdminInvalid
			}
			if _, duplicate := chosen[member.MappingID]; duplicate {
				return g, ErrAdminInvalid
			}
			if _, err = tx.ExecContext(ctx, "UPDATE secret_references SET revision=revision WHERE id=?", member.ID); err != nil {
				return g, err
			}
			var enabled bool
			var service, provider, raw string
			if err = tx.QueryRowContext(ctx, "SELECT enabled,service_id,COALESCE(provider_id,''),document FROM secret_references WHERE id=?", member.ID).Scan(&enabled, &service, &provider, &raw); err != nil {
				return g, err
			}
			var ref secrets.Reference
			if err = json.Unmarshal([]byte(raw), &ref); err != nil {
				return g, err
			}
			if existing[member.MappingID].ID == "" && (!enabled || service != "") ||
				ref.Reusable && !secrets.ScopeIncludes(ref.Scope(), g.Scope()) {
				return g, ErrAdminInvalid
			}
			if len(g.Scope()) > 0 && provider != "" {
				var connection secrets.Provider
				if _, err = tx.ExecContext(ctx, "UPDATE secret_providers SET revision=revision WHERE id=?", provider); err != nil {
					return g, err
				}
				if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", provider).Scan(&raw); err != nil {
					return g, err
				}
				if err = decodeProvider(raw, &connection); err != nil {
					return g, err
				}
				for _, id := range g.Scope() {
					if _, mapped := connection.Mapping(id); !mapped {
						return g, ErrAdminInvalid
					}
				}
			}
			chosen[member.MappingID], aliases[key] = member, true
		}
	}
	for mappingID, prior := range existing {
		if _, keep := chosen[mappingID]; !keep {
			var used bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_secret_bindings b JOIN secret_references r ON r.id=? WHERE
    (b.group_id=? AND b.credential_mapping_id=?) OR (b.username_group_id=? AND b.username_mapping_id=?)
    OR (r.service_id<>'' AND (b.credential_id=r.id OR b.username_id=r.id)))`, prior.ID, g.ID, mappingID, g.ID, mappingID).Scan(&used); err != nil {
				return g, err
			}
			if used {
				return g, fmt.Errorf("%w: a removed group member is referenced by a health check", ErrAdminConflict)
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM secret_group_members WHERE group_id=? AND mapping_id=?", g.ID, mappingID); err != nil {
				return g, err
			}
		} else if chosen[mappingID].Alias != prior.Alias {
			if _, err = tx.ExecContext(ctx, "UPDATE secret_group_members SET alias=? WHERE group_id=? AND mapping_id=?", "~"+mappingID, g.ID, mappingID); err != nil {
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
			if _, err = tx.ExecContext(ctx, "UPDATE secret_groups SET name=?,description=?,environment_id=?,environment_ids=?,enabled=?,updated_at=?,updated_by=? WHERE id=?",
				g.Name, g.Description, g.Environment, string(scopeJSON), secretEnabled(g.Enabled), now, actor.Name, g.ID); err != nil {
				return g, err
			}
		}
		for _, member := range chosen {
			if _, err = tx.ExecContext(ctx, `INSERT INTO secret_group_members(group_id,secret_id,mapping_id,alias) VALUES(?,?,?,?)
    ON CONFLICT(group_id,mapping_id) DO UPDATE SET alias=excluded.alias`, g.ID, member.ID, member.MappingID, member.Alias); err != nil {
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
