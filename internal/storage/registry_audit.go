package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
)

type registryActorKey struct{}

func WithRegistryActor(ctx context.Context, actor AdminActor) context.Context {
	return context.WithValue(ctx, registryActorKey{}, actor)
}

type registrySnapshot struct {
	ServiceID      string `json:"serviceId"`
	EnvironmentID  string `json:"environmentId"`
	AddressDigest  string `json:"addressDigest"`
	Enabled        bool   `json:"enabled"`
	EndpointCount  int    `json:"endpoints"`
	EndpointDigest string `json:"endpointDigest"`
}

func registryEndpointHash(h hash.Hash, id string, kind, port int32, path string, enabled, primary bool) {
	// JSON arrays are unambiguous and preserve field ordering. Only the final digest goes to audit.
	raw, _ := json.Marshal([]any{id, kind, port, path, enabled, primary})
	h.Write(raw)
}
func snapshotRegistry(ctx context.Context, tx *Tx, instance, service, env, host string, enabled bool) (registrySnapshot, error) {
	state := registrySnapshot{ServiceID: service, EnvironmentID: env, AddressDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(host))), Enabled: enabled}
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,port,path,enabled,primary_endpoint FROM endpoints WHERE instance_id=? AND deleted_at IS NULL ORDER BY id`, instance)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var id string
		var kind, port int32
		var path sql.NullString
		var enabled, primary bool
		if err := rows.Scan(&id, &kind, &port, &path, &enabled, &primary); err != nil {
			return state, err
		}
		registryEndpointHash(h, id, kind, port, path.String, enabled, primary)
		state.EndpointCount++
	}
	state.EndpointDigest = hex.EncodeToString(h.Sum(nil))
	return state, rows.Err()
}
