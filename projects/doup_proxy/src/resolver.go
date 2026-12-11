package src

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Resolver resolves a host to every IP address it has.
type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

// DNSCacheTTL is how long CachingResolver remembers what the OS resolved by default. The OS doesn't give the record's
// TTL, this is short enough to follow a host that moves & long enough to cover a burst of requests.
const DNSCacheTTL = 30 * time.Second

// SystemResolver resolves with net.DefaultResolver, which is Go's own resolver when built without cgo.
func SystemResolver() Resolver {
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
}

// CachingResolver remembers what resolver resolved each host to for ttl, & has lookups of a host that's being
// resolved wait for that rather than resolve it again. Failures are not remembered. Resolving can be slow, eg: ~50ms
// a lookup in a docker container, which would otherwise be paid by every request.
func CachingResolver(resolver Resolver, ttl time.Duration) Resolver {
	type entry struct {
		at  time.Time
		ips []netip.Addr
	}
	var (
		mu      sync.Mutex
		entries = map[string]entry{}
		group   singleflight.Group
	)
	cached := func(host string) ([]netip.Addr, bool) {
		mu.Lock()
		defer mu.Unlock()
		found, ok := entries[host]
		return found.ips, ok && time.Since(found.at) < ttl
	}
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		if ips, ok := cached(host); ok {
			return slices.Clone(ips), nil
		}
		// One caller giving up must not fail the others waiting on the same lookup.
		lookup := group.DoChan(host, func() (any, error) {
			// A lookup that finished between the check above & now has already remembered it.
			if ips, ok := cached(host); ok {
				return ips, nil
			}
			ips, err := resolver(context.WithoutCancel(ctx), host)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			for known, entry := range entries {
				if time.Since(entry.at) >= ttl {
					delete(entries, known)
				}
			}
			entries[host] = entry{at: time.Now(), ips: ips}
			return ips, nil
		})
		select {
		case result := <-lookup:
			if result.Err != nil {
				return nil, result.Err
			}
			return slices.Clone(result.Val.([]netip.Addr)), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
