package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func cacheFixture() CachePolicy {
	return CachePolicy{Revision: 1, Enabled: true, DefaultTTLSeconds: 300, MaxEntries: 2, RefreshOnAuthenticationFailure: true}
}

func TestCacheAbsoluteExpiryAndProviderOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache, policy := NewCache(), cacheFixture()
		e := Entry{Reference: Reference{ID: "one", Revision: 1, Enabled: true}, Provider: Provider{ID: "p", Revision: 1, Enabled: true}}
		key := CacheIdentity{ReferenceID: "one", ReferenceRevision: 1, ProviderID: "p", ProviderRevision: 1}
		calls := 0
		load := func(context.Context) (ResolvedValue, error) {
			calls++
			if calls > 1 {
				return ResolvedValue{}, Code("SecretProviderTimeout")
			}
			return ResolvedValue{Value: []byte("synthetic-secret")}, nil
		}
		resolve := func() ([]byte, Resolution, error) {
			return cache.Resolve(t.Context(), policy, key, 2*time.Minute, time.Second, load)
		}
		value, diag, err := resolve()
		if err != nil || diag.Outcome != "CacheMiss" || diag.ProviderOutcome != "ProviderResolved" {
			t.Fatalf("first resolution = %+v, %v", diag, err)
		}
		clear(value)
		time.Sleep(time.Minute)
		value, diag, err = resolve()
		if err != nil || diag.Outcome != "CacheHit" || string(value) != "synthetic-secret" || calls != 1 || *diag.ExpiresInSeconds != 60 {
			t.Fatalf("warm resolution = %+v, %v, %d provider calls", diag, err, calls)
		}
		clear(value)
		if raw, _ := json.Marshal(cache.Metadata(policy, e)); strings.Contains(string(raw), "synthetic-secret") {
			t.Fatal("cache metadata leaked a secret")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if cache.entries[key].Value.(*cacheEntry).value != nil || cache.Metadata(policy, e).Status != "Expired" {
			t.Fatal("expiry did not clear the stored value")
		}
		value, diag, err = resolve()
		if value != nil || !errors.Is(err, Code("SecretProviderTimeout")) || diag.Outcome != "CacheExpired" || diag.ProviderOutcome != "ProviderTimeout" || calls != 2 {
			t.Fatalf("expired resolution = %+v, %v, %d provider calls", diag, err, calls)
		}
	})
}

func TestCacheTTLPolicyCapacityAndLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache, policy := NewCache(), cacheFixture()
		custom, zero := 20, 0
		if policy.TTL(Reference{Enabled: true, CacheTTLSeconds: &custom}) != 20 || policy.TTL(Reference{Enabled: true, CacheTTLSeconds: &zero}) != 0 || policy.TTL(Reference{Enabled: true, Source: "Local"}) != 0 {
			t.Fatal("effective TTL is incorrect")
		}
		policy.AllowExpiredSecrets = true
		if policy.Validate() == nil {
			t.Fatal("stale mode unexpectedly accepted")
		}
		policy.AllowExpiredSecrets = false
		calls := 0
		load := func(context.Context) (ResolvedValue, error) {
			calls++
			return ResolvedValue{Value: []byte("fixture"), CredentialExpiry: time.Now().Add(time.Minute), LeaseEnds: time.Now().Add(3 * time.Second)}, nil
		}
		resolve := func(key string, ttl time.Duration) Resolution {
			t.Helper()
			v, diag, err := cache.Resolve(t.Context(), policy, CacheIdentity{ReferenceID: key}, ttl, time.Second, load)
			clear(v)
			if err != nil {
				t.Fatal(err)
			}
			return diag
		}
		const ttl = 20 * time.Second
		resolve("a", ttl)
		resolve("b", ttl)
		if hit := resolve("a", ttl); hit.Outcome != "CacheHit" || *hit.ExpiresInSeconds != 3 {
			t.Fatalf("lease did not cap TTL: %+v", hit)
		}
		resolve("c", ttl)
		if resolve("a", ttl).Outcome != "CacheMiss" || calls != 4 {
			t.Fatal("cache did not evict the oldest insertion")
		}
		time.Sleep(3 * time.Second)
		if resolve("a", ttl).Outcome != "CacheExpired" {
			t.Fatal("expired lease was reused")
		}
		policy.Revision++
		policy.DefaultTTLSeconds = 1
		if resolve("a", time.Second).Outcome != "CacheMiss" {
			t.Fatal("changed policy reused an old entry")
		}
		policy.Revision++
		policy.Enabled = false
		if resolve("a", 0).Outcome != "CacheBypassed" || len(cache.entries) != 0 {
			t.Fatal("disabled policy retained entries")
		}
	})
}

func TestCacheCoalescesWithoutSharingCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache, policy := NewCache(), cacheFixture()
		key := CacheIdentity{ReferenceID: "shared", Scope: "approved"}
		paused := make(chan struct{})
		calls := 0
		load := func(ctx context.Context) (ResolvedValue, error) {
			calls++
			select {
			case <-paused:
				return ResolvedValue{Value: []byte("fixture")}, nil
			case <-ctx.Done():
				return ResolvedValue{}, ctx.Err()
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		leader := make(chan error, 1)
		go func() {
			_, _, err := cache.Resolve(ctx, policy, key, time.Minute, time.Second, load)
			leader <- err
		}()
		synctest.Wait()
		for range 99 {
			go func() {
				value, diag, err := cache.Resolve(t.Context(), policy, key, time.Minute, time.Second, load)
				if err != nil || !diag.Coalesced || string(value) != "fixture" {
					t.Errorf("coalesced waiter = %+v, %v", diag, err)
				}
				clear(value)
			}()
		}
		synctest.Wait()
		cancel()
		if err := <-leader; !errors.Is(err, Code("SecretProviderTimeout")) {
			t.Fatal(err)
		}
		other := key
		other.Scope = "independent"
		v, diag, err := cache.Resolve(t.Context(), policy, other, time.Minute, time.Second, func(context.Context) (ResolvedValue, error) {
			return ResolvedValue{Value: []byte("other fixture")}, nil
		})
		if err != nil || diag.Coalesced || string(v) != "other fixture" {
			t.Fatal("an independent authorization scope joined the blocked flight")
		}
		clear(v)
		close(paused)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("provider calls = %d, want one", calls)
		}
	})
}

func TestCacheInvalidationFencesInFlightValues(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache, policy := NewCache(), cacheFixture()
		key := CacheIdentity{ReferenceID: "rotated"}
		paused := make(chan struct{})
		old := make(chan error, 1)
		go func() {
			_, _, err := cache.Resolve(t.Context(), policy, key, time.Minute, time.Second, func(context.Context) (ResolvedValue, error) {
				<-paused
				return ResolvedValue{Value: []byte("obsolete fixture")}, nil
			})
			old <- err
		}()
		synctest.Wait()
		cache.ForgetReference(key.ReferenceID, 1)
		current := key
		current.Invalidation = 1
		v, _, err := cache.Resolve(t.Context(), policy, current, time.Minute, time.Second, func(context.Context) (ResolvedValue, error) {
			return ResolvedValue{Value: []byte("current fixture")}, nil
		})
		clear(v)
		if err != nil {
			t.Fatal(err)
		}
		close(paused)
		if err := <-old; !errors.Is(err, Code("SecretBindingRevisionMismatch")) || cache.entries[key] != nil {
			t.Fatal("stale fill survived invalidation", err)
		}
		v, hit, err := cache.Resolve(t.Context(), policy, current, time.Minute, time.Second, nil)
		clear(v)
		if err != nil || !cache.Reject(current, hit) || cache.Reject(current, hit) {
			t.Fatal("credential rejection did not invalidate exactly the cached generation")
		}
	})
}
