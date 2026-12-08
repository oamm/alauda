package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
	"strings"
	"time"
)

type SecretGroup struct {
	ID          string              `json:"id"`
	ProviderID  string              `json:"providerId"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Enabled     bool                `json:"enabled"`
	Revision    int64               `json:"revision"`
	CreatedAt   string              `json:"createdAtUtc"`
	UpdatedAt   string              `json:"updatedAtUtc"`
	References  []secrets.Reference `json:"references"`
	Usages      []string            `json:"usages"`
	UsedBy      int                 `json:"usedBy"`
}

func (d *Database) SecretGroups(ctx context.Context) ([]SecretGroup, error) {
	rows, err := d.Query(ctx, "SELECT id FROM secret_groups ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	ids := []string{}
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
	out := []SecretGroup{}
	for _, id := range ids {
		g, e := d.SecretGroup(ctx, id)
		if e != nil {
			return nil, e
		}
		out = append(out, g)
	}
	return out, nil
}
func (d *Database) SecretGroup(ctx context.Context, id string) (SecretGroup, error) {
	var g SecretGroup
	err := d.QueryRow(ctx, "SELECT id,provider_id,name,description,enabled,revision,created_at,updated_at FROM secret_groups WHERE id=?", id).Scan(&g.ID, &g.ProviderID, &g.Name, &g.Description, &g.Enabled, &g.Revision, &g.CreatedAt, &g.UpdatedAt)
	if err != nil {
		return g, err
	}
	g.References = []secrets.Reference{}
	rows, err := d.Query(ctx, "SELECT r.document,(SELECT COUNT(*) FROM health_secret_bindings b WHERE b.credential_id=r.id OR b.username_id=r.id) FROM secret_references r WHERE r.group_id=? ORDER BY r.name,r.id", id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var raw string
		var r secrets.Reference
		var usedBy int
		if err = rows.Scan(&raw, &usedBy); err == nil {
			err = json.Unmarshal([]byte(raw), &r)
		}
		if err != nil {
			rows.Close()
			return g, err
		}
		r.GroupID = id
		r.UsedBy = usedBy
		if r.Alias == "" {
			r.Alias = r.Name
			if !secrets.ValidAlias(r.Alias) {
				r.Alias = "value"
			}
		}
		g.References = append(g.References, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	err = d.QueryRow(ctx, "SELECT COUNT(DISTINCT b.check_id) FROM health_secret_bindings b JOIN secret_references r ON r.id=b.credential_id OR r.id=b.username_id WHERE r.group_id=?", id).Scan(&g.UsedBy)
	if err != nil {
		return g, err
	}
	g.Usages = []string{}
	usageRows, e := d.Query(ctx, "SELECT DISTINCT s.display_name || ' / ' || h.name || ' (' || e.name || ')' AS consumer FROM health_secret_bindings b JOIN health_checks h ON h.id=b.check_id JOIN service_instances i ON i.id=h.instance_id JOIN service_deployments sd ON sd.id=i.deployment_id JOIN services s ON s.id=sd.service_id JOIN environments e ON e.id=sd.environment_id JOIN secret_references r ON r.id=b.credential_id OR r.id=b.username_id WHERE r.group_id=? ORDER BY consumer", id)
	if e != nil {
		return g, e
	}
	defer usageRows.Close()
	for usageRows.Next() {
		var name string
		if e = usageRows.Scan(&name); e != nil {
			return g, e
		}
		g.Usages = append(g.Usages, name)
	}
	return g, usageRows.Err()
}
func (d *Database) SaveSecretGroup(ctx context.Context, actor AdminActor, g SecretGroup, remove bool) (SecretGroup, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.Description = strings.TrimSpace(g.Description)
	if !remove && (g.Name == "" || !statusText(g.Name, 100) || len(g.Description) > 500 || len(g.References) == 0 || len(g.References) > 256) {
		return g, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return g, err
	}
	defer tx.Rollback()
	var before SecretGroup
	if g.ID != "" {
		if err = tx.QueryRowContext(ctx, "SELECT provider_id,name,description,enabled,revision,created_at,updated_at FROM secret_groups WHERE id=?", g.ID).Scan(&before.ProviderID, &before.Name, &before.Description, &before.Enabled, &before.Revision, &before.CreatedAt, &before.UpdatedAt); err != nil {
			return g, err
		}
		res, e := tx.ExecContext(ctx, "UPDATE secret_groups SET revision=revision WHERE id=? AND revision=?", g.ID, g.Revision)
		if e != nil {
			return g, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return g, ErrAdminConflict
		}
		if before.Revision != g.Revision {
			return g, ErrAdminConflict
		}
	} else {
		g.ID = uuid.NewString()
	}
	previous := map[string]secrets.Reference{}
	rows, err := tx.QueryContext(ctx, "SELECT document FROM secret_references WHERE group_id=?", g.ID)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var raw string
		var ref secrets.Reference
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return g, err
		}
		if err = json.Unmarshal([]byte(raw), &ref); err != nil {
			rows.Close()
			return g, err
		}
		previous[ref.ID] = ref
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	before.ID = g.ID
	before.References = []secrets.Reference{}
	for _, r := range previous {
		before.References = append(before.References, r)
	}
	used := func(id string) (bool, error) {
		var n int
		e := tx.QueryRowContext(ctx, "SELECT count(*) FROM health_secret_bindings WHERE credential_id=? OR username_id=?", id, id).Scan(&n)
		return n > 0, e
	}
	if remove {
		g = before
		for id := range previous {
			n, e := used(id)
			if e != nil {
				return g, e
			}
			if n {
				return g, fmt.Errorf("%w: remove the existing health check credential bindings before deleting this group", ErrAdminConflict)
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM secret_references WHERE group_id=?", g.ID); err != nil {
			return g, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM secret_groups WHERE id=?", g.ID); err != nil {
			return g, err
		}
	} else {
		var raw string
		var p secrets.Provider
		if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", g.ProviderID).Scan(&raw); err != nil {
			return g, err
		}
		if err = decodeProvider(raw, &p); err != nil {
			return g, err
		}
		if before.ProviderID != "" && before.ProviderID != g.ProviderID && len(previous) > 0 {
			return g, ErrAdminConflict
		}
		aliases := map[string]bool{}
		ids := map[string]bool{}
		for _, r := range g.References {
			alias := strings.TrimSpace(r.Alias)
			if !secrets.ValidAlias(alias) || !secrets.ValidLocation(r.Path, r.Key) || aliases[strings.ToLower(alias)] || r.ID != "" && ids[r.ID] {
				return g, ErrAdminInvalid
			}
			aliases[strings.ToLower(alias)] = true
			ids[r.ID] = true
			if !(p.Path == "/" || p.Path == r.Path || strings.HasPrefix(r.Path, p.Path+"/")) {
				return g, ErrAdminInvalid
			}
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if g.Revision == 0 {
			g.CreatedAt = now
			if _, err = tx.ExecContext(ctx, "INSERT INTO secret_groups(id,provider_id,name,description,enabled,revision,created_at,updated_at,created_by,updated_by) VALUES(?,?,?,?,?,1,?,?,?,?)", g.ID, g.ProviderID, g.Name, g.Description, secretEnabled(g.Enabled), now, now, actor.Name, actor.Name); err != nil {
				return g, err
			}
		} else {
			if _, err = tx.ExecContext(ctx, "UPDATE secret_groups SET name=?,description=?,enabled=?,revision=revision+1,updated_at=?,updated_by=? WHERE id=?", g.Name, g.Description, secretEnabled(g.Enabled), now, actor.Name, g.ID); err != nil {
				return g, err
			}
		}
		for i, input := range g.References {
			r := secrets.Reference{ID: uuid.NewString(), ProviderID: g.ProviderID, GroupID: g.ID, Reusable: true, Enabled: input.Enabled, Revision: 1}
			if input.ID != "" {
				old, ok := previous[input.ID]
				if !ok {
					return g, ErrAdminInvalid
				}
				r = old
				r.GroupID = g.ID
				if r.Path != input.Path || r.Key != input.Key || r.Enabled != input.Enabled {
					r.Revision++
					r.Approval = ""
				}
				delete(previous, input.ID)
			}
			if r.Reusable {
				r.Name = strings.TrimSpace(input.Alias)
			}
			r.Alias = strings.TrimSpace(input.Alias)
			r.Path = input.Path
			r.Key = input.Key
			r.Enabled = input.Enabled
			raw, _ := json.Marshal(r)
			_, err = tx.ExecContext(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,service_id,environment_id,enabled,group_id) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,document=excluded.document,name=excluded.name,enabled=excluded.enabled", r.ID, r.ProviderID, r.Revision, string(raw), r.Name, r.Destination.Service, r.Destination.Environment, secretEnabled(r.Enabled), g.ID)
			if err != nil {
				return g, err
			}
			g.References[i] = r
		}
		for id := range previous {
			n, e := used(id)
			if e != nil {
				return g, e
			}
			if n {
				return g, fmt.Errorf("%w: a removed reference is assigned to a health check; detach its credential binding first", ErrAdminConflict)
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM secret_references WHERE id=?", id); err != nil {
				return g, err
			}
		}
		g.Revision++
		g.UpdatedAt = now
	}
	action := "secret_group.update"
	if remove {
		action = "secret_group.delete"
	} else if before.Revision == 0 {
		action = "secret_group.create"
	}
	if err = adminAudit(ctx, tx, actor, action, "secret_group", g.ID, "Secret group definitions changed.", "success", before, g); err != nil {
		return g, err
	}
	if err = tx.Commit(); err != nil {
		return g, err
	}
	if remove {
		return g, nil
	}
	return d.SecretGroup(ctx, g.ID)
}
