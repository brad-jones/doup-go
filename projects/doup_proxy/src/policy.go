package src

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Policy decides where a session's requests may go.
//
// Deny always wins. An empty allow list allows every destination, a non-empty one only those it matches. The bot
// config's allow list works the same way, but on top of the allow list: a destination must be allowed by both, so a
// repo's config can never widen it.
//
// Addresses that are not on the internet (loopback, private, link-local, ...) are denied even when allowed, unless
// they are explicitly allowed by an IP/CIDR rule or by a non-wildcard host rule. This keeps a plugin from reaching
// the docker host, other containers & cloud metadata endpoints, including through DNS that it controls.
type Policy struct {
	allow    []Rule
	deny     []Rule
	botAllow []Rule
	// trusted are host rules from the bot config (eg: a secret's hosts) whose non-public addresses count as explicitly
	// allowed, eg: a GitHub Enterprise server on a private network. They never add to allow.
	trusted []Rule
}

// NewPolicy fails with the *RuleError of the first invalid rule.
func NewPolicy(allow, deny []string) (*Policy, error) {
	allowRules, err := ParseRules(allow)
	if err != nil {
		return nil, err
	}
	denyRules, err := ParseRules(deny)
	if err != nil {
		return nil, err
	}
	return &Policy{allow: allowRules, deny: denyRules}, nil
}

// WithBotAllow also requires destinations to match these rules when there are any, whatever the allow list says.
// Like the allow list, a non-wildcard IP/CIDR/host rule explicitly allows non-public addresses, as only the bot config
// sets them. Fails with the *RuleError of the first invalid rule.
func (p *Policy) WithBotAllow(botAllow []string) (*Policy, error) {
	rules, err := ParseRules(botAllow)
	if err != nil {
		return nil, err
	}
	p.botAllow = rules
	return p, nil
}

// Trusting also counts the non-public addresses of what these non-wildcard rules match as explicitly allowed. For
// rules only the bot config can set, eg: a secret's hosts, so a repo's config can never use them to reach private
// networks.
func (p *Policy) Trusting(rules ...Rule) *Policy {
	for _, rule := range rules {
		if !rule.IsWildcard() {
			p.trusted = append(p.trusted, rule)
		}
	}
	return p
}

// Check checks a destination whose IP address is known, returning why it is denied, empty when it is allowed.
func (p *Policy) Check(dest Destination) string {
	if rule, ok := firstMatch(p.deny, dest, false); ok {
		return fmt.Sprintf("%s is denied by %q", describe(dest), rule.String())
	}
	allowed := matching(p.allow, dest)
	if len(p.allow) > 0 && len(allowed) == 0 {
		return describe(dest) + " is not in the allow list"
	}
	botAllowed := matching(p.botAllow, dest)
	if len(p.botAllow) > 0 && len(botAllowed) == 0 {
		return describe(dest) + " is not in the bot's allow list"
	}
	_, trusted := firstMatch(p.trusted, dest, false)
	explicit := anyNonWildcard(allowed) || anyNonWildcard(botAllowed) || trusted
	if dest.IP.IsValid() && IsNonPublicIP(dest.IP) && !explicit {
		return describe(dest) + " is not a public address & is not explicitly allowed"
	}
	return ""
}

// Precheck checks what can be checked before resolving the host, so obviously denied requests fail early. Returns why
// it is denied, empty when it may yet be allowed.
func (p *Policy) Precheck(host string, port uint16) string {
	host = NormalizeHost(host)
	if ip, ok := parseAddr(host); ok {
		return p.Check(Destination{Host: host, Port: port, IP: ip.Unmap()})
	}
	dest := Destination{Host: host, Port: port}
	if rule, ok := firstMatch(p.deny, dest, true); ok {
		return fmt.Sprintf("%s is denied by %q", describe(dest), rule.String())
	}
	// Only host rules can be checked without an address, any other rule may still match once resolved.
	decided := func(rules []Rule) bool {
		for _, rule := range rules {
			if !rule.IsHost() {
				return false
			}
		}
		return len(rules) > 0
	}
	if decided(p.allow) && len(matching(p.allow, dest)) == 0 {
		return describe(dest) + " is not in the allow list"
	}
	if decided(p.botAllow) && len(matching(p.botAllow, dest)) == 0 {
		return describe(dest) + " is not in the bot's allow list"
	}
	return ""
}

// Resolve resolves host & picks the first of its addresses that is allowed. The request must then be sent to exactly
// that address, so a second DNS lookup can't send it somewhere else. The error is why the destination is denied, or
// could not be resolved.
func (p *Policy) Resolve(ctx context.Context, host string, port uint16, resolver Resolver) (Destination, error) {
	host = NormalizeHost(host)
	dest := Destination{Host: host, Port: port}
	if ip, ok := parseAddr(host); ok {
		dest.IP = ip.Unmap()
		if reason := p.Check(dest); reason != "" {
			return Destination{}, policyError(reason)
		}
		return dest, nil
	}
	ips, err := resolver(ctx, host)
	if err != nil {
		return Destination{}, policyError(fmt.Sprintf("could not resolve %s: %v", host, err))
	}
	first := ""
	for _, ip := range ips {
		dest.IP = ip.WithZone("").Unmap()
		reason := p.Check(dest)
		if reason == "" {
			return dest, nil
		}
		if first == "" {
			first = reason
		}
	}
	if first == "" {
		first = "could not resolve " + host
	}
	return Destination{}, policyError(first)
}

// policyError is why Policy.Resolve denied a destination, its text being the whole reason.
type policyError string

func (e policyError) Error() string {
	return string(e)
}

func firstMatch(rules []Rule, dest Destination, hostsOnly bool) (Rule, bool) {
	for _, rule := range rules {
		if (!hostsOnly || rule.IsHost()) && rule.Matches(dest) {
			return rule, true
		}
	}
	return Rule{}, false
}

func matching(rules []Rule, dest Destination) []Rule {
	var matched []Rule
	for _, rule := range rules {
		if rule.Matches(dest) {
			matched = append(matched, rule)
		}
	}
	return matched
}

func anyNonWildcard(rules []Rule) bool {
	for _, rule := range rules {
		if !rule.IsWildcard() {
			return true
		}
	}
	return false
}

// describe is `host:port`, followed by the IP address in brackets when the host isn't it.
func describe(dest Destination) string {
	host := dest.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	authority := host + ":" + strconv.Itoa(int(dest.Port))
	if dest.IP.IsValid() && dest.IP.String() != dest.Host {
		return authority + " (" + dest.IP.String() + ")"
	}
	return authority
}
