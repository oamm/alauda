package discovery

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	queueCapacity       = 16384
	maxPending          = 8192
	maxPendingConsumers = 8192
	batchSize           = 128
	flushTimeout        = 2 * time.Second
	finalTimeout        = 4 * time.Second
	maxRetryAge         = time.Hour
	maxRetryDelay       = 30 * time.Second
)

// Batch is immutable across retries, including retries after an ambiguous commit.
type Batch struct {
	Writer         string
	Sequence       int64
	Updates        []Update
	ConsumerLimits ConsumerOptions
}
type Update struct {
	Key          Key
	Activity     Activity
	Unidentified int64
	Unattributed int64
	Consumers    []ConsumerActivity
}

type observation struct {
	key           Key
	at            time.Time
	consumer      Consumer
	trackConsumer bool
}

type pendingActivity struct {
	general      Activity
	unidentified int64
	unattributed int64
	consumers    map[Consumer]Activity
}
type Store interface {
	ApplyDiscoveryBatch(context.Context, Batch) error
}

type Tracker struct {
	store     Store
	interval  time.Duration
	writer    string
	queue     chan observation
	consumers ConsumerOptions
	stop      chan context.Context
	done      chan struct{}
	accepting atomic.Bool
	dropped   atomic.Uint64
	stopOnce  sync.Once
	startOnce sync.Once
}

func NewTracker(store Store, interval time.Duration, options ...ConsumerOptions) *Tracker {
	var consumers ConsumerOptions
	if len(options) > 0 {
		consumers = options[0]
	}
	return &Tracker{
		store: store, interval: interval, writer: uuid.NewString(),
		queue: make(chan observation, queueCapacity), stop: make(chan context.Context, 1), consumers: consumers,
		done: make(chan struct{}),
	}
}

func (t *Tracker) Start() {
	if t == nil {
		return
	}
	t.startOnce.Do(func() {
		t.accepting.Store(true)
		go t.run()
	})
}

// Record never waits for the collector or storage.
func (t *Tracker) Record(key Key, at time.Time) {
	t.record(observation{key: key, at: at.UTC()})
}

func (t *Tracker) RecordConsumer(key Key, at time.Time, consumer Consumer) {
	if t != nil {
		t.record(observation{key: key, at: at.UTC(), consumer: consumer, trackConsumer: t.consumers.Enabled})
	}
}

func (t *Tracker) record(update observation) {
	if t == nil || !t.accepting.Load() {
		return
	}
	select {
	case t.queue <- update:
	default:
		t.dropped.Add(1)
	}
}

func (t *Tracker) Stop(ctx context.Context) {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() {
		t.accepting.Store(false)
		t.stop <- ctx
	})
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

func (t *Tracker) run() {
	defer close(t.done)
	timer := time.NewTimer(t.interval)
	defer timer.Stop()
	pending := make(map[Key]*pendingActivity)
	consumerKeys := 0
	var sequence int64
	var batch Batch
	var failedSince, lastWarning, lastDropWarning time.Time
	var retry time.Duration

	accept := func(update observation) {
		p := pending[update.key]
		if p == nil {
			if len(pending) == maxPending {
				t.dropped.Add(1)
				return
			}
			p = &pendingActivity{}
			pending[update.key] = p
		}
		activity := Activity{Count: 1, First: update.at, Last: update.at}
		if update.trackConsumer && update.consumer.Name != "" {
			existing, found := p.consumers[update.consumer]
			if found || consumerKeys < maxPendingConsumers {
				if !found {
					if p.consumers == nil {
						p.consumers = make(map[Consumer]Activity)
					}
					consumerKeys++
				}
				p.consumers[update.consumer] = addActivity(existing, activity)
				return
			}
			p.unattributed += min(int64(1), maxCount-p.unattributed)
		} else if update.trackConsumer {
			p.unidentified += min(int64(1), maxCount-p.unidentified)
		}
		p.general = addActivity(p.general, activity)
	}

	nextBatch := func() Batch {
		updates := make([]Update, 0, min(len(pending), batchSize))
		remaining := batchSize
		for key, p := range pending {
			update := Update{Key: key, Activity: p.general, Unidentified: p.unidentified, Unattributed: p.unattributed}
			p.general = Activity{}
			p.unidentified, p.unattributed = 0, 0
			remaining--
			for consumer, activity := range p.consumers {
				if remaining == 0 {
					break
				}
				update.Activity = addActivity(update.Activity, activity)
				update.Consumers = append(update.Consumers, ConsumerActivity{Consumer: consumer, Activity: activity})
				delete(p.consumers, consumer)
				consumerKeys--
				remaining--
			}
			if len(p.consumers) == 0 {
				delete(pending, key)
			}
			if update.Activity.Count > 0 {
				updates = append(updates, update)
			}
			if remaining == 0 {
				break
			}
		}
		sort.Slice(updates, func(i, j int) bool {
			a, b := updates[i].Key, updates[j].Key
			if a.ServiceID == b.ServiceID {
				return a.EnvironmentID < b.EnvironmentID
			}
			return a.ServiceID < b.ServiceID
		})
		sequence++
		return Batch{Writer: t.writer, Sequence: sequence, Updates: updates, ConsumerLimits: t.consumers}
	}

	flush := func(ctx context.Context) error {
		for len(batch.Updates) > 0 || len(pending) > 0 {
			if len(batch.Updates) == 0 {
				batch = nextBatch()
			}
			if err := t.store.ApplyDiscoveryBatch(ctx, batch); err != nil {
				return err
			}
			batch = Batch{}
			failedSince = time.Time{}
			retry = 0
		}
		return nil
	}

	reportDropped := func(force bool) {
		if !force && !lastDropWarning.IsZero() && time.Since(lastDropWarning) < time.Minute {
			return
		}
		if dropped := t.dropped.Swap(0); dropped > 0 {
			lastDropWarning = time.Now()
			slog.Warn("Discovery insights buffer full", "discarded_requests", dropped)
		}
	}

	for {
		select {
		case update := <-t.queue:
			accept(update)
		case <-timer.C:
			ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
			err := flush(ctx)
			cancel()
			delay := t.interval
			if err != nil {
				now := time.Now()
				if failedSince.IsZero() {
					failedSince = now
				}
				if lastWarning.IsZero() || now.Sub(lastWarning) >= time.Minute {
					slog.Warn("Discovery insights persistence failed", "error", err, "pending_keys", len(pending)+len(batch.Updates))
					lastWarning = now
				}
				if now.Sub(failedSince) >= maxRetryAge {
					slog.Warn("Discovery insights batch exceeded retry window", "batch", batch.Sequence, "keys", len(batch.Updates))
					batch = Batch{}
					failedSince = time.Time{}
				}
				retry = min(max(time.Second, retry*2), maxRetryDelay)
				delay = retry
			}
			reportDropped(false)
			timer.Reset(delay)
		case ctx := <-t.stop:
			for len(t.queue) > 0 {
				accept(<-t.queue)
			}
			final, cancel := context.WithTimeout(ctx, finalTimeout)
			if err := flush(final); err != nil {
				slog.Warn("Discovery insights shutdown flush failed", "error", err, "pending_keys", len(pending)+len(batch.Updates))
			}
			cancel()
			reportDropped(true)
			return
		}
	}
}
