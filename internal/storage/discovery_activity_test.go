package storage

import (
	"context"
	"fmt"
	"github.com/company/service-registry/internal/testutil"
	"math"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/discovery"
	"github.com/google/uuid"
)

func runDiscoveryStorageContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	repo := NewServiceRepository(db)
	makeEnvironment := func() *v1.Environment {
		env, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: uuid.NewString(), Name: "Discovery test"})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	env, other := makeEnvironment(), makeEnvironment()
	makeService := func(name string) *v1.Service {
		item, err := repo.Create(ctx, &v1.CreateServiceRequest{Name: name, DisplayName: name, Tags: map[string]string{"team": "platform"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, scope := range []*v1.Environment{env, other} {
			if _, err = NewDeploymentRepository(db).Create(ctx, &v1.CreateDeploymentRequest{ServiceId: item.Id, EnvironmentId: scope.Id}); err != nil {
				t.Fatal(err)
			}
		}
		return item
	}
	recent, idle, inactive, never := makeService("a-recent"), makeService("b-idle"), makeService("c-inactive"), makeService("d-never")
	now := time.Now().UTC().Truncate(time.Microsecond)
	key := discovery.Key{ServiceID: recent.Id, EnvironmentID: env.Id}
	seen := func(service, environment string, count int64, at time.Time) discovery.Update {
		return discovery.Update{Key: discovery.Key{ServiceID: service, EnvironmentID: environment}, Activity: discovery.Activity{Count: count, Last: at}}
	}
	first := discovery.Batch{Writer: "initial", Sequence: 1, Updates: []discovery.Update{
		seen(recent.Id, env.Id, 5, now), seen(recent.Id, other.Id, 50, now),
		seen(idle.Id, env.Id, 3, now.Add(-time.Hour)), seen(inactive.Id, env.Id, 9, now.Add(-24*time.Hour)),
	}}
	if err := db.ApplyDiscoveryBatch(ctx, first); err != nil {
		t.Fatal(err)
	}
	// Replay a receipt after commit without acknowledging it to the caller.
	if err := db.ApplyDiscoveryBatch(ctx, first); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- db.ApplyDiscoveryBatch(ctx, discovery.Batch{Writer: fmt.Sprintf("replica-%d", i), Sequence: 1, Updates: []discovery.Update{
				{Key: key, Activity: discovery.Activity{Count: 2, Last: now.Add(-time.Duration(i) * time.Second)}},
			}})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	activity, err := repo.DiscoveryActivity(ctx, recent.Id, env.Id)
	if err != nil || activity.Count != 37 || !activity.Last.Equal(now) {
		t.Fatalf("concurrent updates = %+v, %v", activity, err)
	}
	scoped := WithEnvironmentAccess(ctx, []string{env.Id})
	activity, err = repo.DiscoveryActivity(scoped, recent.Id, "")
	if err != nil || activity.Count != 37 {
		t.Fatalf("scoped activity = %+v, %v", activity, err)
	}
	activity, err = repo.DiscoveryActivity(ctx, recent.Id, "")
	if err != nil || activity.Count != 87 {
		t.Fatalf("global activity = %+v, %v", activity, err)
	}
	activity, err = repo.DiscoveryActivity(ctx, never.Id, env.Id)
	if err != nil || activity.Count != 0 || !activity.Last.IsZero() {
		t.Fatalf("unrecorded service = %+v, %v", activity, err)
	}

	q := ServiceCatalogQuery{EnvironmentID: env.Id, PageSize: 4, TrackingEnabled: true, RecentCutoff: now.Add(-time.Hour), InactiveCutoff: now.Add(-24 * time.Hour)}
	checkPage := func(q ServiceCatalogQuery, totalWant int, ids ...string) {
		t.Helper()
		rows, next, total, err := repo.QueryCatalog(scoped, q)
		if err != nil || len(rows) != len(ids) || total != totalWant {
			t.Fatalf("page %+v, next %q, total %d: %v", rows, next, total, err)
		}
		for i, id := range ids {
			if rows[i].Service.Id != id {
				t.Fatalf("page index %d = %s, want %s", i, rows[i].Service.Id, id)
			}
		}
	}
	q.Sort = "discovered-desc"
	checkPage(q, 4, recent.Id, idle.Id, inactive.Id, never.Id)
	q.Sort = "discovered-asc"
	checkPage(q, 4, inactive.Id, idle.Id, recent.Id, never.Id)
	q.Sort = "discovery-count-asc"
	checkPage(q, 4, never.Id, idle.Id, inactive.Id, recent.Id)
	q.Sort = "discovery-count-desc"
	q.PageSize, q.Offset = 1, 1
	checkPage(q, 4, inactive.Id)
	q.Offset = 10
	checkPage(q, 4)
	q.Offset, q.PageSize, q.Activity, q.Tag, q.Health = 0, 4, discovery.Idle, "team: platform", "healthy"
	q.HealthStates = map[string]string{idle.Id: "Healthy", inactive.Id: "Healthy"}
	checkPage(q, 1, idle.Id)
	q.Activity, q.Tag, q.Health = discovery.Inactive, "", ""
	checkPage(q, 1, inactive.Id)
	q.Activity = discovery.Never
	checkPage(q, 1, never.Id)
	q.TrackingEnabled = false
	checkPage(q, 0)

	if err := repo.Delete(ctx, recent.Id); err != nil {
		t.Fatal(err)
	}
	recreated := makeService("a-recent")
	if err := db.ApplyDiscoveryBatch(ctx, discovery.Batch{Writer: "queued-before-delete", Sequence: 1, Updates: []discovery.Update{seen(recent.Id, env.Id, 1, now.Add(time.Second))}}); err != nil {
		t.Fatal(err)
	}
	activity, err = repo.DiscoveryActivity(ctx, recreated.Id, env.Id)
	if err != nil || activity.Count != 0 || !activity.Last.IsZero() {
		t.Fatalf("replacement got deleted service's activity: %+v, %v", activity, err)
	}

	if err := db.ApplyDiscoveryBatch(ctx, discovery.Batch{Writer: "large-counters", Sequence: 1, Updates: []discovery.Update{
		seen(recreated.Id, env.Id, math.MaxInt64, now),
		seen(recreated.Id, other.Id, 1, now),
	}}); err != nil {
		t.Fatal(err)
	}
	activity, err = repo.DiscoveryActivity(ctx, recreated.Id, "")
	if err != nil || activity.Count != math.MaxInt64 {
		t.Fatalf("signed 64-bit rollup = %+v, %v", activity, err)
	}
}

func TestDiscoveryActivitySurvivesReopeningSQLite(t *testing.T) {
	ctx := context.Background()
	path := testutil.DatabasePath(t)
	db, err := NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	env, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "runtime", Name: "Runtime"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewServiceRepository(db).Create(ctx, &v1.CreateServiceRequest{Name: "kept", DisplayName: "Kept"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	batch := discovery.Batch{Writer: "first-process", Sequence: 1, Updates: []discovery.Update{
		{Key: discovery.Key{ServiceID: service.Id, EnvironmentID: env.Id}, Activity: discovery.Activity{Count: 4, Last: at}},
	}}
	if err = db.ApplyDiscoveryBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.ApplyDiscoveryBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	got, err := NewServiceRepository(reopened).DiscoveryActivity(ctx, service.Id, env.Id)
	if err != nil || got.Count != 4 || !got.Last.Equal(at) {
		t.Fatalf("reopened activity %+v, %v", got, err)
	}
}
