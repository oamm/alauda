package storage

import (
	"context"
	"encoding/json"
	"github.com/company/service-registry/internal/secrets"
	"time"
)

func secretLifecycle(ctx context.Context, tx *Tx, actor AdminActor, id string, reference bool) (secrets.Lifecycle, error) {
	now := time.Now().UTC()
	l := secrets.Lifecycle{CreatedAt: now, UpdatedAt: now, CreatedBy: actor.Name, UpdatedBy: actor.Name}
	if id != "" {
		query := "SELECT document FROM secret_providers WHERE id=?"
		if reference {
			query = "SELECT document FROM secret_references WHERE id=?"
		}
		var raw string
		if err := tx.QueryRowContext(ctx, query, id).Scan(&raw); err != nil {
			return l, err
		}
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return l, err
		}
		l.UpdatedAt, l.UpdatedBy = now, actor.Name
	}
	return l, nil
}
