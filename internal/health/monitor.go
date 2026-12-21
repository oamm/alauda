package health

import (
	"context"
	"hash/fnv"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/telemetry/perf"
)

type Store interface {
	ListDueHealthCheckTargets(context.Context, int) ([]Target, error)
	RecordHealthResult(context.Context, *registryv1.HealthCheck, *registryv1.HealthResult) (*registryv1.HealthStateView, error)
}

type scheduledClaims interface {
	ClaimHealthCheck(context.Context, *registryv1.HealthCheck, bool) (func(), bool, error)
}

type scheduleLookahead interface {
	ListHealthCheckSchedule(context.Context, time.Time, int) ([]Target, error)
}

func ScheduleDelay(check *registryv1.HealthCheck) time.Duration {
	interval := time.Duration(check.IntervalSeconds) * time.Second
	jitter, _ := strconv.Atoi(check.Metadata["jitterSeconds"])
	if jitter > 0 && jitter <= 3600 {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(check.Id))
		interval += time.Duration(hash.Sum32()%uint32(jitter+1)) * time.Second
	}
	return interval
}

type MonitorConfig struct {
	WorkerCount   int
	CheckInterval time.Duration
	QueueCapacity int
	BatchSize     int
}

type Monitor struct {
	store    Store
	executor *Executor
	cfg      MonitorConfig

	cancel     context.CancelFunc
	done       chan struct{}
	once       sync.Once
	started    bool
	interval   atomic.Int64
	reschedule chan struct{}
}

func NewMonitor(store Store, executor *Executor, cfg MonitorConfig) *Monitor {
	if executor == nil {
		executor = NewPolicyExecutor(TargetPolicy{})
	}
	if cfg.WorkerCount <= 0 {
		cfg.WorkerCount = 1
	}
	if cfg.CheckInterval <= 0 {
		cfg.CheckInterval = 10 * time.Second
	}
	if cfg.QueueCapacity <= 0 {
		cfg.QueueCapacity = 100
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = cfg.QueueCapacity
	}
	monitor := &Monitor{
		store:      store,
		executor:   executor,
		cfg:        cfg,
		done:       make(chan struct{}),
		reschedule: make(chan struct{}, 1),
	}
	monitor.interval.Store(int64(cfg.CheckInterval))
	return monitor
}

func (m *Monitor) SetCheckInterval(interval time.Duration) {
	if interval <= 0 || m.interval.Swap(int64(interval)) == int64(interval) {
		return
	}
	select {
	case m.reschedule <- struct{}{}:
	default:
	}
}

func (m *Monitor) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.started = true
	queue := make(chan Target, m.cfg.QueueCapacity)

	var workers sync.WaitGroup
	workers.Add(m.cfg.WorkerCount)
	for i := 0; i < m.cfg.WorkerCount; i++ {
		go func() {
			defer workers.Done()
			m.worker(ctx, queue)
		}()
	}

	go func() {
		defer close(m.done)
		m.schedule(ctx, queue)
		close(queue)
		workers.Wait()
	}()
}

func (m *Monitor) Stop() {
	m.once.Do(func() {
		if !m.started {
			return
		}
		if m.cancel != nil {
			m.cancel()
		}
		<-m.done
	})
}

func (m *Monitor) schedule(ctx context.Context, queue chan<- Target) {
	ticker := time.NewTicker(time.Duration(m.interval.Load()))
	defer ticker.Stop()
	due := time.NewTimer(time.Hour)
	due.Stop()
	defer due.Stop()
	var pending []Target
	var dueSignal <-chan time.Time
	dispatch := func() {
		due.Stop()
		dueSignal = nil
		for len(pending) > 0 {
			target := pending[0]
			if delay := time.Until(target.DueAt); delay > 0 {
				due.Reset(delay)
				dueSignal = due.C
				return
			}
			select {
			case <-ctx.Done():
				return
			case queue <- target:
				perf.QueueDepth.Store(int64(len(queue)))
				pending = pending[1:]
			default:
				slog.Warn("health check queue full")
				return
			}
		}
	}
	refresh := func() {
		planner, ok := m.store.(scheduleLookahead)
		if !ok {
			m.enqueueDue(ctx, queue)
			return
		}
		through := time.Now().Add(time.Duration(m.interval.Load()))
		targets, err := planner.ListHealthCheckSchedule(ctx, through, m.cfg.BatchSize)
		if err != nil {
			slog.Warn("failed to load health check schedule", slog.Any("error", err))
			return
		}
		pending = targets
		slices.SortStableFunc(pending, func(a, b Target) int { return a.DueAt.Compare(b.DueAt) })
		dispatch()
	}

	refresh()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.reschedule:
			ticker.Reset(time.Duration(m.interval.Load()))
			refresh()
		case <-ticker.C:
			refresh()
		case <-dueSignal:
			dispatch()
		}
	}
}

func (m *Monitor) enqueueDue(ctx context.Context, queue chan<- Target) {
	targets, err := m.store.ListDueHealthCheckTargets(ctx, m.cfg.BatchSize)
	if err != nil {
		slog.Warn("failed to load due health checks", slog.Any("error", err))
		return
	}

	for _, target := range targets {
		select {
		case <-ctx.Done():
			return
		case queue <- target:
		default:
			slog.Warn("health check queue full", slog.String("check_id", target.Check.GetId()))
			return
		}
	}
}

func (m *Monitor) worker(ctx context.Context, queue <-chan Target) {
	for {
		select {
		case <-ctx.Done():
			return
		case target, ok := <-queue:
			if !ok {
				return
			}
			perf.QueueDepth.Store(int64(len(queue)))
			if !target.DueAt.IsZero() {
				delay := max(0, time.Since(target.DueAt))
				perf.LastDispatchDelayMillis.Store(delay.Milliseconds())
				perf.Phase["scheduler_delay"].Observe(delay)
			}
			m.executeScheduled(ctx, target)
		}
	}
}

func (m *Monitor) executeScheduled(ctx context.Context, target Target) {
	if claims, ok := m.store.(scheduledClaims); ok {
		release, acquired, err := claims.ClaimHealthCheck(ctx, target.Check, true)
		if err != nil || !acquired {
			return
		}
		defer release()
	}
	ctx = secrets.WithAuthority(ctx, secrets.Authority{Actor: "Core scheduler", Execute: true})
	result := m.executor.Execute(ctx, target)
	if result.GetErrorType() == "busy" || result.GetErrorType() == "canceled" {
		return
	}
	if _, err := m.store.RecordHealthResult(ctx, target.Check, result); err != nil {
		slog.Warn("failed to record health result", slog.String("check_id", target.Check.GetId()), slog.Any("error", err))
	}
}
