package doupproxy

import (
	"context"
	"crypto/x509"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/brad-jones/doup-go/projects/doup_proxy/src"
)

const (
	// PlaceholderPrefix starts every placeholder, followed by 40 hex chars.
	PlaceholderPrefix = src.PlaceholderPrefix

	// ProxyPort is the port the proxy listens on.
	ProxyPort = src.ProxyPort

	// ProxyAlias is the name a plugin container reaches its proxy by.
	ProxyAlias = src.ProxyAlias

	// CacheDir is where the sidecar proxy keeps its response cache, the host's cache dir is mounted here.
	CacheDir = src.CacheDir

	// CACertPath is where the proxy's CA certificate is put in the containers behind it.
	CACertPath = src.CACertPath

	// CacheDirEnv names doup's cache dir, the proxy's cache is its `proxy` subdir.
	CacheDirEnv = src.CacheDirEnv

	// DNSCacheTTL is how long CachingResolver remembers what the OS resolved by default.
	DNSCacheTTL = src.DNSCacheTTL
)

const (
	OIDCProviderAzure      = src.OIDCProviderAzure
	OIDCProviderJfrog      = src.OIDCProviderJfrog
	OIDCProviderAWS        = src.OIDCProviderAWS
	OIDCProviderCloudsmith = src.OIDCProviderCloudsmith
	OIDCProviderGCP        = src.OIDCProviderGCP
)

const (
	SchemeHTTP  = src.SchemeHTTP
	SchemeHTTPS = src.SchemeHTTPS
)

const (
	DecisionAllowed = src.DecisionAllowed
	DecisionDenied  = src.DecisionDenied
	DecisionError   = src.DecisionError
)

const (
	CacheHit         = src.CacheHit
	CacheRevalidated = src.CacheRevalidated
	CacheMiss        = src.CacheMiss
	CacheBypass      = src.CacheBypass
)

var (
	// ErrConnectTimeout is returned when no connection could be made in Timeouts.Connect.
	ErrConnectTimeout = src.ErrConnectTimeout

	// ErrResponseTimeout is returned when the response's headers didn't arrive in Timeouts.FirstByte.
	ErrResponseTimeout = src.ErrResponseTimeout

	// ErrBodyTimeout is returned by a response's body when nothing more arrived in Timeouts.BetweenBytes.
	ErrBodyTimeout = src.ErrBodyTimeout

	// ErrNoIDToken is returned when an OIDC secret is used but there's nowhere to get an ID token from.
	ErrNoIDToken = src.ErrNoIDToken
)

type (
	Rule                = src.Rule
	RuleError           = src.RuleError
	Destination         = src.Destination
	OIDCProvider        = src.OIDCProvider
	OIDCCredential      = src.OIDCCredential
	OIDCAzure           = src.OIDCAzure
	OIDCJfrog           = src.OIDCJfrog
	OIDCAWS             = src.OIDCAWS
	OIDCCloudsmith      = src.OIDCCloudsmith
	OIDCGCP             = src.OIDCGCP
	SecretSource        = src.SecretSource
	SessionSecret       = src.SessionSecret
	SessionSpec         = src.SessionSpec
	CacheOptions        = src.CacheOptions
	CacheStats          = src.CacheStats
	GithubIDToken       = src.GithubIDToken
	ProxyConfig         = src.ProxyConfig
	ProxyEvent          = src.ProxyEvent
	ReadyEvent          = src.ReadyEvent
	ErrorEvent          = src.ErrorEvent
	Decision            = src.Decision
	CacheStatus         = src.CacheStatus
	LogEntry            = src.LogEntry
	EnvVar              = src.EnvVar
	Scheme              = src.Scheme
	Target              = src.Target
	Timeouts            = src.Timeouts
	Upstream            = src.Upstream
	Resolver            = src.Resolver
	Policy              = src.Policy
	ResponseCache       = src.ResponseCache
	CachedResponse      = src.CachedResponse
	StaleResponse       = src.StaleResponse
	CacheWriter         = src.CacheWriter
	IDTokenSource       = src.IDTokenSource
	GitHubActions       = src.GitHubActions
	AccessToken         = src.AccessToken
	OIDCToken           = src.OIDCToken
	OIDCStatusError     = src.OIDCStatusError
	OIDCResponseError   = src.OIDCResponseError
	ExpiresTooSoonError = src.ExpiresTooSoonError
	InvalidHeaderError  = src.InvalidHeaderError
	LogSink             = src.LogSink
	NoHostsError        = src.NoHostsError
	PlaceholderError    = src.PlaceholderError
	SendError           = src.SendError
	SessionOptions      = src.SessionOptions
	Session             = src.Session
	CertAuthority       = src.CertAuthority
	Server              = src.Server
	SidecarOptions      = src.SidecarOptions
)

