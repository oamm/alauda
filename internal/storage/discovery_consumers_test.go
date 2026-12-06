package storage

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/discovery"
)

func runConsumerStorageContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	repo := NewServiceRepository(db)
	envRepo := NewEnvironmentRepository(db)
	stage, err := envRepo.Create(ctx, &v1.CreateEnvironmentRequest{Key: "consumer-stage", Name: "Stage"})
	if err != nil {
		t.Fatal(err)
	}
	prod, err := envRepo.Create(ctx, &v1.CreateEnvironmentRequest{Key: "consumer-prod", Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	makeService := func(name string, envs ...*v1.Environment) *v1.Service {
		t.Helper()
		svc, err := repo.Create(ctx, &v1.CreateServiceRequest{Name: name, DisplayName: name})
		if err != nil {
			t.Fatal(err)
		}
		for _, env := range envs {
			if _, err = NewDeploymentRepository(db).Create(ctx, &v1.CreateDeploymentRequest{ServiceId: svc.Id, EnvironmentId: env.Id}); err != nil {
				t.Fatal(err)
			}
		}
		return svc
	}
	target := makeService("consumer-target", stage, prod)
	other := makeService("consumer-other", stage)
	order := makeService("order-consumer", stage, prod)
	now := time.Now().UTC().Truncate(time.Microsecond)
	limits := discovery.DefaultConsumerOptions()
	limits.MaxConsumersPerService = 2
	limits.MaxConsumerRelationships = 3
	batch := func(writer string, target, env string, c discovery.Consumer, n int64, at time.Time) discovery.Batch {
		activity := discovery.Activity{Count: n, First: at, Last: at}
		return discovery.Batch{Writer: writer, Sequence: 1, ConsumerLimits: limits, Updates: []discovery.Update{
			{Key: discovery.Key{ServiceID: target, EnvironmentID: env}, Activity: activity, Consumers: []discovery.ConsumerActivity{{Consumer: c, Activity: activity}}},
		}}
	}
	apply := func(b discovery.Batch) {
		t.Helper()
		if err := db.ApplyDiscoveryBatch(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	history := discovery.Batch{Writer: "pre-attribution", Sequence: 1, Updates: []discovery.Update{
		{Key: discovery.Key{ServiceID: target.Id, EnvironmentID: stage.Id}, Activity: discovery.Activity{Count: 5, Last: now}},
	}}
	apply(history)
	stageConsumer := discovery.Consumer{Name: order.Name, Namespace: stage.Key}
	apply(batch("initial-consumer", target.Id, stage.Id, stageConsumer, 4, now))
	var wg sync.WaitGroup
	failures := make(chan error, 12)
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			failures <- db.ApplyDiscoveryBatch(ctx, batch(fmt.Sprintf("writer-%d", i), target.Id, stage.Id, discovery.Consumer{Name: fmt.Sprintf("ext-%02d", i)}, 1, now))
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	old := batch("retry-consumer", target.Id, stage.Id, stageConsumer, 2, now.Add(-time.Hour))
	apply(old)
	apply(old)
	apply(batch("namespaced-consumer", other.Id, stage.Id, discovery.Consumer{Name: order.Name, Namespace: prod.Key}, 1, now))
	apply(batch("global-cap", other.Id, stage.Id, discovery.Consumer{Name: "blocked-by-global-cap"}, 1, now))
	apply(discovery.Batch{Writer: "unnamed", Sequence: 1, Updates: []discovery.Update{
		{Key: discovery.Key{ServiceID: target.Id, EnvironmentID: stage.Id}, Activity: discovery.Activity{Count: 3, Last: now}, Unidentified: 3},
	}})

	got, err := repo.ConsumerSummary(ctx, target.Id, "")
	if err != nil || got.Known != 2 || got.Identified != 7 || got.Unidentified != 3 || got.Unattributed != 11 || got.Historical != 5 || got.Activity.Count != 26 {
		t.Fatalf("summary=%+v, %v", got, err)
	}
	got, err = repo.ConsumerSummary(ctx, other.Id, "")
	if err != nil || got.Known != 1 || got.Unattributed != 1 {
		t.Fatalf("global cap summary=%+v, %v", got, err)
	}
	var totals ConsumerRelationshipTotals
	observed := ConsumerRelationshipQuery{ServiceID: target.Id, EnvironmentID: stage.Id, PageSize: 1, Sort: "count", ObservedFrom: now, Totals: &totals}
	page, all, err := repo.ConsumerRelationships(ctx, observed)
	if err != nil || all != 2 || len(page) != 1 || page[0].Count != 6 || page[0].Category == nil || totals.Registered != 1 || totals.External != 1 || totals.Discoveries != 7 {
		t.Fatalf("bounded ranking with totals=%+v, %+v, %d, %v", page, totals, all, err)
	}
	observed.ObservedTo, observed.ObservedFrom = now.Add(-time.Microsecond), time.Time{}
	_, all, err = repo.ConsumerRelationships(ctx, observed)
	if err != nil || all != 0 || totals.Discoveries != 0 {
		t.Fatalf("last observation bound should exclude relationships with older first observations: %+v, %d, %v", totals, all, err)
	}
	query := ConsumerRelationshipQuery{ServiceID: target.Id, PageSize: 1, Sort: "count", Search: "order"}
	rows, total, err := repo.ConsumerRelationships(ctx, query)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ServiceID != order.Id || rows[0].Count != 6 ||
		!rows[0].First.Equal(now.Add(-time.Hour)) || !rows[0].Last.Equal(now) {
		t.Fatalf("first/last registered row = %+v, total %d, %v", rows, total, err)
	}
	query.Search, query.Offset = "", 1
	rows, total, err = repo.ConsumerRelationships(ctx, query)
	if err != nil || len(rows) != 1 || total != 2 || rows[0].ServiceID != "" {
		t.Fatalf("page 2 = %+v, %d, %v", rows, total, err)
	}
	query.Offset = 4
	_, total, err = repo.ConsumerRelationships(ctx, query)
	if err != nil || total != 2 {
		t.Fatalf("empty page total %d: %v", total, err)
	}
	query = ConsumerRelationshipQuery{ServiceID: order.Id, Outgoing: true, PageSize: 10}
	rows, total, err = repo.ConsumerRelationships(ctx, query)
	if err != nil || len(rows) != 2 || total != 2 {
		t.Fatalf("outgoing=%+v, %d, %v", rows, total, err)
	}
	scoped := WithEnvironmentAccess(ctx, []string{stage.Id})
	rows, total, err = repo.ConsumerRelationships(scoped, query)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ServiceID != target.Id {
		t.Fatalf("restricted outgoing=%+v, %d, %v", rows, total, err)
	}
	query = ConsumerRelationshipQuery{ServiceID: other.Id, PageSize: 10, Kind: "EXTERNAL"}
	rows, total, err = repo.ConsumerRelationships(scoped, query)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ServiceID != "" {
		t.Fatalf("canonical link crosses scope: %+v, %d, %v", rows, total, err)
	}
	if err := repo.Delete(ctx, target.Id); err != nil {
		t.Fatal(err)
	}
	replacement := makeService(target.Name, stage)
	apply(batch("deleted-target", target.Id, stage.Id, stageConsumer, 1, now))
	got, err = repo.ConsumerSummary(ctx, replacement.Id, stage.Id)
	if err != nil || got.Activity.Count != 0 {
		t.Fatalf("replacement=%+v, %v", got, err)
	}
}
