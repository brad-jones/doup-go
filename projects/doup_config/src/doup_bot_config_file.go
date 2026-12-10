package src

import (
	"bytes"
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"strconv"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed schemas/bot.schema.json
var botSchemaBytes []byte
var botSchema *jsonschema.Schema

func init() {
	botSchema = loadSchema("bot.schema.json", botSchemaBytes)
}

// DoupBotConfigFile is the configuration to bootstrap the doup dependency updater bot.
type DoupBotConfigFile struct {
	Schema      string               `json:"$schema,omitzero"`
	Auth        *BotAuth             `json:"auth,omitzero"`
	GitBackend  string               `json:"git_backend,omitzero"`
	Concurrency *BotConcurrency      `json:"concurrency,omitzero"`
	RepoEnv     *BotRepoEnv          `json:"repo_env,omitzero"`
	Secrets     map[string]BotSecret `json:"secrets,omitzero"`
	Network     *BotNetwork          `json:"network,omitzero"`
	Proxy       *BotProxy            `json:"proxy,omitzero"`
	Repos       []BotRepo            `json:"repos"`
}

func (DoupBotConfigFile) schema() *jsonschema.Schema {
	return botSchema
}

// Boolean is a `true` or `false` that may also be given as a string, as env vars are always strings.
type Boolean bool

func (b *Boolean) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return fmt.Errorf("invalid boolean %q", s)
		}
		*b = Boolean(v)
		return nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*b = Boolean(v)
	return nil
}

// PositiveInteger is a whole number of 1 or more that may also be given as a string of digits.
type PositiveInteger int64

func (p *PositiveInteger) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid integer %q", s)
		}
		*p = PositiveInteger(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*p = PositiveInteger(v)
	return nil
}

// AuthHttps holds basic credentials for an HTTPS origin.
type AuthHttps struct {
	User string `json:"user,omitzero"`
	Pass string `json:"pass,omitzero"`
}

// AuthSsh holds a private key for an SSH origin, either `Key` or `KeyPath` is set.
type AuthSsh struct {
	Key     string `json:"key,omitzero"`
	KeyPath string `json:"key_path,omitzero"`
}

// BotAuth is the auth shared by every repo that has no `auth` of its own.
type BotAuth struct {
	Https *AuthHttps `json:"https,omitzero"`
	Ssh   *AuthSsh   `json:"ssh,omitzero"`
}

// BotRepoAuth is the auth of a single repo, the fields set depend on the scheme of its origin.
type BotRepoAuth struct {
	AuthHttps
	AuthSsh
}

// BotConcurrency limits how much work doup does at once.
type BotConcurrency struct {
	Repos         *PositiveInteger `json:"repos,omitzero"`
	PluginCalls   *PositiveInteger `json:"plugin_calls,omitzero"`
	ApplyUpdates  *PositiveInteger `json:"apply_updates,omitzero"`
	GitOperations *PositiveInteger `json:"git_operations,omitzero"`
}

const allowAny = "allow_any"

// BotRepoEnv is which env vars the doup config of each repo may reference, either all of them or a list.
type BotRepoEnv struct {
	AllowAny bool
	Names    []string
}

func (r *BotRepoEnv) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		if s != allowAny {
			return fmt.Errorf("invalid repo_env %q", s)
		}
		*r = BotRepoEnv{AllowAny: true}
		return nil
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return err
	}
	*r = BotRepoEnv{Names: names}
	return nil
}

func (r BotRepoEnv) MarshalJSON() ([]byte, error) {
	if r.AllowAny {
		return json.Marshal(allowAny)
	}
	if r.Names == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(r.Names)
}

// BotNetwork is the network access shared by every plugin of every repo.
type BotNetwork struct {
	Allow []string `json:"allow,omitzero"`
	Deny  []string `json:"deny,omitzero"`
}

// BotProxy is the proxy that every plugin reaches the network through.
type BotProxy struct {
	Disabled *Boolean       `json:"disabled,omitzero"`
	Cache    *BotProxyCache `json:"cache,omitzero"`
	Image    string         `json:"image,omitzero"`
}

// BotProxyCache is the proxy's response cache, given as a boolean or as an object of limits.
type BotProxyCache struct {
	Enabled      bool
	MaxSize      *PositiveInteger
	MaxEntrySize *PositiveInteger
}

