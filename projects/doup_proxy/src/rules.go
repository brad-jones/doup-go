package src

import (
	"net/netip"
	"strconv"
	"strings"
)

// Rule is one entry of an allow or deny list, or of the hosts of a secret. It is one of:
//
//   - `example.com`: exactly that host.
//   - `*.example.com`: any subdomain of example.com, but not example.com itself.
//   - `1.2.3.4`, `::1`: exactly that IP address.
//   - `10.0.0.0/8`, `fd00::/8`: any IP address in that range.
//
// A host or a single IP address may also be limited to one port, eg: `example.com:8443`, `1.2.3.4:80` or
// `[::1]:8080`.
type Rule struct {
	source   string
	host     string
	wildcard bool
	prefix   netip.Prefix
	port     uint16
}

// RuleError is why a rule could not be parsed. It holds the rule as written, which is never a secret.
type RuleError struct {
	Rule   string
	Reason string
}

func (e *RuleError) Error() string {
	return e.Rule + ": " + e.Reason
}

// Destination is where a request is going: the host it was addressed to & once resolved, the IP address it is sent
// to. IP is the zero netip.Addr until resolved.
type Destination struct {
	Host string
	Port uint16
	IP   netip.Addr
}

// ParseRule parses an entry of an allow or deny list, see Rule for the forms it takes.
func ParseRule(entry string) (Rule, error) {
	fail := func(reason string) (Rule, error) {
		return Rule{}, &RuleError{Rule: entry, Reason: reason}
	}
	text := strings.ToLower(strings.TrimSpace(entry))
	if text == "" {
		return fail("must not be empty")
	}

	if rest, ok := strings.CutPrefix(text, "["); ok {
		ip, after, ok := strings.Cut(rest, "]")
		if !ok {
			return fail("is missing its closing `]`")
		}
		addr, ok := parseAddr(ip)
		if !ok || !addr.Is6() {
			return fail("is not an IPv6 address")
		}
		var port uint16
		if after != "" {
			p, ok := strings.CutPrefix(after, ":")
			if port, ok = parsePort(p, ok); !ok {
				return fail("does not have a valid port")
			}
		}
		return Rule{source: entry, prefix: singlePrefix(addr), port: port}, nil
	}

	if ip, length, ok := strings.Cut(text, "/"); ok {
		addr, ok := parseAddr(ip)
		if !ok {
			return fail("is not a CIDR range, the address is not an IP address")
		}
		bits, err := strconv.ParseUint(length, 10, 8)
		if !isDigits(length) || err != nil || int(bits) > addr.BitLen() {
			return fail("is not a CIDR range, the prefix length is invalid")
		}
		return Rule{source: entry, prefix: newPrefix(addr, int(bits))}, nil
	}

	if addr, ok := parseAddr(text); ok {
		return Rule{source: entry, prefix: singlePrefix(addr)}, nil
	}

	host := text
	var port uint16
	if i := strings.LastIndexByte(text, ':'); i >= 0 {
		var ok bool
		host = text[:i]
		if port, ok = parsePort(text[i+1:], true); !ok {
			return fail("does not have a valid port")
		}
	}
	if addr, ok := parseAddr(host); ok {
		if addr.Is6() {
			return fail("an IPv6 address with a port must be written as `[address]:port`")
		}
		return Rule{source: entry, prefix: singlePrefix(addr), port: port}, nil
	}
	host, wildcard := strings.CutPrefix(host, "*.")
	if !wildcard {
		host = strings.TrimSuffix(host, ".")
	}
	if !isHost(host) {
		return fail("is not a host, IP address or CIDR range")
	}
	return Rule{source: entry, host: host, wildcard: wildcard, port: port}, nil
}

// ParseRules parses every entry, failing with the RuleError of the first invalid one.
func ParseRules(entries []string) ([]Rule, error) {
	rules := make([]Rule, 0, len(entries))
	for _, entry := range entries {
		rule, err := ParseRule(entry)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// String returns the rule as written.
func (r Rule) String() string {
	return r.source
}

// IsWildcard reports whether it is a host rule with a wildcard, eg: `*.example.com`.
func (r Rule) IsWildcard() bool {
	return r.wildcard
}

// IsHost reports whether it is a host rule, rather than an IP address or CIDR range.
func (r Rule) IsHost() bool {
	return r.host != ""
}

// Matches reports whether the rule matches dest. A host rule matches the host the request was addressed to, a CIDR
// rule matches the IP address it is sent to (or the host when it was addressed to an IP address).
func (r Rule) Matches(dest Destination) bool {
	if r.port != 0 && r.port != dest.Port {
		return false
	}
	host := NormalizeHost(dest.Host)
	switch {
	case r.wildcard:
		prefix, ok := strings.CutSuffix(host, r.host)
		return ok && len(prefix) > 1 && strings.HasSuffix(prefix, ".")
	case r.host != "":
		return host == r.host
	}
	if addr, ok := parseAddr(host); ok && prefixContains(r.prefix, addr) {
		return true
	}
	return dest.IP.IsValid() && prefixContains(r.prefix, dest.IP)
}

// NormalizeHost lower cases host & drops IPv6 brackets & a trailing dot.
func NormalizeHost(host string) string {
	host = strings.TrimRight(strings.TrimLeft(host, "["), "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

var nonPublic = func() []netip.Prefix {
	ranges := []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"224.0.0.0/4", "240.0.0.0/4", "::/128", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
		"2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8",
	}
	prefixes := make([]netip.Prefix, len(ranges))
	for i, cidr := range ranges {
		p := netip.MustParsePrefix(cidr)
		prefixes[i] = newPrefix(p.Addr(), p.Bits())
	}
	return prefixes
}()

// IsNonPublicIP reports whether ip is loopback, private, link-local (eg: cloud metadata), reserved or otherwise not
// on the internet.
func IsNonPublicIP(ip netip.Addr) bool {
	for _, prefix := range nonPublic {
		if prefixContains(prefix, ip) {
			return true
		}
	}
	return false
}

// newPrefix masks addr to bits. An IPv4-mapped range (`::ffff:a.b.c.d/96+`) is the IPv4 range it maps, as addresses
// are compared unmapped.
func newPrefix(addr netip.Addr, bits int) netip.Prefix {
	if addr.Is4In6() && bits >= 96 {
		return netip.PrefixFrom(addr.Unmap(), bits-96).Masked()
	}
	return netip.PrefixFrom(addr, bits).Masked()
}

func singlePrefix(addr netip.Addr) netip.Prefix {
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen())
}

func prefixContains(prefix netip.Prefix, ip netip.Addr) bool {
	return prefix.IsValid() && prefix.Contains(ip.WithZone("").Unmap())
}

// parseAddr parses an IP address without a zone, as a rule never has one.
func parseAddr(text string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(text)
	return addr, err == nil && addr.Zone() == ""
}

func parsePort(text string, ok bool) (uint16, bool) {
	if !ok || !isDigits(text) {
		return 0, false
	}
	port, err := strconv.ParseUint(text, 10, 16)
	return uint16(port), err == nil && port != 0
}

func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, b := range []byte(text) {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

// isHost reports whether host is a dot separated list of labels of `[a-z0-9_-]`, none starting or ending with `-`.
func isHost(host string) bool {
	if host == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, b := range []byte(label) {
			if (b < 'a' || b > 'z') && (b < '0' || b > '9') && b != '_' && b != '-' {
				return false
			}
		}
	}
	return true
}