// Version is the proxy's version, which is also the tag of its image. Set at build time with
// `-ldflags "-X github.com/brad-jones/doup-go/projects/doup_proxy/src.Version=..."`.
func Version() string {
	return src.Version
}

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

// ProxyEnv points a container behind the proxy at it & its CA.
func ProxyEnv() []EnvVar {
	return src.ProxyEnv()
}

// GithubIDTokenFromEnv reads `ACTIONS_ID_TOKEN_REQUEST_URL` & `ACTIONS_ID_TOKEN_REQUEST_TOKEN`, nil unless both are
// set.
func GithubIDTokenFromEnv() *GithubIDToken {
	return src.GithubIDTokenFromEnv()
}

// NewTarget normalizes host, see NormalizeHost.
func NewTarget(scheme Scheme, host string, port uint16) Target {
	return src.NewTarget(scheme, host, port)
}

// TargetFromURL is the target of an absolute URL, false for any other scheme, or no host.
func TargetFromURL(u *url.URL) (Target, bool) {
	return src.TargetFromURL(u)
}

// DefaultTimeouts are 30s to connect, then 5 minutes for the headers & between each part of the body.
func DefaultTimeouts() Timeouts {
	return src.DefaultTimeouts()
}

// NewUpstream trusts roots, or the system's roots (Mozilla's when it has none) when nil.
func NewUpstream(roots *x509.CertPool) *Upstream {
	return src.NewUpstream(roots)
}

// SystemResolver resolves with net.DefaultResolver.
func SystemResolver() Resolver {
	return src.SystemResolver()
}

// CachingResolver remembers what resolver resolved each host to for ttl & shares lookups in flight.
func CachingResolver(resolver Resolver, ttl time.Duration) Resolver {
	return src.CachingResolver(resolver, ttl)
}

// NewPolicy fails with the *RuleError of the first invalid rule.
func NewPolicy(allow, deny []string) (*Policy, error) {
	return src.NewPolicy(allow, deny)
}

// DefaultCacheDir is `$DOUP_CACHE_DIR/proxy`, else `<the OS's cache dir>/doup/proxy`.
func DefaultCacheDir() (string, error) {
	return src.DefaultCacheDir()
}

// OpenResponseCache opens the cache in dir, creating it if need be, then removes leftovers & evicts what's over
// MaxSize.
func OpenResponseCache(dir string, options CacheOptions) (*ResponseCache, error) {
	return src.OpenResponseCache(dir, options)
}

// DefaultFetchClient sends the proxy's own requests, eg: to exchange OIDC tokens.
func DefaultFetchClient() *http.Client {
	return src.DefaultFetchClient()
}

// NewGitHubActions fetches ID tokens from GitHub Actions with client.
func NewGitHubActions(config GithubIDToken, client *http.Client) *GitHubActions {
	return src.NewGitHubActions(config, client)
}

// AudienceFor is the audience of the ID token each provider expects.
func AudienceFor(credential OIDCCredential) string {
	return src.AudienceFor(credential)
}

// Exchange exchanges idToken for a short lived access token, sending its requests with client.
func Exchange(
	ctx context.Context,
	credential OIDCCredential,
	idToken string,
	client *http.Client,
) (AccessToken, error) {
	return src.Exchange(ctx, credential, idToken, client)
}

// NewOIDCToken mints with an ID token from idTokens (nil when there's nowhere to get one), sending its requests with
// client.
func NewOIDCToken(credential OIDCCredential, idTokens IDTokenSource, client *http.Client) *OIDCToken {
	return src.NewOIDCToken(credential, idTokens, client)
}

// Trace logs entry with logger, at debug when it was allowed & warn otherwise.
func Trace(logger *slog.Logger, plugin string, entry LogEntry) {
	src.Trace(logger, plugin, entry)
}

// ErrorResponse is a text/plain response from the proxy itself, with the reason in its body & `X-Doup-Reason`.
func ErrorResponse(status int, reason string) *http.Response {
	return src.ErrorResponse(status, reason)
}

// NewSession fails with a *RuleError, *NoHostsError or *PlaceholderError when a rule or secret is invalid.
func NewSession(spec SessionSpec, options SessionOptions) (*Session, error) {
	return src.NewSession(spec, options)
}

// NewCertAuthority creates a new throwaway CA.
func NewCertAuthority() (*CertAuthority, error) {
	return src.NewCertAuthority()
}

// NewServer serves session's requests, intercepting HTTPS with ca.
func NewServer(session *Session, ca *CertAuthority) *Server {
	return src.NewServer(session, ca)
}

// RunSidecar runs the sidecar proxy: its config from stdin, its events to stdout, until stdin is closed or ctx is
// done.
func RunSidecar(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, options SidecarOptions) error {
	return src.RunSidecar(ctx, stdin, stdout, stderr, options)
}
