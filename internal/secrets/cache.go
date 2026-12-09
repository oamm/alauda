package secrets

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

const MaxCacheTTLSeconds = 86400
const maxSecretBytes = 8192
const maxCacheFlights = 32

type CachePolicy struct {
	Revision                       int64 `json:"revision"`
	Enabled                        bool  `json:"enabled"`
	DefaultTTLSeconds              int   `json:"defaultTTLSeconds"`
	MaxEntries                     int   `json:"maxEntries"`
	RefreshOnAuthenticationFailure bool  `json:"refreshOnAuthenticationFailure"`
	AllowExpiredSecrets            bool  `json:"allowExpiredSecrets"`
	StaleGraceSeconds              int   `json:"staleGraceSeconds"`
}

func (p CachePolicy) Validate() error {
	if p.DefaultTTLSeconds < 0 || p.DefaultTTLSeconds > MaxCacheTTLSeconds || p.MaxEntries < 1 || p.MaxEntries > 10000 {
		return errors.New("use a TTL of 0–86400 seconds and a capacity of 1–10000 entries")
	}
	if p.AllowExpiredSecrets || p.StaleGraceSeconds != 0 {
		return errors.New("stale secret use is unavailable")
	}
	return nil
}

func (p CachePolicy) TTL(ref Reference) int {
	if !p.Enabled || !ref.Enabled || ref.Source == "Local" {
		return 0
	}
	if ref.CacheTTLSeconds != nil {
		return *ref.CacheTTLSeconds
	}
	return p.DefaultTTLSeconds
}

func ValidCacheTTL(ttl *int) bool {
	return ttl == nil || *ttl >= 0 && *ttl <= MaxCacheTTLSeconds
}

// ResolvedValue transfers ownership of Value to its caller. An adapter can
// optionally implement ExpiringAdapter when its returned value carries a lease.
type ResolvedValue struct {
	Value                       []byte
	CredentialExpiry, LeaseEnds time.Time
}

type ExpiringAdapter interface {
	Adapter
	ResolveWithExpiry(context.Context, Entry, Profile) (ResolvedValue, error)
}

func (v ResolvedValue) ValidUntil() time.Time {
	if v.CredentialExpiry.IsZero() || !v.LeaseEnds.IsZero() && v.LeaseEnds.Before(v.CredentialExpiry) {
		return v.LeaseEnds
	}
	return v.CredentialExpiry
}

// CacheIdentity contains revisions and digests of authorization metadata only.
type CacheIdentity struct {
	ReferenceID, ProviderID, Scope                    string
	ReferenceRevision, Invalidation, ProviderRevision int64
	GroupID, BindingRevision                          string
	GroupRevision                                     int64
}

type Resolution struct {
	Source           string `json:"source"`
	Outcome          string `json:"outcome"`
	ProviderOutcome  string `json:"providerOutcome,omitempty"`
	AgeSeconds       *int64 `json:"ageSeconds,omitempty"`
	ExpiresInSeconds *int64 `json:"expiresInSeconds,omitempty"`
	Coalesced        bool   `json:"coalesced,omitempty"`
	validUntil       time.Time
	generation       uint64
}

func (r Resolution) Valid(now time.Time) bool {
	return r.validUntil.IsZero() || now.Before(r.validUntil)
}

type CacheMetadata struct {
	Status              string     `json:"status"`
	EffectiveTTLSeconds int        `json:"effectiveTTLSeconds"`
	LastResolved        *time.Time `json:"lastResolved,omitempty"`
	ExpiresAt           *time.Time `json:"expiresAt,omitempty"`
}

type cacheEntry struct {
	key               CacheIdentity
	value             []byte
	resolved, expires time.Time
	generation        uint64
}

type cacheFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	entry   cacheEntry
	err     error
}

// Cache owns all cached buffers. Consumers receive their own mutable copy.
// FIFO bounds both values and expired diagnostic metadata.
type Cache struct {
	mu              sync.Mutex
	policy          CachePolicy
	entries         map[CacheIdentity]*list.Element
	order           list.List
	flights         map[CacheIdentity]*cacheFlight
	active          int
	generation      uint64
	timer           *time.Timer
	timerAt         time.Time
	timerGeneration uint64
}

func NewCache() *Cache {
	return &Cache{entries: make(map[CacheIdentity]*list.Element), flights: make(map[CacheIdentity]*cacheFlight)}
}

func (c *Cache) applyLocked(policy CachePolicy) bool {
	if policy.Revision < c.policy.Revision {
		return false
	}
	if policy.Revision != c.policy.Revision {
		c.invalidateLocked(func(CacheIdentity) bool { return true })
	}
	c.policy = policy
	return true
}

func (c *Cache) Apply(policy CachePolicy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.applyLocked(policy)
}

func (c *Cache) dropValue(e *cacheEntry) {
	if e.value != nil {
		clear(e.value)
		e.value = nil
		Metrics.CacheEntries.Add(-1)
	}
}

