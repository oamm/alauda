package auth

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/telemetry/perf"
	"github.com/company/service-registry/internal/testutil"
)

func TestCredentialLastUseAcrossRepositories(t *testing.T) {
	ctx := t.Context()
	path := testutil.DatabasePath(t)
	open := func(ctx context.Context) *storage.Database {
		db, err := storage.NewDatabase(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	db := open(ctx)
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	replicas := []*Repository{NewRepository(db), NewRepository(open(ctx))}
	user, err := replicas[0].CreateUser(ctx, CreateUserInput{
		Username: "audit-user", Email: "audit@example.test", DisplayName: "Audit", Password: "password", Role: RoleAdministrator,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := replicas[0].CreateToken(ctx, CreateTokenInput{UserID: user.ID, Name: "Audit"})
	if err != nil {
		t.Fatal(err)
	}
	attempts := perf.Activity["credential_touch"]
	start := attempts.Load()
	for i := range 100 {
		if _, _, err := replicas[i%2].FindTokenBySecret(ctx, token.Secret); err != nil {
			t.Fatal(err)
		}
	}
	if got := attempts.Load() - start; got != 1 {
		t.Fatalf("100 authenticated requests issued %d metadata updates", got)
	}

	previous := time.Now().UTC().Add(-2 * time.Minute)
	raw := sql.NullString{String: previous.Format(time.RFC3339Nano), Valid: true}
	if _, err := db.Exec(ctx, "UPDATE api_tokens SET last_used_at=? WHERE id=?", raw, token.Token.ID); err != nil {
		t.Fatal(err)
	}
	first := previous.Add(time.Minute)
	replicas[0].touchLastUse(ctx, touchToken, token.Token.ID, raw, first)
	var touches sync.WaitGroup
	for i := range 12 {
		touches.Add(1)
		go func() {
			defer touches.Done()
			replicas[i%2].touchLastUse(ctx, touchToken, token.Token.ID, raw, first.Add(time.Duration(i+1)*time.Millisecond))
		}()
	}
	touches.Wait()
	stored, err := replicas[1].GetToken(ctx, token.Token.ID)
	if err != nil || stored.LastUsedAt == nil || !stored.LastUsedAt.Equal(first) {
		t.Fatalf("stale observations changed the winning metadata value: %v, %v", stored, err)
	}
	if err := replicas[0].RevokeToken(ctx, token.Token.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := replicas[1].FindTokenBySecret(ctx, token.Secret); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoked token was not rejected by second repository: %v", err)
	}
}
