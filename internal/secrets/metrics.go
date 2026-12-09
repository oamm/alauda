package secrets

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// Process totals have fixed names and no infrastructure or secret identifiers.
type Counters struct {
	Resolutions, Failures, LatencyUS, AuthFailures, AccessDenied, Checks, Passed, Unavailable atomic.Uint64
	CacheHits, CacheMisses, CacheExpired, CacheEvictions, CacheInvalidations, CacheCoalesced  atomic.Uint64
	CacheRefreshes, CacheRefreshPassed                                                        atomic.Uint64
	CacheEntries                                                                              atomic.Int64
}

var Metrics Counters

func (c *Counters) Resolution(start time.Time, err error) {
	c.Resolutions.Add(1)
	c.LatencyUS.Add(uint64(time.Since(start).Microseconds()))
	if err != nil {
		c.Failures.Add(1)
	}
}
func (c *Counters) Write(w io.Writer) {
	fmt.Fprintf(w, "alauda_secret_resolution_total %d\nalauda_secret_resolution_failures_total %d\nalauda_secret_resolution_duration_seconds_sum %f\nalauda_secret_provider_auth_failures_total %d\nalauda_secret_access_denied_total %d\nalauda_authenticated_checks_total %d\nalauda_authenticated_checks_passed_total %d\nalauda_secret_provider_unavailable_total %d\n", c.Resolutions.Load(), c.Failures.Load(), float64(c.LatencyUS.Load())/1e6, c.AuthFailures.Load(), c.AccessDenied.Load(), c.Checks.Load(), c.Passed.Load(), c.Unavailable.Load())
	fmt.Fprintf(w, "alauda_secret_cache_hits_total %d\nalauda_secret_cache_misses_total %d\nalauda_secret_cache_expired_total %d\nalauda_secret_cache_entries %d\nalauda_secret_cache_evictions_total %d\nalauda_secret_cache_invalidations_total %d\nalauda_secret_cache_coalesced_total %d\nalauda_secret_cache_refresh_total %d\nalauda_secret_cache_refresh_passed_total %d\n", c.CacheHits.Load(), c.CacheMisses.Load(), c.CacheExpired.Load(), c.CacheEntries.Load(), c.CacheEvictions.Load(), c.CacheInvalidations.Load(), c.CacheCoalesced.Load(), c.CacheRefreshes.Load(), c.CacheRefreshPassed.Load())
}
