package doupproxy

import (
	"net/netip"

	"github.com/brad-jones/doup-go/projects/doup_proxy/src"
)

// PlaceholderPrefix starts every placeholder, followed by 40 hex chars.
const PlaceholderPrefix = src.PlaceholderPrefix

const (
	OIDCProviderAzure      = src.OIDCProviderAzure
	OIDCProviderJfrog      = src.OIDCProviderJfrog
	OIDCProviderAWS        = src.OIDCProviderAWS
	OIDCProviderCloudsmith = src.OIDCProviderCloudsmith
	OIDCProviderGCP        = src.OIDCProviderGCP
)

type (
	Rule           = src.Rule
	RuleError      = src.RuleError
	Destination    = src.Destination
	OIDCProvider   = src.OIDCProvider
	OIDCCredential = src.OIDCCredential
	OIDCAzure      = src.OIDCAzure
	OIDCJfrog      = src.OIDCJfrog
	OIDCAWS        = src.OIDCAWS
	OIDCCloudsmith = src.OIDCCloudsmith
	OIDCGCP        = src.OIDCGCP
	SecretSource   = src.SecretSource
	SessionSecret  = src.SessionSecret
	CacheOptions   = src.CacheOptions
)

// ParseRule parses an entry of an allow or deny list, see Rule for the forms it takes.
func ParseRule(entry string) (Rule, error) {
	return src.ParseRule(entry)
}

// ParseRules parses every entry, failing with the RuleError of the first invalid one.
func ParseRules(entries []string) ([]Rule, error) {
	return src.ParseRules(entries)
}

// NormalizeHost lower cases host & drops IPv6 brackets & a trailing dot.
func NormalizeHost(host string) string {
	return src.NormalizeHost(host)
}

// IsNonPublicIP reports whether ip is loopback, private, link-local (eg: cloud metadata), reserved or otherwise not
// on the internet.
func IsNonPublicIP(ip netip.Addr) bool {
	return src.IsNonPublicIP(ip)
}

// DefaultCacheOptions is a 1 GiB cache that holds responses of up to 100 MiB.
func DefaultCacheOptions() CacheOptions {
	return src.DefaultCacheOptions()
}
