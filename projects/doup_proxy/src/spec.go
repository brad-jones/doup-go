package src

import (
	"encoding/json/v2"
	"fmt"
	"net/netip"
	"os"
)

// PlaceholderPrefix starts every placeholder, followed by 40 hex chars.
const PlaceholderPrefix = "doup_"

// OIDCProvider names a provider the proxy can mint a credential from, see OIDCCredential.
type OIDCProvider string

const (
	OIDCProviderAzure      OIDCProvider = "azure"
	OIDCProviderJfrog      OIDCProvider = "jfrog"
	OIDCProviderAWS        OIDCProvider = "aws"
	OIDCProviderCloudsmith OIDCProvider = "cloudsmith"
	OIDCProviderGCP        OIDCProvider = "gcp"
)

// OIDCCredential is how the proxy mints a short lived credential from an OIDC ID token, the same providers as
// Dependabot's proxy. Exactly one provider is set. As JSON it's an object tagged by `provider`, eg:
// `{"provider": "azure", "tenant_id": "t", "client_id": "c"}`.
type OIDCCredential struct {
	Azure      *OIDCAzure
	Jfrog      *OIDCJfrog
	AWS        *OIDCAWS
	Cloudsmith *OIDCCloudsmith
	GCP        *OIDCGCP
}

// OIDCAzure mints an Azure DevOps access token, via Entra ID workload identity federation.
type OIDCAzure struct {
	TenantID string `json:"tenant_id"`
	ClientID string `json:"client_id"`
}

// OIDCJfrog mints a JFrog Platform access token.
type OIDCJfrog struct {
	// URL is the JFrog Platform, eg: `https://acme.jfrog.io`.
	URL                 string `json:"url"`
	ProviderName        string `json:"provider_name"`
	Audience            string `json:"audience,omitzero"`
	IdentityMappingName string `json:"identity_mapping_name,omitzero"`
}

// OIDCAWS mints an AWS CodeArtifact authorization token, via `AssumeRoleWithWebIdentity`.
type OIDCAWS struct {
	Region      string `json:"region"`
	AccountID   string `json:"account_id"`
	RoleName    string `json:"role_name"`
	Domain      string `json:"domain"`
	DomainOwner string `json:"domain_owner"`
	// Audience defaults to `sts.amazonaws.com`.
	Audience string `json:"audience,omitzero"`
}

// OIDCCloudsmith mints a Cloudsmith API token.
type OIDCCloudsmith struct {
	Namespace   string `json:"namespace"`
	ServiceSlug string `json:"service_slug"`
	Audience    string `json:"audience"`
	// APIHost defaults to `api.cloudsmith.io`.
	APIHost string `json:"api_host,omitzero"`
}

// OIDCGCP mints a Google Cloud access token, via workload identity federation.
type OIDCGCP struct {
	// WorkloadIdentityProvider eg: `projects/123/locations/global/workloadIdentityPools/my-pool/providers/my-provider`.
	WorkloadIdentityProvider string `json:"workload_identity_provider"`
	// ServiceAccount to impersonate, empty to use the federated token directly.
	ServiceAccount string `json:"service_account,omitzero"`
	// Audience defaults to `//iam.googleapis.com/<workload_identity_provider>`.
	Audience string `json:"audience,omitzero"`
}

// Provider returns the provider that is set, empty when none is.
func (c OIDCCredential) Provider() OIDCProvider {
	switch {
	case c.Azure != nil:
		return OIDCProviderAzure
	case c.Jfrog != nil:
		return OIDCProviderJfrog
	case c.AWS != nil:
		return OIDCProviderAWS
	case c.Cloudsmith != nil:
		return OIDCProviderCloudsmith
	case c.GCP != nil:
		return OIDCProviderGCP
	}
	return ""
}

func (c OIDCCredential) MarshalJSON() ([]byte, error) {
	switch provider := c.Provider(); provider {
	case OIDCProviderAzure:
		return marshalTagged(provider, c.Azure)
	case OIDCProviderJfrog:
		return marshalTagged(provider, c.Jfrog)
	case OIDCProviderAWS:
		return marshalTagged(provider, c.AWS)
	case OIDCProviderCloudsmith:
		return marshalTagged(provider, c.Cloudsmith)
	case OIDCProviderGCP:
		return marshalTagged(provider, c.GCP)
	}
	return nil, fmt.Errorf("oidc credential has no provider")
}

