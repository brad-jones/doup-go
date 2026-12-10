package src

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// How plugins reach the network: the bot config's `secrets`, `network` & `proxy`, & each plugin's `network`. Every
// request a plugin makes goes through doup's proxy, see ResolvePlugin.

// BotSecret is a secret that plugins may use but never see. A repo's config references it in a plugin's `with` as
// `${secret:NAME}`, the plugin only ever sees a placeholder that the proxy swaps for the real value in the headers of
// requests to Hosts. The bot config gives the hosts, so anyone who can commit to a repo can't send it anywhere else.
type BotSecret struct {
	// Source is the secret itself (`value`), or how to mint it with OIDC (`oidc`).
	Source doupproxy.SecretSource `json:",embed"`

	// Hosts are the only destinations the secret is ever sent to, see doupproxy.Rule.
	Hosts []string `json:"hosts"`
}

// BotNetwork is the network access shared by every plugin of every repo.
type BotNetwork struct {
	// Allow, when not empty, lists the only destinations any plugin may reach. On top of a plugin's own allow, which
	// can't widen it: a destination must match both.
	Allow []string `json:"allow,omitempty"`

	// Deny lists destinations no plugin may ever reach, added to the deny of every plugin.
	Deny []string `json:"deny,omitempty"`
}

// ProxyConfig is the proxy every plugin reaches the network through.
type ProxyConfig struct {
	// Disabled turns the proxy off completely: plugins get the real values of secrets & none of the network rules are
	// enforced.
	Disabled bool `json:"disabled,omitzero"`

	// Cache is the response cache shared by every plugin, on by default.
	Cache ProxyCache `json:"cache,omitzero"`

	// Image is the image of the proxy run beside the containers plugins run, defaults to the one matching this doup.
	Image string `json:"image,omitzero"`
}

// IsZero reports whether every setting is its default, so it can be left out.
func (p ProxyConfig) IsZero() bool {
	return !p.Disabled && p.Cache.IsZero() && p.Image == ""
}

// ProxyCache is whether the proxy keeps a response cache, & how big. The zero value is on, with the default limits.
// Written as `true`/`false` or as its limits in bytes, eg: `{max_size: 1073741824}`.
type ProxyCache struct {
	Off bool

	// MaxSize & MaxEntrySize are 0 for their defaults, see doupproxy.DefaultCacheOptions.
	MaxSize      uint64
	MaxEntrySize uint64
}

// Options returns the cache's limits, false when it's off.
func (c ProxyCache) Options() (doupproxy.CacheOptions, bool) {
	if c.Off {
		return doupproxy.CacheOptions{}, false
	}
	options := doupproxy.DefaultCacheOptions()
	if c.MaxSize != 0 {
		options.MaxSize = c.MaxSize
	}
	if c.MaxEntrySize != 0 {
		options.MaxEntrySize = c.MaxEntrySize
	}
	return options, true
}

// IsZero reports whether the cache is on with the default limits, so it can be left out.
func (c ProxyCache) IsZero() bool {
	options, on := c.Options()
	return on && options == doupproxy.DefaultCacheOptions()
}

func (c ProxyCache) MarshalJSON() ([]byte, error) {
	options, on := c.Options()
	if !on {
		return []byte("false"), nil
	}
	return json.Marshal(options)
}

func (c *ProxyCache) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		var enabled bool
		if err := json.UnmarshalDecode(dec, &enabled); err != nil {
			return err
		}
		*c = ProxyCache{Off: !enabled}
		return nil
	}
	var limits struct {
		MaxSize      uint64 `json:"max_size"`
		MaxEntrySize uint64 `json:"max_entry_size"`
	}
	if err := json.UnmarshalDecode(dec, &limits); err != nil {
		return err
	}
	*c = ProxyCache{MaxSize: limits.MaxSize, MaxEntrySize: limits.MaxEntrySize}
	return nil
}

// PluginNetwork is where a plugin, & every container it runs, may reach. A nil *PluginNetwork is the default: every
// public destination, with the cache on. Written as `false` (Disabled, no network at all), `true` (the default) or
// as its rules.
type PluginNetwork struct {
	Disabled bool

	// Allow, when not empty, lists the only destinations the plugin may reach, as far as the bot config's
	// `network.allow` lets.
	Allow []string

	// Deny always wins over Allow. The bot config's `network.deny` is always added to it.
	Deny []string

	// Cache is whether the plugin's requests may use the response cache, nil for the default: true.
	Cache *bool
}

// CacheEnabled reports whether the plugin's requests may use the response cache.
func (n *PluginNetwork) CacheEnabled() bool {
	return n == nil || n.Cache == nil || *n.Cache
}

type pluginNetworkRules struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
	Cache *bool    `json:"cache,omitzero"`
}

func (n PluginNetwork) MarshalJSON() ([]byte, error) {
	if n.Disabled {
		return []byte("false"), nil
	}
	return json.Marshal(pluginNetworkRules{Allow: n.Allow, Deny: n.Deny, Cache: n.Cache})
}

func (n *PluginNetwork) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '{' {
		var enabled bool
		if err := json.UnmarshalDecode(dec, &enabled); err != nil {
			return err
		}
		*n = PluginNetwork{Disabled: !enabled}
		return nil
	}
	var rules pluginNetworkRules
	if err := json.UnmarshalDecode(dec, &rules); err != nil {
		return err
	}
	*n = PluginNetwork{Allow: rules.Allow, Deny: rules.Deny, Cache: rules.Cache}
	return nil
}

// checkRules checks every rule is valid, pointer being their JSON pointer. In ViewLiteral rules using `${env:...}`
// are skipped, as they're only known once resolved.
func checkRules(rules []string, pointer string, view View) error {
	for i, rule := range rules {
		if view == ViewLiteral && hasRefs(rule) {
			continue
		}
		if _, err := doupproxy.ParseRule(rule); err != nil {
			return &InvalidNetworkRuleError{Pointer: pointer + "/" + strconv.Itoa(i), Err: err}
		}
	}
	return nil
}
