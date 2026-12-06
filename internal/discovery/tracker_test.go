package discovery

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestDiscoveryClassificationBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		at      time.Time
		enabled bool
		want    string
	}{
		{"unrecorded", time.Time{}, true, Never},
		{"disabled without history", time.Time{}, false, ""},
		{"before recent boundary", now.Add(-2*time.Hour + time.Microsecond), true, Recent},
		{"at recent boundary", now.Add(-2 * time.Hour), true, Idle},
		{"before inactive boundary", now.Add(-48*time.Hour + time.Microsecond), true, Idle},
		{"at inactive boundary", now.Add(-48 * time.Hour), true, Inactive},
		{"disabled with history", now.Add(-48 * time.Hour), false, Inactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Describe(Activity{Last: tc.at}, now, tc.enabled, 2*time.Hour, 48*time.Hour)
			if got.Status != tc.want || got.TrackingEnabled != tc.enabled {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

type testBatchStore func(context.Context, Batch) error

func (store testBatchStore) ApplyDiscoveryBatch(ctx context.Context, batch Batch) error {
	return store(ctx, batch)
}

func TestCollectorRetryKeepsImmutableReceiptAndTimestamp(t *testing.T) {
	first := make(chan Batch, 1)
	persisted := make(chan Batch, 1)
	var attempts int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tracker := NewTracker(testBatchStore(func(_ context.Context, batch Batch) error {
		attempts++
		if attempts == 1 {
			first <- batch
			return errors.New("commit acknowledgement unavailable")
		}
		persisted <- batch
		return nil
	}), 20*time.Millisecond, DefaultConsumerOptions())
	tracker.Start()
	defer tracker.Stop(ctx)
	key := Key{ServiceID: "service", EnvironmentID: "env"}
	now := time.Now().UTC()
	for i := range 500 {
		tracker.RecordConsumer(key, now.Add(-time.Duration(i)*time.Second), Consumer{Name: "order-service"})
	}
	var a Batch
	select {
	case a = <-first:
	case <-ctx.Done():
		t.Fatal("first flush did not run")
	}
	var retry Batch
	select {
	case retry = <-persisted:
	case <-ctx.Done():
		t.Fatal("collector did not retry")
	}
	if !reflect.DeepEqual(a, retry) || len(retry.Updates) != 1 || retry.Updates[0].Activity.Count != 500 || !retry.Updates[0].Activity.Last.Equal(now) {
		t.Fatalf("retry failed to preserve batch: original %+v, retry %+v", a, retry)
	}
	consumers := retry.Updates[0].Consumers
	if len(consumers) != 1 || consumers[0].Consumer.Name != "order-service" ||
		consumers[0].Activity.Count != 500 || !consumers[0].Activity.First.Equal(now.Add(-499*time.Second)) {
		t.Fatalf("retry failed to preserve attribution: %+v", consumers)
	}
}

func TestCollectorConcurrentRecordsAndShutdownFlush(t *testing.T) {
	var persisted Batch
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tracker := NewTracker(testBatchStore(func(_ context.Context, batch Batch) error {
		persisted = batch
		return nil
	}), time.Hour)
	tracker.Start()
	key := Key{ServiceID: "svc", EnvironmentID: "env"}
	now := time.Now().UTC()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 100 {
				tracker.Record(key, now.Add(-time.Duration(i)*time.Second))
			}
		}()
	}
	wg.Wait()
	tracker.Stop(ctx)
	if len(persisted.Updates) != 1 || persisted.Updates[0].Activity.Count != 2000 || !persisted.Updates[0].Activity.Last.Equal(now) {
		t.Fatalf("shutdown batch = %+v", persisted)
	}
}
