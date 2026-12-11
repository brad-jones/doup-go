package src

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func policy(t *testing.T, allow, deny []string) *Policy {
	t.Helper()
	p, err := NewPolicy(allow, deny)
	require.NoError(t, err)
	return p
}

func withBotAllow(t *testing.T, p *Policy, botAllow ...string) *Policy {
	t.Helper()
	p, err := p.WithBotAllow(botAllow)
	require.NoError(t, err)
	return p
}

func check(p *Policy, host string, port uint16, ip string) string {
	return p.Check(Destination{Host: host, Port: port, IP: netip.MustParseAddr(ip)})
}

func fixedResolver(ips ...string) Resolver {
	return func(context.Context, string) ([]netip.Addr, error) {
		addrs := make([]netip.Addr, len(ips))
		for i, ip := range ips {
			addrs[i] = netip.MustParseAddr(ip)
		}
		return addrs, nil
	}
}

func TestAnEmptyAllowListAllowsEveryPublicAddress(t *testing.T) {
	open := policy(t, nil, nil)
	assert.Empty(t, check(open, "example.com", 443, "93.184.216.34"))
	assert.Equal(t,
		"example.com:443 (10.0.0.1) is not a public address & is not explicitly allowed",
		check(open, "example.com", 443, "10.0.0.1"))
}

func TestDenyWinsOverAllow(t *testing.T) {
	p := policy(t, []string{"*.example.com"}, []string{"evil.example.com"})
	assert.Empty(t, check(p, "api.example.com", 443, "1.1.1.1"))
	assert.Contains(t, check(p, "evil.example.com", 443, "1.1.1.1"), `is denied by "evil.example.com"`)
	assert.Contains(t, check(p, "other.com", 443, "1.1.1.1"), "is not in the allow list")
}

func TestNonPublicAddressesNeedAnExplicitRule(t *testing.T) {
	assert.NotEmpty(t, check(policy(t, []string{"*.corp.example"}, nil), "a.corp.example", 443, "10.0.0.1"))
	assert.Empty(t, check(policy(t, []string{"a.corp.example"}, nil), "a.corp.example", 443, "10.0.0.1"))
	assert.Empty(t, check(policy(t, []string{"10.0.0.0/8"}, nil), "a.corp.example", 443, "10.0.0.1"))
	assert.Empty(t, check(policy(t, []string{"127.0.0.1"}, nil), "127.0.0.1", 8080, "127.0.0.1"))
}

func TestTrustedRulesOnlyAllowTheirOwnNonPublicAddresses(t *testing.T) {
	trusting := func(allow ...string) *Policy {
		ghe, err := ParseRule("ghe.corp.example")
		require.NoError(t, err)
		wildcard, err := ParseRule("*.corp.example")
		require.NoError(t, err)
		return policy(t, allow, nil).Trusting(ghe, wildcard)
	}
	assert.Empty(t, check(trusting(), "ghe.corp.example", 443, "10.0.0.1"))
	assert.NotEmpty(t, check(trusting(), "other.corp.example", 443, "10.0.0.1"))
	// Trust never adds to the allow list.
	assert.Contains(t, check(trusting("a.com"), "ghe.corp.example", 443, "10.0.0.1"), "allow list")
}

func TestTheBotsAllowListIsACeilingTheAllowListCannotWiden(t *testing.T) {
	open := withBotAllow(t, policy(t, nil, nil), "*.example.com")
	assert.Empty(t, check(open, "api.example.com", 443, "1.1.1.1"))
	assert.Contains(t, check(open, "other.com", 443, "1.1.1.1"), "is not in the bot's allow list")

	// Both lists must allow it.
	both := withBotAllow(t, policy(t, []string{"api.example.com", "other.com"}, nil), "*.example.com")
	assert.Empty(t, check(both, "api.example.com", 443, "1.1.1.1"))
	assert.Contains(t, check(both, "other.com", 443, "1.1.1.1"), "bot's allow list")
	assert.Contains(t, check(both, "www.example.com", 443, "1.1.1.1"), "is not in the allow list")

	// Deny still wins, & no bot allow list means no ceiling.
	denied := withBotAllow(t, policy(t, nil, []string{"evil.example.com"}), "*.example.com")
	assert.Contains(t, check(denied, "evil.example.com", 443, "1.1.1.1"), "denied")
	assert.Empty(t, check(withBotAllow(t, policy(t, nil, nil)), "other.com", 443, "1.1.1.1"))
}