func (c *Cache) removeLocked(el *list.Element) {
	e := el.Value.(*cacheEntry)
	c.dropValue(e)
	delete(c.entries, e.key)
	c.order.Remove(el)
}

func (c *Cache) invalidateLocked(match func(CacheIdentity) bool) {
	for key, el := range c.entries {
		if match(key) {
			c.removeLocked(el)
			Metrics.CacheInvalidations.Add(1)
		}
	}
	for key, flight := range c.flights {
		if match(key) {
			delete(c.flights, key)
			flight.cancel()
		}
	}
	if len(c.entries) == 0 && c.timer != nil {
		c.timer.Stop()
		c.timer, c.timerAt = nil, time.Time{}
		c.timerGeneration++
	}
}

// ForgetReference drops obsolete entries and flights from this process.
func (c *Cache) ForgetReference(id string, revision int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(func(key CacheIdentity) bool { return key.ReferenceID == id && key.Invalidation < revision })
}

func (c *Cache) ForgetDefinition(id string, revision int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(func(key CacheIdentity) bool { return key.ReferenceID == id && key.ReferenceRevision < revision })
}

func (c *Cache) ForgetProvider(id string, revision int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(func(key CacheIdentity) bool { return key.ProviderID == id && key.ProviderRevision < revision })
}

func (c *Cache) ForgetGroup(id string, revision int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(func(key CacheIdentity) bool { return key.GroupID == id && key.GroupRevision < revision })
}

func (c *Cache) ForgetBinding(revision string) {
	if revision == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateLocked(func(key CacheIdentity) bool { return key.BindingRevision == revision })
}

// Reject discards only the generation the target actually rejected.
func (c *Cache) Reject(key CacheIdentity, resolution Resolution) bool {
	if resolution.generation == 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.entries[key]; el != nil && el.Value.(*cacheEntry).generation == resolution.generation {
		c.removeLocked(el)
		Metrics.CacheInvalidations.Add(1)
		return true
	}
	return false
}

func (c *Cache) expireLocked(e *cacheEntry, now time.Time) {
	if e.value != nil && !now.Before(e.expires) {
		c.dropValue(e)
		Metrics.CacheExpired.Add(1)
	}
}

