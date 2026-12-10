package src

import (
	"crypto/rand"
	"encoding/hex"
	"slices"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// ResolveContext is what ResolvePlugin needs from the bot config: its secrets, network & whether its proxy is
// disabled.
type ResolveContext struct {
	Secrets map[string]BotSecret
	Allow   []string
	Deny    []string

	// ProxyDisabled means there's no proxy: plugins get the real values of secrets & reach the network directly.
	ProxyDisabled bool
}

// NewResolveContext takes what ResolvePlugin needs from (the resolved view of) the bot config.
func NewResolveContext(bot *DoupBotConfigFile) ResolveContext {
	return ResolveContext{
		Secrets:       bot.Secrets,
		Allow:         bot.Network.Allow,
		Deny:          bot.Network.Deny,
		ProxyDisabled: bot.Proxy.Disabled,
	}
}

// ResolvedNetwork is a plugin's network access, as the proxy takes it.
type ResolvedNetwork struct {
	// Allow, when empty, allows every public destination.
	Allow []string

	// BotAllow is the bot config's `network.allow`, when not empty a destination must match it as well as Allow.
	BotAllow []string

	// Deny always wins over Allow, it includes the bot config's `network.deny`.
	Deny []string

	// Cache is whether the plugin's requests may use the response cache.
	Cache bool
}

// NetworkMode is how a plugin reaches the network.
type NetworkMode int

const (
	// NetworkNone is no network at all.
	NetworkNone NetworkMode = iota

	// NetworkDirect is directly, as the bot config's proxy is disabled: no rules are enforced & the plugin has the
	// real secrets.
	NetworkDirect

	// NetworkProxied is through doup's proxy, under NetworkAccess.Proxy.
	NetworkProxied
)

// NetworkAccess is how a plugin reaches the network. Proxy is set only for NetworkProxied.
type NetworkAccess struct {
	Mode  NetworkMode
	Proxy *ResolvedNetwork
}

// ResolvedPlugin is everything needed to run a plugin, see ResolvePlugin.
type ResolvedPlugin struct {
	// Plugin is the plugin, its With holding placeholders where it referenced secrets.
	Plugin DoupRepoPlugin

	// Secrets are the secrets its With references, for the proxy to swap their placeholders for the real values.
	// Empty when the proxy is disabled, as With then holds the real values.
	Secrets []doupproxy.SessionSecret

	Network NetworkAccess
}

// NewPlaceholder returns what a plugin sees instead of a secret: `doup_` & 40 random hex chars.
func NewPlaceholder() string {
	b := make([]byte, 20)
	// Never fails, crypto/rand crashes the program if the OS can't provide randomness.
	_, _ = rand.Read(b)
	return doupproxy.PlaceholderPrefix + hex.EncodeToString(b)
}

// ResolvePlugin resolves a plugin of the resolved view of a repo config:
//
//   - Each `${secret:NAME}` in its With is replaced by a placeholder, fresh for every call & shared by every reference
//     to the same secret. `$${secret:` gives a literal `${secret:`.
//   - Its network defaults to every public destination with the cache on. The bot config's `network.deny` is always
//     added to its deny, & its `network.allow` is kept apart as a ceiling the plugin's allow can't widen.
//   - When the bot config's proxy is disabled the secrets are replaced by their real values instead, & the network
//     rules are dropped, as nothing enforces them. A plugin's `network: false` still means no network.
//
// Fails with an UnknownSecretError for a reference to a secret the bot config doesn't have, a SecretsNeedNetworkError
// when a plugin with `network: false` references any, an OIDCNeedsProxyError when the proxy is disabled & a plugin
// references a secret that's minted with OIDC, or an InvalidInterpolationError for a malformed reference.
func ResolvePlugin(plugin DoupRepoPlugin, context ResolveContext) (*ResolvedPlugin, error) {
	placeholders := map[string]string{}
	var order []string
	referenced := false

	with, err := replaceSecretRefs(cloneValue(map[string]any(plugin.With)), "/with",
		func(name, pointer string) (string, error) {
			secret, ok := context.Secrets[name]
			if !ok {
				return "", &UnknownSecretError{Name: name, Plugin: plugin.Use, Pointer: pointer}
			}
			referenced = true
			if context.ProxyDisabled {
				if secret.Source.IsOIDC() {
					return "", &OIDCNeedsProxyError{Name: name, Plugin: plugin.Use}
				}
				return secret.Source.Value, nil
			}
			placeholder, ok := placeholders[name]
			if !ok {
				placeholder = NewPlaceholder()
				placeholders[name] = placeholder
				order = append(order, name)
			}
			return placeholder, nil
		})
	if err != nil {
		return nil, err
	}

	var network NetworkAccess
	switch {
	case plugin.Network != nil && plugin.Network.Disabled:
		if referenced {
			return nil, &SecretsNeedNetworkError{Plugin: plugin.Use}
		}
		network = NetworkAccess{Mode: NetworkNone}
	case context.ProxyDisabled:
		network = NetworkAccess{Mode: NetworkDirect}
	default:
		var allow, deny []string
		if plugin.Network != nil {
			allow, deny = slices.Clone(plugin.Network.Allow), slices.Clone(plugin.Network.Deny)
		}
		for _, rule := range context.Deny {
			if !slices.Contains(deny, rule) {
				deny = append(deny, rule)
			}
		}
		network = NetworkAccess{Mode: NetworkProxied, Proxy: &ResolvedNetwork{
			Allow:    allow,
			BotAllow: slices.Clone(context.Allow),
			Deny:     deny,
			Cache:    plugin.Network.CacheEnabled(),
		}}
	}

	secrets := make([]doupproxy.SessionSecret, 0, len(order))
	for _, name := range order {
		secret := context.Secrets[name]
		secrets = append(secrets, doupproxy.SessionSecret{
			Name:        name,
			Placeholder: placeholders[name],
			Hosts:       slices.Clone(secret.Hosts),
			Source:      secret.Source,
		})
	}

	resolved := plugin
	resolved.With = nil
	if plugin.With != nil {
		resolved.With, _ = with.(map[string]any)
	}
	return &ResolvedPlugin{Plugin: resolved, Secrets: secrets, Network: network}, nil
}
