package api

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

type eventReadCounter struct {
	eventHistory
	reads chan struct{}
}

func (r eventReadCounter) StreamAfter(ctx context.Context, filters storage.EventFilters, after, through int64) ([]storage.StreamEvent, error) {
	r.reads <- struct{}{}
	return r.eventHistory.StreamAfter(ctx, filters, after, through)
}

func TestEventFeedSharedReadFrequency(t *testing.T) {
	db, err := storage.NewDatabase(t.Context(), fixtureDatabasePath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RunMigrations(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Run("sqlite", func(t *testing.T) { verifyEventReaderFrequency(t, db) })
	t.Run("postgres", func(t *testing.T) {
		raw := os.Getenv("ALAUDA_TEST_POSTGRES_URL")
		if raw == "" {
			t.Skip("disposable PostgreSQL fixture is unavailable")
		}
		dsn, err := url.Parse(raw)
		if err != nil || dsn.Hostname() != "127.0.0.1" || dsn.User == nil || dsn.User.Username() != "alauda_fixture" {
			t.Skip("shared-reader counts require a disposable loopback Alauda fixture")
		}
		admin, err := storage.NewStorage(t.Context(), "postgres", dsn.String())
		if err != nil {
			t.Fatal("open isolated PostgreSQL fixture")
		}
		defer admin.Close()
		schema := "event_reader_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
			t.Fatal(err)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 3*time.Second)
			defer cancel()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		}()
		params := dsn.Query()
		params.Set("search_path", schema)
		dsn.RawQuery = params.Encode()
		isolated, err := storage.NewStorage(t.Context(), "postgres", dsn.String())
		if err != nil {
			t.Fatal("open isolated event reader schema")
		}
		defer isolated.Close()
		if err := isolated.RunMigrations(t.Context()); err != nil {
			t.Fatal(err)
		}
		verifyEventReaderFrequency(t, isolated)
	})
}

func verifyEventReaderFrequency(t *testing.T, db *storage.Database) {
	t.Helper()
	for _, count := range []int{1, 6, 10} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			history := eventReadCounter{eventHistory: storage.NewEventRepository(db), reads: make(chan struct{}, count*8)}
			feed := newEventFeed(history)
			feed.interval = 50 * time.Millisecond
			for range count {
				_, _, release, err := feed.subscribe("equivalent-scope", storage.EventFilters{}, nil, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			feed.mu.Lock()
			readers := len(feed.readers)
			feed.mu.Unlock()
			if readers != 1 {
				t.Fatalf("%d equivalent subscribers started %d readers", count, readers)
			}
			for range 3 {
				select {
				case <-history.reads:
				case <-time.After(time.Second):
					t.Fatal("the shared reader stalled")
				}
			}
			select {
			case <-history.reads:
				t.Fatal("multiple reads on one tick")
			case <-time.After(15 * time.Millisecond):
			}
			t.Logf("subscribers=%d recurring SQL reads=%d ticks=%d", count, 3, 3)
		})
	}
}

func TestEventFeedDropsOnlySlowConsumer(t *testing.T) {
	feed := newEventFeed(fullEventHistory{})
	feed.interval = 20 * time.Millisecond
	slow, _, releaseSlow, err := feed.subscribe("scope", storage.EventFilters{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSlow()
	fast, _, releaseFast, err := feed.subscribe("scope", storage.EventFilters{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFast()
	deadline := time.After(time.Second)
	for i := int64(1); i <= 3*50; i++ {
		select {
		case event, ok := <-fast:
			if !ok || event.Position != i {
				t.Fatalf("fast consumer lost event %d: %+v", i, event)
			}
		case <-deadline:
			t.Fatal("fast reader stalled behind a slow consumer")
		}
	}
	for range eventBuffer {
		if _, ok := <-slow; !ok {
			t.Fatal("slow consumer lost buffered events")
		}
	}
	select {
	case _, ok := <-slow:
		if ok {
			t.Fatal("slow consumer was not disconnected")
		}
	case <-deadline:
		t.Fatal("slow consumer was not disconnected")
	}
}

type fullEventHistory struct{ eventHistory }

func (fullEventHistory) StreamAfter(ctx context.Context, _ storage.EventFilters, after, _ int64) ([]storage.StreamEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if after >= 150 {
		return nil, errors.New("fixture ended")
	}
	batch := make([]storage.StreamEvent, 50)
	for i := range batch {
		batch[i].Position = after + int64(i+1)
	}
	return batch, nil
}