func TestTheBotsAllowListCanExplicitlyAllowNonPublicAddresses(t *testing.T) {
	bot := func(botAllow string) *Policy { return withBotAllow(t, policy(t, nil, nil), botAllow) }
	assert.Empty(t, check(bot("ghe.corp.example"), "ghe.corp.example", 443, "10.0.0.1"))
	assert.Empty(t, check(bot("10.0.0.0/8"), "a.corp.example", 443, "10.0.0.1"))
	assert.NotEmpty(t, check(bot("*.corp.example"), "a.corp.example", 443, "10.0.0.1"))
}

func TestPrechecksApplyTheBotsAllowList(t *testing.T) {
	hostOnly := withBotAllow(t, policy(t, nil, nil), "example.com")
	assert.Contains(t, hostOnly.Precheck("other.com", 443), "bot's allow list")
	assert.Empty(t, hostOnly.Precheck("example.com", 443))

	cidr := withBotAllow(t, policy(t, nil, nil), "10.0.0.0/8")
	assert.Empty(t, cidr.Precheck("anything.com", 443))
	assert.NotEmpty(t, cidr.Precheck("8.8.8.8", 443))
}

func TestPrechecksDenyWhatTheyCanWithoutResolving(t *testing.T) {
	p := policy(t, []string{"example.com"}, []string{"*.evil.com"})
	assert.NotEmpty(t, p.Precheck("x.evil.com", 443))
	assert.NotEmpty(t, p.Precheck("other.com", 443))
	assert.Empty(t, p.Precheck("Example.COM.", 443))
	assert.NotEmpty(t, p.Precheck("169.254.169.254", 80))

	// A CIDR rule can only be checked once the host is resolved.
	assert.Empty(t, policy(t, []string{"10.0.0.0/8"}, nil).Precheck("anything.com", 443))
}

func TestResolvingPicksTheFirstAllowedAddress(t *testing.T) {
	p := policy(t, nil, []string{"1.1.1.1"})
	dest, err := p.Resolve(t.Context(), "example.com", 443, fixedResolver("1.1.1.1", "10.0.0.1", "::ffff:8.8.8.8"))
	require.NoError(t, err)
	assert.Equal(t, Destination{Host: "example.com", Port: 443, IP: netip.MustParseAddr("8.8.8.8")}, dest)

	_, err = p.Resolve(t.Context(), "example.com", 443, fixedResolver("1.1.1.1"))
	assert.ErrorContains(t, err, "denied")
	_, err = p.Resolve(t.Context(), "example.com", 443, fixedResolver())
	assert.EqualError(t, err, "could not resolve example.com")
	failing := func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("nope") }
	_, err = p.Resolve(t.Context(), "example.com", 443, failing)
	assert.EqualError(t, err, "could not resolve example.com: nope")
}

func TestAnIPHostIsNotResolved(t *testing.T) {
	dest, err := policy(t, nil, nil).Resolve(t.Context(), "8.8.4.4", 53, fixedResolver("1.1.1.1"))
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("8.8.4.4"), dest.IP)
}

func TestTheCachingResolverSharesLookupsUntilTheyExpire(t *testing.T) {
	var calls atomic.Int32
	inner := func(_ context.Context, host string) ([]netip.Addr, error) {
		n := calls.Add(1) - 1
		time.Sleep(20 * time.Millisecond)
		if host == "fails.example" {
			return nil, errors.New("nope")
		}
		return []netip.Addr{netip.AddrFrom4([4]byte{1, 1, 1, byte(n)})}, nil
	}
	cached := CachingResolver(inner, 100*time.Millisecond)
	first := []netip.Addr{netip.MustParseAddr("1.1.1.0")}

	// Lookups made at once share the one resolution, as do those after it.
	var wg sync.WaitGroup
	results := make([][]netip.Addr, 2)
	for i := range results {
		wg.Go(func() {
			ips, err := cached(t.Context(), "a.example")
			assert.NoError(t, err)
			results[i] = ips
		})
	}
	wg.Wait()
	assert.Equal(t, [][]netip.Addr{first, first}, results)
	ips, err := cached(t.Context(), "a.example")
	require.NoError(t, err)
	assert.Equal(t, first, ips)
	assert.Equal(t, int32(1), calls.Load())

	// Failures aren't remembered.
	for range 2 {
		_, err := cached(t.Context(), "fails.example")
		assert.EqualError(t, err, "nope")
	}
	assert.Equal(t, int32(3), calls.Load())

	time.Sleep(150 * time.Millisecond)
	ips, err = cached(t.Context(), "a.example")
	require.NoError(t, err)
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("1.1.1.3")}, ips)
}
