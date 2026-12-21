package perf

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

var bounds = [...]time.Duration{time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, time.Second, 5 * time.Second}

type Histogram struct {
	buckets [len(bounds) + 1]atomic.Uint64
	nanos   atomic.Uint64
}

func (h *Histogram) Observe(duration time.Duration) {
	i := 0
	for i < len(bounds) && duration > bounds[i] {
		i++
	}
	h.nanos.Add(uint64(duration))
	h.buckets[i].Add(1)
}

func (h *Histogram) write(w io.Writer, name, label string) {
	var count uint64
	for i := range h.buckets {
		count += h.buckets[i].Load()
		le := "+Inf"
		if i < len(bounds) {
			le = fmt.Sprint(bounds[i].Seconds())
		}
		separator := ""
		if label != "" {
			separator = ","
		}
		fmt.Fprintf(w, "%s_bucket{%s%sle=%q} %d\n", name, label, separator, le, count)
	}
	if label != "" {
		label = "{" + label + "}"
	}
	fmt.Fprintf(w, "%s_count%s %d\n%s_sum%s %.9f\n", name, label, count, name, label, float64(h.nanos.Load())/float64(time.Second))
}

func histograms(names ...string) map[string]*Histogram {
	out := make(map[string]*Histogram, len(names))
	for _, name := range names {
		out[name] = new(Histogram)
	}
	return out
}

var HTTP = histograms("discovery", "event_watch", "catalog", "health", "agent", "execution_queue", "auth", "administration", "other")
var Phase = histograms("authentication", "authorization", "environment_authorization", "current_health", "scheduler_delay", "sql_query", "sql_execute")
var Activity = counters("credential_touch", "agent_heartbeat", "agent_sync", "agent_ack", "agent_poll", "event_read", "event_drop")
var Errors = counters("validation_failed", "permission_denied", "not_found", "server_error", "primary_instance_unavailable",
	"no_healthy_instance", "instance_unavailable", "endpoint_not_found", "environment_not_found", "service_not_found",
	"resource_conflict", "already_exists", "temporarily_unavailable", "request_too_large", "other")
var QueueDepth atomic.Int64
var LastDispatchDelayMillis atomic.Int64

func counters(names ...string) map[string]*atomic.Uint64 {
	out := make(map[string]*atomic.Uint64, len(names))
	for _, name := range names {
		out[name] = new(atomic.Uint64)
	}
	return out
}

func ObserveError(code string) {
	counter := Errors[code]
	if counter == nil {
		counter = Errors["other"]
	}
	counter.Add(1)
}

func ObserveHTTP(path string, elapsed time.Duration) {
	route := "other"
	switch {
	case strings.HasPrefix(path, "/api/v1/discovery/"):
		route = "discovery"
	case path == "/api/v1/events/watch" || path == "/registry.v1.EventService/WatchEvents":
		route = "event_watch"
	case strings.HasPrefix(path, "/api/v1/services") || strings.HasPrefix(path, "/registry.v1.CatalogService/") ||
		strings.HasPrefix(path, "/registry.v1.InstanceService/") || strings.HasPrefix(path, "/registry.v1.EndpointService/") ||
		strings.HasPrefix(path, "/registry.v1.DeploymentService/") || strings.HasPrefix(path, "/registry.v1.EnvironmentService/"):
		route = "catalog"
	case strings.HasPrefix(path, "/api/v1/health/") || strings.HasPrefix(path, "/registry.v1.HealthService/"):
		route = "health"
	case strings.HasPrefix(path, "/agent/v1/") || strings.HasPrefix(path, "/api/v1/settings/agents"):
		route = "agent"
	case strings.HasPrefix(path, "/api/v1/settings/execution-requests"):
		route = "execution_queue"
	case strings.HasPrefix(path, "/api/v1/auth/"):
		route = "auth"
	case strings.HasPrefix(path, "/api/v1/settings/") || strings.HasPrefix(path, "/api/v1/security/"):
		route = "administration"
	}
	HTTP[route].Observe(elapsed)
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func WritePerformance(w io.Writer) {
	fmt.Fprintln(w, "# TYPE registry_http_duration_seconds histogram")
	for _, key := range sortedKeys(HTTP) {
		HTTP[key].write(w, "registry_http_duration_seconds", fmt.Sprintf("route=%q", key))
	}
	fmt.Fprintln(w, "# TYPE registry_phase_duration_seconds histogram")
	for _, key := range sortedKeys(Phase) {
		Phase[key].write(w, "registry_phase_duration_seconds", fmt.Sprintf("operation=%q", key))
	}
	fmt.Fprintln(w, "# TYPE registry_activity_total counter")
	for _, key := range sortedKeys(Activity) {
		fmt.Fprintf(w, "registry_activity_total{operation=%q} %d\n", key, Activity[key].Load())
	}
	fmt.Fprintln(w, "# TYPE registry_errors_total counter")
	for _, key := range sortedKeys(Errors) {
		fmt.Fprintf(w, "registry_errors_total{code=%q} %d\n", key, Errors[key].Load())
	}
	fmt.Fprintf(w, "registry_queue_depth{queue=\"core_health\"} %d\nregistry_scheduler_last_dispatch_delay_seconds %.3f\n",
		QueueDepth.Load(), float64(LastDispatchDelayMillis.Load())/1000)
}
