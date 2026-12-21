package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/telemetry/perf"
)

const (
	eventBuffer         = 64
	maxEventReaders     = 256
	maxEventSubscribers = 1024
)

var errEventCapacity = errors.New("event stream capacity reached")
var errEventInterrupted = errors.New("event stream interrupted")

type eventHistory interface {
	StreamTail(context.Context) (int64, error)
	StreamPosition(context.Context, storage.EventFilters, string) (int64, error)
	StreamAfter(context.Context, storage.EventFilters, int64, int64) ([]storage.StreamEvent, error)
}

type eventFeed struct {
	history     eventHistory
	interval    time.Duration
	mu          sync.Mutex
	readers     map[string]*eventReader
	subscribers int
}

type eventReader struct {
	cursor      int64
	subscribers map[chan storage.StreamEvent]struct{}
	cancel      context.CancelFunc
}

func newEventFeed(history eventHistory) *eventFeed {
	return &eventFeed{history: history, interval: time.Second, readers: make(map[string]*eventReader)}
}

func (f *eventFeed) watch(ctx context.Context, filters storage.EventFilters, id string, replay bool, send func(storage.StreamEvent) error) error {
	if len(id) > 128 || strings.ContainsAny(id, "\r\n\x00") {
		return sql.ErrNoRows
	}
	scope := storage.EnvironmentAccess(ctx)
	slices.Sort(scope)
	scope = slices.Compact(scope)
	ctx = storage.WithEnvironmentAccess(ctx, scope)
	start, err := f.history.StreamTail(ctx)
	if err != nil {
		return err
	}
	cursor := start
	if replay {
		cursor = 0
	}
	if id != "" {
		cursor, err = f.history.StreamPosition(ctx, filters, id)
		if err != nil {
			return err
		}
	}
	key, _ := json.Marshal(struct {
		Filters storage.EventFilters
		Scope   []string
	}{filters, scope})
	sub, through, release, err := f.subscribe(string(key), filters, scope, start)
	if err != nil {
		return err
	}
	defer release()

	// Subscribe before durable catch-up so commits between the last history
	// page and the start of live delivery cannot be lost.
	for cursor < through {
		batch, err := f.history.StreamAfter(ctx, filters, cursor, through)
		perf.Activity["event_read"].Add(1)
		if err != nil {
			return err
		}
		for _, item := range batch {
			if err := send(item); err != nil {
				return err
			}
			cursor = item.Position
		}
		if len(batch) == 0 {
			break
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item, ok := <-sub:
			if !ok {
				return errEventInterrupted
			}
			if item.Position > cursor {
				if err := send(item); err != nil {
					return err
				}
				cursor = item.Position
			}
		}
	}
}

func (f *eventFeed) subscribe(key string, filters storage.EventFilters, scope []string, start int64) (chan storage.StreamEvent, int64, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reader := f.readers[key]
	if f.subscribers >= maxEventSubscribers || reader == nil && len(f.readers) >= maxEventReaders {
		return nil, 0, nil, errEventCapacity
	}
	if reader == nil {
		ctx, cancel := context.WithCancel(storage.WithEnvironmentAccess(context.Background(), scope))
		reader = &eventReader{cursor: start, subscribers: make(map[chan storage.StreamEvent]struct{}), cancel: cancel}
		f.readers[key] = reader
		go f.read(ctx, key, reader, filters, start)
	}
	sub := make(chan storage.StreamEvent, eventBuffer)
	reader.subscribers[sub] = struct{}{}
	f.subscribers++
	return sub, reader.cursor, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.removeSubscriber(key, reader, sub)
	}, nil
}

// removeSubscriber holds the feed lock. A slow client reconnects from its last
// delivered durable event ID. It cannot delay other clients' delivery.
func (f *eventFeed) removeSubscriber(key string, reader *eventReader, sub chan storage.StreamEvent) {
	if _, ok := reader.subscribers[sub]; !ok {
		return
	}
	delete(reader.subscribers, sub)
	close(sub)
	f.subscribers--
	if len(reader.subscribers) == 0 {
		delete(f.readers, key)
		reader.cancel()
	}
}

func (f *eventFeed) read(ctx context.Context, key string, reader *eventReader, filters storage.EventFilters, cursor int64) {
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		query, cancel := context.WithTimeout(ctx, time.Second)
		batch, err := f.history.StreamAfter(query, filters, cursor, 0)
		perf.Activity["event_read"].Add(1)
		cancel()
		f.mu.Lock()
		for sub := range reader.subscribers {
			if err != nil {
				f.removeSubscriber(key, reader, sub)
				continue
			}
			for _, item := range batch {
				select {
				case sub <- item:
					continue
				default:
					perf.Activity["event_drop"].Add(1)
					f.removeSubscriber(key, reader, sub)
				}
				break
			}
		}
		if len(batch) > 0 {
			cursor = batch[len(batch)-1].Position
			reader.cursor = cursor
		}
		f.mu.Unlock()
	}
}
