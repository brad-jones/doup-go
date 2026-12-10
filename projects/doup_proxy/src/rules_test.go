package src

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func matches(t *testing.T, rule, host string, port uint16, ip string) bool {
	t.Helper()
	parsed, err := ParseRule(rule)
	require.NoError(t, err)
	dest := Destination{Host: host, Port: port}
	if ip != "" {
		dest.IP = netip.MustParseAddr(ip)
	}
	return parsed.Matches(dest)
}

func TestHostsMatchExactly(t *testing.T) {
	assert.True(t, matches(t, "example.com", "example.com", 443, ""))
	assert.True(t, matches(t, "Example.COM.", "example.com.", 443, ""))
	assert.False(t, matches(t, "example.com", "api.example.com", 443, ""))
	assert.False(t, matches(t, "example.com", "badexample.com", 443, ""))
}

func TestWildcardsMatchSubdomainsOnly(t *testing.T) {
	assert.True(t, matches(t, "*.example.com", "api.example.com", 443, ""))
	assert.True(t, matches(t, "*.example.com", "a.b.example.com", 443, ""))
	assert.False(t, matches(t, "*.example.com", "example.com", 443, ""))
	assert.False(t, matches(t, "*.example.com", "badexample.com", 443, ""))
}

func TestPortsLimitARule(t *testing.T) {
	assert.True(t, matches(t, "example.com:8443", "example.com", 8443, ""))
	assert.False(t, matches(t, "example.com:8443", "example.com", 443, ""))
	assert.True(t, matches(t, "1.2.3.4:80", "1.2.3.4", 80, ""))
	assert.False(t, matches(t, "1.2.3.4:80", "1.2.3.4", 81, ""))
	assert.True(t, matches(t, "[::1]:8080", "::1", 8080, ""))
	assert.True(t, matches(t, "[::1]:8080", "[::1]", 8080, ""))
	assert.False(t, matches(t, "[::1]:8080", "::1", 80, ""))
}

func TestCidrsMatchTheResolvedIPOrAnIPHost(t *testing.T) {
	assert.True(t, matches(t, "10.0.0.0/8", "internal.example", 443, "10.1.2.3"))
	assert.True(t, matches(t, "10.0.0.0/8", "10.9.9.9", 443, ""))
	assert.False(t, matches(t, "10.0.0.0/8", "internal.example", 443, "11.0.0.1"))
	assert.False(t, matches(t, "10.0.0.0/8", "internal.example", 443, ""))
	assert.True(t, matches(t, "fd00::/8", "x", 443, "fd12::1"))
	assert.True(t, matches(t, "1.2.3.4", "x", 443, "1.2.3.4"))
	assert.True(t, matches(t, "0.0.0.0/0", "x", 443, "8.8.8.8"))
	assert.False(t, matches(t, "0.0.0.0/0", "x", 443, "::1"))
}

func TestIPv4MappedAddressesAreUnmapped(t *testing.T) {
	assert.True(t, matches(t, "10.0.0.0/8", "x", 443, "::ffff:10.0.0.1"))
	assert.True(t, matches(t, "::ffff:10.0.0.0/104", "x", 443, "10.0.0.1"))
	assert.True(t, IsNonPublicIP(netip.MustParseAddr("::ffff:127.0.0.1")))
}

func TestInvalidRulesAreRejected(t *testing.T) {
	for _, rule := range []string{
		"", "  ", "-bad.com", "bad-.com", "a..b", "exa mple.com", "example.com:0", "example.com:70000",
		"example.com:x", "10.0.0.0/33", "10.0.0.0/x", "nope/8", "[1.2.3.4]", "[::1", "::1:80:", "*.",
		"http://example.com", "fe80::1%eth0",
	} {
		_, err := ParseRule(rule)
		assert.Error(t, err, "%q should be invalid", rule)
	}
}

func TestRuleErrorsNameTheRule(t *testing.T) {
	_, err := ParseRule("10.0.0.0/33")
	var ruleErr *RuleError
	require.ErrorAs(t, err, &ruleErr)
	assert.Equal(t, "10.0.0.0/33", ruleErr.Rule)
	assert.Regexp(t, `^10\.0\.0\.0/33: `, err.Error())
}

func TestRuleKinds(t *testing.T) {
	rules, err := ParseRules([]string{"*.a.com", "a.com", "1.2.3.4"})
	require.NoError(t, err)
	assert.True(t, rules[0].IsWildcard() && rules[0].IsHost())
	assert.True(t, !rules[1].IsWildcard() && rules[1].IsHost())
	assert.False(t, rules[2].IsHost())
	assert.Equal(t, "*.a.com", rules[0].String())

	_, err = ParseRules([]string{"a.com", "not a host"})
	assert.Error(t, err)
}

func TestNonPublicIPsAreRecognised(t *testing.T) {
	for _, ip := range []string{
		"127.0.0.1", "10.0.0.1", "169.254.169.254", "192.168.1.1", "172.16.0.1", "::1", "fe80::1", "fd00::1",
	} {
		assert.True(t, IsNonPublicIP(netip.MustParseAddr(ip)), ip)
	}
	for _, ip := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111"} {
		assert.False(t, IsNonPublicIP(netip.MustParseAddr(ip)), ip)
	}
}
