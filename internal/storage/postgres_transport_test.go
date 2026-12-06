package storage

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/company/service-registry/internal/config"
)

func TestPostgresTransportAgainstLocalServers(t *testing.T) {
	clearURL, tlsURL, ca := os.Getenv("ALAUDA_TEST_POSTGRES_URL"), os.Getenv("ALAUDA_TEST_POSTGRES_TLS_URL"), os.Getenv("ALAUDA_TEST_TRANSPORT_CA")
	if clearURL == "" || tlsURL == "" || ca == "" {
		t.Skip("isolated PostgreSQL transport fixture not configured")
	}
	for _, tc := range []struct {
		name, dsn, mode, trust, host string
		wantTLS, available           bool
	}{
		{"disabled ignores ambient CA", clearURL, "disable", "", "", false, true},
		{"known CA and identity", tlsURL, "verify-full", ca, "", true, true},
		{"untrusted certificate", tlsURL, "verify-full", "system", "", false, false},
		{"wrong identity", tlsURL, "verify-full", ca, "localhost", false, false},
		{"trusted CA without identity check", tlsURL, "verify-ca", ca, "localhost", true, true},
		{"encrypted", tlsURL, "require", "", "", true, true},
		{"no fallback", clearURL, "require", "", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PGSSLROOTCERT", "")
			if tc.mode == "disable" {
				t.Setenv("PGSSLROOTCERT", "missing-transport-ca.pem")
			}
			dsn, err := url.Parse(tc.dsn)
			if err != nil {
				t.Fatal("invalid fixture URL")
			}
			q := dsn.Query()
			q.Set("sslmode", tc.mode)
			if tc.trust != "" {
				q.Set("sslrootcert", tc.trust)
			}
			if tc.host != "" {
				q.Set("host", tc.host)
			}
			dsn.RawQuery = q.Encode()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			db, err := Open(ctx, config.StorageConfig{Provider: "postgres", Connection: dsn.String()})
			if !tc.available {
				if err == nil {
					db.Close()
					t.Fatal("unexpected connection success")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var encrypted bool
			if err := db.QueryRow(ctx, "SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()").Scan(&encrypted); err != nil || encrypted != tc.wantTLS {
				t.Fatalf("server reported encrypted=%t, error=%v", encrypted, err)
			}
		})
	}
}
