package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageSelection(t *testing.T) {
	for _, name := range []string{
		"ALAUDA_STORAGE_PROVIDER", "ALAUDA_DATABASE_URL", "REGISTRY_STORAGE_PATH",
		"ALAUDA_POSTGRES_HOST", "ALAUDA_POSTGRES_PORT", "ALAUDA_POSTGRES_USER",
		"ALAUDA_POSTGRES_PASSWORD", "ALAUDA_POSTGRES_DATABASE", "ALAUDA_POSTGRES_SSLMODE",
	} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct {
		name, yaml, provider, connection, host, legacyPath string
		wantProvider, wantConnection, wantError            string
	}{
		{name: "unconfigured", wantProvider: "sqlite", wantConnection: "./data/registry.db"},
		{name: "legacy SQLite path", yaml: "storage: {path: ./old.db}", wantProvider: "sqlite", wantConnection: "./old.db"},
		{name: "legacy environment path", legacyPath: "./mounted/registry.db", wantProvider: "sqlite", wantConnection: "./mounted/registry.db"},
		{name: "configured SQLite connection in container", yaml: "storage: {provider: sqlite, connectionString: './old.db'}", legacyPath: "/data/alauda.db", wantProvider: "sqlite", wantConnection: "./old.db"},
		{name: "explicit SQLite wins over PostgreSQL variables", provider: "sqlite", host: "pg.example", wantProvider: "sqlite", wantConnection: "./data/registry.db"},
		{name: "configured PostgreSQL", yaml: "storage: {provider: postgres, connectionString: 'postgres://db.example/registry?sslmode=verify-full'}", wantProvider: "postgres", wantConnection: "postgres://db.example/registry?sslmode=verify-full"},
		{name: "legacy PostgreSQL URL", connection: "postgresql://db.example/registry?sslmode=verify-full", wantProvider: "postgres", wantConnection: "postgresql://db.example/registry?sslmode=verify-full"},
		{name: "invalid provider takes precedence", provider: "invalid", host: "pg.example", wantError: "unsupported storage provider"},
		{name: "missing explicit PostgreSQL configuration", provider: "postgres", wantError: "requires an explicit connection"},
		{name: "incompatible URL", provider: "sqlite", connection: "postgres://db.example/registry", wantError: "SQLite requires a database file path"},
		{name: "external authentication without inline password", provider: "postgres", host: "pg.example", wantProvider: "postgres", wantConnection: "postgres://registry@pg.example:5432/registry?sslmode=verify-full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(configPath, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("REGISTRY_CONFIG", configPath)
			t.Setenv("ALAUDA_STORAGE_PROVIDER", tc.provider)
			t.Setenv("ALAUDA_DATABASE_URL", tc.connection)
			t.Setenv("ALAUDA_POSTGRES_HOST", tc.host)
			t.Setenv("REGISTRY_STORAGE_PATH", tc.legacyPath)
			cfg, err := Load()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected %s, got %v", tc.wantError, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Storage.Provider != tc.wantProvider || cfg.Storage.Connection != tc.wantConnection {
				t.Fatalf("unexpected storage provider or connection for %s", tc.name)
			}
		})
	}
}

func TestPostgresOverridesKeepTLSParameters(t *testing.T) {
	t.Setenv("ALAUDA_POSTGRES_PORT", "6543")
	dsn := postgresConnectionFromEnvironment("postgresql://user@db.example/registry?sslmode=verify-full&sslrootcert=%2Fca.pem")
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Port() != "6543" || parsed.Query().Get("sslrootcert") != "/ca.pem" || parsed.Query().Get("sslmode") != "verify-full" {
		t.Fatal("PostgreSQL connection options changed")
	}
}