// UnmarshalJSON rejects unknown members, so a typo never silently drops a setting.
func (c *OIDCCredential) UnmarshalJSON(data []byte) error {
	var probe struct {
		Provider OIDCProvider `json:"provider"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	*c = OIDCCredential{}
	switch probe.Provider {
	case OIDCProviderAzure:
		return unmarshalTagged(data, &c.Azure)
	case OIDCProviderJfrog:
		return unmarshalTagged(data, &c.Jfrog)
	case OIDCProviderAWS:
		return unmarshalTagged(data, &c.AWS)
	case OIDCProviderCloudsmith:
		return unmarshalTagged(data, &c.Cloudsmith)
	case OIDCProviderGCP:
		return unmarshalTagged(data, &c.GCP)
	}
	return fmt.Errorf("unknown oidc provider %q", probe.Provider)
}

type tagged[T any] struct {
	Provider OIDCProvider `json:"provider"`
	Fields   *T           `json:",embed"`
}

func marshalTagged[T any](provider OIDCProvider, fields *T) ([]byte, error) {
	return json.Marshal(tagged[T]{Provider: provider, Fields: fields})
}

func unmarshalTagged[T any](data []byte, out **T) error {
	in := tagged[T]{Fields: new(T)}
	if err := json.Unmarshal(data, &in, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	*out = in.Fields
	return nil
}

// SecretSource is where the real value of a secret comes from: either Value, the secret itself, or OIDC, minted by
// the proxy on first use. Exactly one is set. Embedded (inline) in the JSON of secrets as `value` or `oidc`.
//
// It formats as `Value(<redacted>)`, so printing it (or anything holding it) never leaks the secret.
type SecretSource struct {
	Value string          `json:"value,omitzero"`
	OIDC  *OIDCCredential `json:"oidc,omitzero"`
}

// IsOIDC reports whether the secret is minted with OIDC.
func (s SecretSource) IsOIDC() bool {
	return s.OIDC != nil
}

func (s SecretSource) String() string {
	if s.OIDC != nil {
		return fmt.Sprintf("OIDC(%s)", s.OIDC.Provider())
	}
	return "Value(<redacted>)"
}

func (s SecretSource) GoString() string {
	return s.String()
}

// SessionSecret is a secret a plugin may use but never see.
type SessionSecret struct {
	// Name is the secret's name, as the config references it: `${secret:NAME}`.
	Name string `json:"name"`

	// Placeholder is what the plugin sees instead of the secret, replaced by the proxy in the headers of requests to
	// Hosts.
	Placeholder string `json:"placeholder"`

	// Hosts are the only destinations the secret is sent to, see Rule. Requests carrying it anywhere else are blocked.
	Hosts []string `json:"hosts"`

	Source SecretSource `json:",embed"`
}

// CacheOptions bounds the response cache.
type CacheOptions struct {
	// MaxSize is the most the cache may hold, in bytes.
	MaxSize uint64 `json:"max_size"`

	// MaxEntrySize is the size, in bytes, above which responses are not cached.
	MaxEntrySize uint64 `json:"max_entry_size"`
}

// DefaultCacheOptions is a 1 GiB cache that holds responses of up to 100 MiB.
func DefaultCacheOptions() CacheOptions {
	return CacheOptions{MaxSize: 1024 * 1024 * 1024, MaxEntrySize: 100 * 1024 * 1024}
}

// SessionSpec is one plugin's view of the network.
type SessionSpec struct {
	// ID identifies the session in logs.
	ID string `json:"id"`

	// Allow is the plugin's allow list, empty allows every public destination, see Rule & Policy.
	Allow []string `json:"allow,omitzero"`

	// Deny always wins over Allow.
	Deny []string `json:"deny,omitzero"`

	// BotAllow is the bot config's allow list: when not empty, a destination must match it as well as Allow. A
	// ceiling that Allow can't widen.
	BotAllow []string `json:"bot_allow,omitzero"`

	// Cache is whether the session's requests may be answered from & stored in the response cache.
	Cache bool `json:"cache,omitzero"`

	Secrets []SessionSecret `json:"secrets,omitzero"`
}

// CacheStats is how many responses a cache holds & their total size.
type CacheStats struct {
	Entries uint64 `json:"entries"`
	// Size in bytes.
	Size uint64 `json:"size"`
}

// GithubIDToken is where GitHub Actions hands out OIDC ID tokens, see
// <https://docs.github.com/en/actions/reference/security/oidc>.
//
// It formats without its RequestToken, so printing it never leaks it.
type GithubIDToken struct {
	// RequestURL is `ACTIONS_ID_TOKEN_REQUEST_URL`.
	RequestURL string `json:"request_url"`

	// RequestToken is `ACTIONS_ID_TOKEN_REQUEST_TOKEN`.
	RequestToken string `json:"request_token"`
}

// GithubIDTokenFromEnv reads `ACTIONS_ID_TOKEN_REQUEST_URL` & `ACTIONS_ID_TOKEN_REQUEST_TOKEN`, nil unless both are
// set, ie: when not in GitHub Actions or without the `id-token: write` permission.
func GithubIDTokenFromEnv() *GithubIDToken {
	url, token := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"), os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if url == "" || token == "" {
		return nil
	}
	return &GithubIDToken{RequestURL: url, RequestToken: token}
}

func (t GithubIDToken) String() string {
	return fmt.Sprintf("GithubIDToken{RequestURL: %q, RequestToken: <redacted>}", t.RequestURL)
}

func (t GithubIDToken) GoString() string {
	return t.String()
}

// ProxyConfig is what the sidecar proxy reads from stdin, as one line of JSON.
type ProxyConfig struct {
	// ListenAddress is the only address the proxy listens on, its address on the plugin's network. So it can't be
	// used from any other network it's on.
	ListenAddress netip.Addr `json:"listen_address"`

	// Port defaults to ProxyPort.
	Port uint16 `json:"port,omitzero"`

	Session SessionSpec `json:"session"`

	// Cache is nil to turn the response cache off, otherwise it's kept in CacheDir.
	Cache *CacheOptions `json:"cache,omitzero"`

	// IDToken is for OIDC secrets, nil when there's nowhere to get an ID token from.
	IDToken *GithubIDToken `json:"id_token,omitzero"`
}

// UnmarshalJSON defaults Port to ProxyPort.
func (c *ProxyConfig) UnmarshalJSON(data []byte) error {
	type plain ProxyConfig
	config := plain{Port: ProxyPort}
	if err := json.Unmarshal(data, &config); err != nil {
		return err
	}
	*c = ProxyConfig(config)
	return nil
}

// ProxyEvent is what the sidecar proxy writes to stdout, one line of JSON each. Exactly one field is set, it's
// tagged by the field's name, eg: `{"ready":{"version":"1","ca_cert_pem":"..."}}`.
type ProxyEvent struct {
	// Ready is sent once the proxy is listening.
	Ready *ReadyEvent `json:"ready,omitzero"`

	// Log is sent for every request a plugin made.
	Log *LogEntry `json:"log,omitzero"`

	// Error is sent when the proxy could not start.
	Error *ErrorEvent `json:"error,omitzero"`
}

// ReadyEvent is sent once the proxy is listening.
type ReadyEvent struct {
	Version string `json:"version"`

	// CACertPEM is the proxy's throwaway CA, which plugins must trust. Its private key never leaves the proxy.
	CACertPEM string `json:"ca_cert_pem"`
}

// ErrorEvent is sent when the proxy could not start.
type ErrorEvent struct {
	Message string `json:"message"`
}

// Decision is whether a request was sent on.
type Decision string

const (
	DecisionAllowed Decision = "allowed"
	DecisionDenied  Decision = "denied"
	DecisionError   Decision = "error"
)

// CacheStatus is how the response cache took part in a request.
type CacheStatus string

const (
	// CacheHit was answered from the cache.
	CacheHit CacheStatus = "hit"
	// CacheRevalidated was answered from the cache, after the upstream confirmed it is still valid.
	CacheRevalidated CacheStatus = "revalidated"
	// CacheMiss could have been answered from the cache, but wasn't in it.
	CacheMiss CacheStatus = "miss"
	// CacheBypass didn't use the cache.
	CacheBypass CacheStatus = "bypass"
)

// LogEntry is one request a plugin made.
type LogEntry struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
	// Time is RFC 3339.
	Time   string `json:"time"`
	Method string `json:"method"`
	// URL is the URL that was requested, it never contains a secret.
	URL string `json:"url"`
	// Status is the status the plugin received, nil if it received none.
	Status   *int     `json:"status"`
	Decision Decision `json:"decision"`
	// Reason is why the request was denied or failed.
	Reason *string     `json:"reason"`
	Cache  CacheStatus `json:"cache"`
	// DurationMS is the time until the response's headers were received.
	DurationMS float64 `json:"duration_ms"`
	// SecretsUsed are the names of the secrets that were injected into the request.
	SecretsUsed []string `json:"secrets_used"`
}
