// Package authenticated provides an authenticated, loopback-only registry fixture for handler tests.
package authenticated

import (
	"context"
	"net/http"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

func Routes(t *testing.T, mux *http.ServeMux, db *storage.Database, register func(*http.ServeMux, *storage.Database, *config.Config)) {
	t.Helper()
	repo := auth.NewRepository(db)
	name := uuid.NewString()
	user, err := repo.CreateUser(context.Background(), auth.CreateUserInput{Username: name, Email: name + "@example.test", DisplayName: "Test administrator", Password: uuid.NewString(), Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
	key, err := repo.CreateToken(context.Background(), auth.CreateTokenInput{UserID: user.ID, Name: "local fixture", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	inner := http.NewServeMux()
	register(inner, db, &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{AllowedNetworks: []string{"127.0.0.1/32", "::1/128"}}})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			r.Header.Set("Authorization", "Bearer "+key.Secret)
		}
		inner.ServeHTTP(w, r)
	}))
}
