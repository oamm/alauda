package storage

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/company/service-registry/internal/httpaccess"
)

func TestHTTPAPIStorage(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			var d *Database
			if provider == "postgres" {
				d = postgresContractDB(t, context.Background())
			} else {
				d = newTestDatabase(t)
				t.Cleanup(func() { d.Close() })
			}
			ctx := t.Context()
			actor := AdminActor{Name: "fixture"}
			bootstrap := httpaccess.Policy{Networks: []string{"192.168.0.109"}}
			if err := d.InitializeHTTPAPI(ctx, bootstrap); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(ctx, "UPDATE application_settings SET document=? WHERE setting_key=?", `{"allowHttp":false,"allowedHttpNetworks":["192.168.0.109/32"]}`, httpAPISetting); err != nil {
				t.Fatal(err)
			}
			p, err := d.HTTPAPI(ctx)
			if err != nil || p.AllowHTTP || p.Mode != httpaccess.PrivateOnly || p.Revision != 1 || p.Networks[0] != "192.168.0.109/32" {
				t.Fatal(p, err)
			}
			p.AllowHTTP = true
			if _, err := d.SaveHTTPAPI(ctx, actor, p, false); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("missing confirmation", err)
			}
			p, err = d.SaveHTTPAPI(ctx, actor, p, true)
			if err != nil || p.Revision != 2 {
				t.Fatal(p, err)
			}
			bad := p
			bad.Networks = []string{"0.0.0.0/0"}
			if _, err = d.SaveHTTPAPI(ctx, actor, bad, true); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("invalid network admitted", err)
			}
			before, _ := d.HTTPAPI(ctx)
			if before.Revision != 2 || !before.AllowHTTP {
				t.Fatal("invalid update changed policy")
			}
			stale := p
			stale.Revision = 1
			if _, err = d.SaveHTTPAPI(ctx, actor, stale, true); !errors.Is(err, ErrAdminConflict) {
				t.Fatal("stale update admitted", err)
			}
			p.Networks = []string{}
			p, err = d.SaveHTTPAPI(ctx, actor, p, true)
			if err != nil {
				t.Fatal(err)
			}
			// A restart cannot restore bootstrap networks or disable persisted compatibility.
			if err = d.InitializeHTTPAPI(ctx, bootstrap); err != nil {
				t.Fatal(err)
			}
			p, err = d.HTTPAPI(ctx)
			if err != nil || !p.AllowHTTP || len(p.Networks) != 0 {
				t.Fatal("empty persisted list replaced by bootstrap", p, err)
			}
			var count int
			if err = d.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action='transport.http-api.update'").Scan(&count); err != nil || count != 2 {
				t.Fatal("audit not transactional", count, err)
			}
			// Two concurrent complete replacements cannot both win the same revision.
			var wg sync.WaitGroup
			results := make(chan error, 2)
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); _, e := d.SaveHTTPAPI(ctx, actor, p, true); results <- e }()
			}
			wg.Wait()
			close(results)
			wins := 0
			for e := range results {
				if e == nil {
					wins++
				}
			}
			if wins != 1 {
				t.Fatal("concurrent updates did not serialize", wins)
			}
			p, err = d.HTTPAPI(ctx)
			if err != nil {
				t.Fatal(err)
			}
			p.Mode, p.AllowHTTP = httpaccess.PrivateAndShared, false
			p.Networks = []string{"100.107.180.164"}
			if _, err := d.SaveHTTPAPI(ctx, actor, p, false); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("mode activation without confirmation", err)
			}
			p, err = d.SaveHTTPAPI(ctx, actor, p, true)
			if err != nil {
				t.Fatal(err)
			}
			bad = p
			bad.Mode = httpaccess.PrivateOnly
			if _, err := d.SaveHTTPAPI(ctx, actor, bad, true); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("invalid downgrade accepted", err)
			}
			legacy := p
			legacy.Mode = ""
			got, err := d.SaveHTTPAPI(ctx, actor, legacy, false)
			if err != nil || got.Mode != httpaccess.PrivateAndShared || got.Networks[0] != "100.107.180.164/32" {
				t.Fatal("older client lost policy mode", got, err)
			}
		})
	}
}
func TestHTTPAPIPersistenceFailureDoesNotApply(t *testing.T) {
	d := newTestDatabase(t)
	defer d.Close()
	ctx := t.Context()
	if err := d.InitializeHTTPAPI(ctx, httpaccess.Policy{}); err != nil {
		t.Fatal(err)
	}
	// A failed audit must roll back the policy in the same transaction.
	if _, err := d.Exec(ctx, "DROP TABLE audit_logs"); err != nil {
		t.Fatal(err)
	}
	p, _ := d.HTTPAPI(ctx)
	p.AllowHTTP = true
	p.Networks = []string{"10.0.0.1"}
	if _, err := d.SaveHTTPAPI(ctx, AdminActor{Name: "fixture"}, p, true); err == nil {
		t.Fatal("audit failure reported success")
	}
	actual, err := d.HTTPAPI(ctx)
	if err != nil || actual.AllowHTTP || actual.Revision != 1 {
		t.Fatal("partial apply", actual, err)
	}
}

func TestHTTPAPIRestartPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transport.db")
	ctx := t.Context()
	d, err := NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = RunMigrations(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err = d.InitializeHTTPAPI(ctx, httpaccess.Policy{}); err != nil {
		t.Fatal(err)
	}
	p, _ := d.HTTPAPI(ctx)
	p.AllowHTTP = true
	p.Mode = httpaccess.PrivateAndShared
	p.Networks = []string{"100.107.180.164"}
	p, err = d.SaveHTTPAPI(ctx, AdminActor{Name: "fixture"}, p, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Different bootstrap values must not overwrite the persisted setting.
	if err = d.InitializeHTTPAPI(ctx, httpaccess.Policy{Networks: []string{"192.168.0.109"}}); err != nil {
		t.Fatal(err)
	}
	got, err := d.HTTPAPI(ctx)
	if err != nil || got.Revision != p.Revision || !got.AllowHTTP || got.Mode != httpaccess.PrivateAndShared || got.Networks[0] != "100.107.180.164/32" {
		t.Fatal("restart lost policy", got, err)
	}
}