func (c *Cache) scheduleLocked(at time.Time) {
	if !c.timerAt.IsZero() && !at.Before(c.timerAt) {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timerAt = at
	c.timerGeneration++
	generation := c.timerGeneration
	c.timer = time.AfterFunc(time.Until(at), func() { c.expire(generation) })
}

func (c *Cache) expire(generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.timerGeneration {
		return
	}
	c.timer, c.timerAt = nil, time.Time{}
	now := time.Now()
	var earliest time.Time
	for el := c.order.Front(); el != nil; el = el.Next() {
		entry := el.Value.(*cacheEntry)
		c.expireLocked(entry, now)
		if entry.value != nil && (earliest.IsZero() || entry.expires.Before(earliest)) {
			earliest = entry.expires
		}
	}
	if !earliest.IsZero() {
		c.scheduleLocked(earliest)
	}
}

func (c *Cache) Metadata(policy CachePolicy, e Entry) CacheMetadata {
	status := CacheMetadata{Status: "Not cached", EffectiveTTLSeconds: policy.TTL(e.Reference)}
	if !e.Provider.Enabled && e.Reference.Source != "Local" {
		status.Status = "Not available"
	} else if status.EffectiveTTLSeconds == 0 {
		status.Status = "Disabled"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.applyLocked(policy) || status.Status != "Not cached" {
		return status
	}
	now := time.Now()
	for el := c.order.Back(); el != nil; el = el.Prev() {
		elem := el.Value.(*cacheEntry)
		if elem.key.ReferenceID != e.Reference.ID || elem.key.ReferenceRevision != e.Reference.Revision || elem.key.Invalidation != e.CacheRevision || elem.key.ProviderID != e.Provider.ID || elem.key.ProviderRevision != e.Provider.Revision {
			continue
		}
		c.expireLocked(elem, now)
		resolved, expires := elem.resolved, elem.expires
		if status.LastResolved == nil {
			status = CacheMetadata{"Expired", status.EffectiveTTLSeconds, &resolved, &expires}
		}
		if elem.value != nil {
			return CacheMetadata{"Cached", status.EffectiveTTLSeconds, &resolved, &expires}
		}
	}
	return status
}

func ProviderOutcome(err error) string {
	switch Diagnostic(err) {
	case "SecretProviderTimeout":
		return "ProviderTimeout"
	case "SecretProviderUnavailable":
		return "ProviderUnavailable"
	case "SecretAccessDenied", "SecretProviderAuthenticationFailed":
		return "ProviderAccessDenied"
	default:
		if err == nil {
			return "ProviderResolved"
		}
		return string(Diagnostic(err))
	}
}

func resolveValue(ctx context.Context, load func(context.Context) (ResolvedValue, error)) (ResolvedValue, error) {
	v, err := load(ctx)
	expires := v.ValidUntil()
	if err == nil && (len(v.Value) == 0 || len(v.Value) > maxSecretBytes || !expires.IsZero() && !time.Now().Before(expires)) {
		err = Code("SecretResolutionFailed")
	}
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		err = Code("SecretProviderTimeout")
	}
	if err != nil {
		clear(v.Value)
		v = ResolvedValue{}
	}
	return v, err
}

// Resolve is called only after admission. The load callback must use the supplied
// context for its live guard and provider request. The caller revalidates before use.
func (c *Cache) Resolve(ctx context.Context, policy CachePolicy, key CacheIdentity, ttl, timeout time.Duration, load func(context.Context) (ResolvedValue, error)) ([]byte, Resolution, error) {
	info := Resolution{Source: "Provider", Outcome: "CacheMiss"}
	if ctx.Err() != nil {
		return nil, info, Code("SecretProviderTimeout")
	}
	c.mu.Lock()
	if !c.applyLocked(policy) {
		c.mu.Unlock()
		return nil, info, Code("SecretBindingRevisionMismatch")
	}
	if !policy.Enabled {
		ttl = 0
	}
	if ttl == 0 {
		info.Outcome = "CacheBypassed"
	} else if el := c.entries[key]; el != nil {
		e := el.Value.(*cacheEntry)
		now := time.Now()
		c.expireLocked(e, now)
		if e.value != nil {
			age, remaining := int64(now.Sub(e.resolved)/time.Second), int64(e.expires.Sub(now)/time.Second)
			copy := bytes.Clone(e.value)
			info := Resolution{Source: "MemoryCache", Outcome: "CacheHit", AgeSeconds: &age, ExpiresInSeconds: &remaining, validUntil: e.expires, generation: e.generation}
			c.mu.Unlock()
			Metrics.CacheHits.Add(1)
			return copy, info, nil
		}
		info.Outcome = "CacheExpired"
	}
	if ttl != 0 {
		Metrics.CacheMisses.Add(1)
	}
	f := c.flights[key]
	if f == nil {
		if c.active >= maxCacheFlights {
			c.mu.Unlock()
			info.ProviderOutcome = "ProviderUnavailable"
			return nil, info, Code("SecretProviderUnavailable")
		}
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		f = &cacheFlight{done: make(chan struct{}), cancel: cancel}
		c.flights[key] = f
		c.active++
		go c.fill(work, key, f, ttl, load)
	} else {
		info.Coalesced = true
		Metrics.CacheCoalesced.Add(1)
	}
	f.waiters++
	c.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-f.done:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f.waiters--
	if f.waiters == 0 {
		defer clear(f.entry.value)
		if c.flights[key] == f {
			delete(c.flights, key)
			f.cancel()
		}
	}
	if ctx.Err() != nil {
		info.ProviderOutcome = "ProviderTimeout"
		return nil, info, Code("SecretProviderTimeout")
	}
	info.ProviderOutcome = ProviderOutcome(f.err)
	info.validUntil = f.entry.expires
	info.generation = f.entry.generation
	return bytes.Clone(f.entry.value), info, f.err
}

func (c *Cache) fill(ctx context.Context, key CacheIdentity, f *cacheFlight, ttl time.Duration, load func(context.Context) (ResolvedValue, error)) {
	defer f.cancel()
	v, err := resolveValue(ctx, load)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active--
	defer close(f.done)
	if c.flights[key] != f || ctx.Err() != nil {
		clear(v.Value)
		// An invalidated or abandoned flight cannot publish credentials.
		f.err = Code("SecretBindingRevisionMismatch")
		if c.flights[key] == f {
			delete(c.flights, key)
			f.err = Code("SecretProviderTimeout")
		}
		return
	}
	delete(c.flights, key)
	f.err = err
	if err != nil {
		return
	}
	now := time.Now()
	if ttl == 0 {
		f.entry = cacheEntry{value: v.Value, expires: v.ValidUntil()}
		return
	}
	expires, hard := now.Add(ttl), v.ValidUntil()
	if !hard.IsZero() && hard.Before(expires) {
		expires = hard
	}
	if !now.Before(expires) {
		clear(v.Value)
		f.err = Code("SecretResolutionFailed")
		return
	}
	c.generation++
	f.entry = cacheEntry{key, v.Value, now, expires, c.generation}
	entry := f.entry
	entry.value = bytes.Clone(entry.value)
	if old := c.entries[key]; old != nil {
		c.removeLocked(old)
	}
	for len(c.entries) >= c.policy.MaxEntries {
		c.removeLocked(c.order.Front())
		Metrics.CacheEvictions.Add(1)
	}
	c.entries[key] = c.order.PushBack(&entry)
	Metrics.CacheEntries.Add(1)
	c.scheduleLocked(expires)
}