type botProxyCacheLimits struct {
	MaxSize      *PositiveInteger `json:"max_size,omitzero"`
	MaxEntrySize *PositiveInteger `json:"max_entry_size,omitzero"`
}

func (c *BotProxyCache) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var limits botProxyCacheLimits
		if err := json.Unmarshal(data, &limits); err != nil {
			return err
		}
		*c = BotProxyCache{Enabled: true, MaxSize: limits.MaxSize, MaxEntrySize: limits.MaxEntrySize}
		return nil
	}
	var enabled Boolean
	if err := json.Unmarshal(data, &enabled); err != nil {
		return err
	}
	*c = BotProxyCache{Enabled: bool(enabled)}
	return nil
}

func (c BotProxyCache) MarshalJSON() ([]byte, error) {
	if c.MaxSize == nil && c.MaxEntrySize == nil {
		return json.Marshal(c.Enabled)
	}
	return json.Marshal(botProxyCacheLimits{MaxSize: c.MaxSize, MaxEntrySize: c.MaxEntrySize})
}

// BotSecret is a secret plugins may use but never see, given either as a `Value` or minted with `Oidc`.
type BotSecret struct {
	Value string   `json:"value,omitzero"`
	Oidc  *Oidc    `json:"oidc,omitzero"`
	Hosts []string `json:"hosts"`
}

// BotRepo is a git repository to update.
type BotRepo struct {
	Origin string       `json:"origin"`
	Auth   *BotRepoAuth `json:"auth,omitzero"`
}

type OidcAzure struct {
	Provider string `json:"provider"`
	TenantID string `json:"tenant_id"`
	ClientID string `json:"client_id"`
}

type OidcJfrog struct {
	Provider            string `json:"provider"`
	URL                 string `json:"url"`
	ProviderName        string `json:"provider_name"`
	Audience            string `json:"audience,omitzero"`
	IdentityMappingName string `json:"identity_mapping_name,omitzero"`
}

type OidcAws struct {
	Provider    string `json:"provider"`
	Region      string `json:"region"`
	AccountID   string `json:"account_id"`
	RoleName    string `json:"role_name"`
	Domain      string `json:"domain"`
	DomainOwner string `json:"domain_owner"`
	Audience    string `json:"audience,omitzero"`
}

type OidcCloudsmith struct {
	Provider    string `json:"provider"`
	Namespace   string `json:"namespace"`
	ServiceSlug string `json:"service_slug"`
	Audience    string `json:"audience"`
	ApiHost     string `json:"api_host,omitzero"`
}

type OidcGcp struct {
	Provider                 string `json:"provider"`
	WorkloadIdentityProvider string `json:"workload_identity_provider"`
	ServiceAccount           string `json:"service_account,omitzero"`
	Audience                 string `json:"audience,omitzero"`
}

// Oidc describes how to mint a short lived credential, exactly one provider is set.
type Oidc struct {
	Azure      *OidcAzure
	Jfrog      *OidcJfrog
	Aws        *OidcAws
	Cloudsmith *OidcCloudsmith
	Gcp        *OidcGcp
}

func (o *Oidc) UnmarshalJSON(data []byte) error {
	var probe struct {
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}

	*o = Oidc{}
	switch probe.Provider {
	case "azure":
		o.Azure = new(OidcAzure)
		return json.Unmarshal(data, o.Azure)
	case "jfrog":
		o.Jfrog = new(OidcJfrog)
		return json.Unmarshal(data, o.Jfrog)
	case "aws":
		o.Aws = new(OidcAws)
		return json.Unmarshal(data, o.Aws)
	case "cloudsmith":
		o.Cloudsmith = new(OidcCloudsmith)
		return json.Unmarshal(data, o.Cloudsmith)
	case "gcp":
		o.Gcp = new(OidcGcp)
		return json.Unmarshal(data, o.Gcp)
	}
	return fmt.Errorf("unknown oidc provider %q", probe.Provider)
}

func (o Oidc) MarshalJSON() ([]byte, error) {
	switch {
	case o.Azure != nil:
		return json.Marshal(o.Azure)
	case o.Jfrog != nil:
		return json.Marshal(o.Jfrog)
	case o.Aws != nil:
		return json.Marshal(o.Aws)
	case o.Cloudsmith != nil:
		return json.Marshal(o.Cloudsmith)
	case o.Gcp != nil:
		return json.Marshal(o.Gcp)
	}
	return nil, fmt.Errorf("oidc has no provider")
}
