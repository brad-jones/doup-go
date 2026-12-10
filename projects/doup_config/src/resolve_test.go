package src

import (
	"regexp"
	"testing"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resolveContext() ResolveContext {
	return ResolveContext{
		Secrets: map[string]BotSecret{
			"github_token": {Source: doupproxy.SecretSource{Value: "ghp_real"}, Hosts: []string{"api.github.com"}},
		},
		Allow: []string{"*.example.com"},
		Deny:  []string{"169.254.169.254"},
	}
}

func wasmPlugin(with map[string]any, network *PluginNetwork) DoupRepoPlugin {
	return DoupRepoPlugin{Use: "./p.wasm", With: with, Network: network}
}

func TestNewPlaceholder(t *testing.T) {
	assert.Regexp(t, regexp.MustCompile(`^doup_[0-9a-f]{40}$`), NewPlaceholder())
	assert.NotEqual(t, NewPlaceholder(), NewPlaceholder())
}

func TestResolveSecretRefsBecomePlaceholders(t *testing.T) {
	plugin := wasmPlugin(map[string]any{
		"a": "${secret:github_token}", "b": []any{"Bearer ${secret:github_token}"}, "c": "$${secret:x}",
	}, nil)
	resolved, err := ResolvePlugin(plugin, resolveContext())
	require.NoError(t, err)

	placeholder, _ := resolved.Plugin.With["a"].(string)
	assert.Regexp(t, `^doup_[0-9a-f]{40}$`, placeholder)
	assert.Equal(t, []any{"Bearer " + placeholder}, resolved.Plugin.With["b"])
	assert.Equal(t, "${secret:x}", resolved.Plugin.With["c"])
	assert.Equal(t, []doupproxy.SessionSecret{{
		Name: "github_token", Placeholder: placeholder, Hosts: []string{"api.github.com"},
		Source: doupproxy.SecretSource{Value: "ghp_real"},
	}}, resolved.Secrets)
	assert.Equal(t, "${secret:github_token}", plugin.With["a"], "the plugin passed in is left alone")

	again, err := ResolvePlugin(wasmPlugin(map[string]any{"a": "${secret:github_token}"}, nil), resolveContext())
	require.NoError(t, err)
	assert.NotEqual(t, placeholder, again.Secrets[0].Placeholder, "placeholders are fresh every time")
}

func TestResolveNetworksDefaultToOpenAndAlwaysGetTheBotsRules(t *testing.T) {
	resolved, err := ResolvePlugin(wasmPlugin(nil, nil), resolveContext())
	require.NoError(t, err)
	assert.Equal(t, NetworkAccess{Mode: NetworkProxied, Proxy: &ResolvedNetwork{
		BotAllow: []string{"*.example.com"}, Deny: []string{"169.254.169.254"}, Cache: true,
	}}, resolved.Network)
	assert.Empty(t, resolved.Secrets)
	assert.Nil(t, resolved.Plugin.With)

	noCache := false
	network := &PluginNetwork{Allow: []string{"a.com"}, Deny: []string{"b.com"}, Cache: &noCache}
	resolved, err = ResolvePlugin(wasmPlugin(nil, network), resolveContext())
	require.NoError(t, err)
	// The bot's allow is a ceiling of its own, never merged into the plugin's.
	assert.Equal(t, &ResolvedNetwork{
		Allow: []string{"a.com"}, BotAllow: []string{"*.example.com"}, Deny: []string{"b.com", "169.254.169.254"},
	}, resolved.Network.Proxy)
	assert.Equal(t, []string{"b.com"}, network.Deny, "the plugin's own rules are left alone")

	resolved, err = ResolvePlugin(wasmPlugin(nil, &PluginNetwork{Disabled: true}), resolveContext())
	require.NoError(t, err)
	assert.Equal(t, NetworkAccess{Mode: NetworkNone}, resolved.Network)
}

func TestResolveUnknownSecretsAndSecretsWithoutNetworkAreErrors(t *testing.T) {
	_, err := ResolvePlugin(wasmPlugin(map[string]any{"x": map[string]any{"y": "${secret:nope}"}}, nil), resolveContext())
	var unknown *UnknownSecretError
	require.ErrorAs(t, err, &unknown)
	assert.Equal(t, UnknownSecretError{Name: "nope", Plugin: "./p.wasm", Pointer: "/with/x/y"}, *unknown)

	_, err = ResolvePlugin(
		wasmPlugin(map[string]any{"a": "${secret:github_token}"}, &PluginNetwork{Disabled: true}), resolveContext())
	var needsNetwork *SecretsNeedNetworkError
	assert.ErrorAs(t, err, &needsNetwork)
}

func TestResolveADisabledProxyGivesPluginsTheRealSecretsAndNoRules(t *testing.T) {
	disabled := resolveContext()
	disabled.ProxyDisabled = true
	with := map[string]any{"a": "${secret:github_token}", "b": "Bearer ${secret:github_token}"}
	resolved, err := ResolvePlugin(wasmPlugin(with, nil), disabled)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": "ghp_real", "b": "Bearer ghp_real"}, resolved.Plugin.With)
	assert.Empty(t, resolved.Secrets)
	assert.Equal(t, NetworkAccess{Mode: NetworkDirect}, resolved.Network)

	_, err = ResolvePlugin(wasmPlugin(with, &PluginNetwork{Disabled: true}), disabled)
	var needsNetwork *SecretsNeedNetworkError
	assert.ErrorAs(t, err, &needsNetwork, "a plugin that opted out of the network still has none")

	resolved, err = ResolvePlugin(wasmPlugin(nil, &PluginNetwork{Disabled: true}), disabled)
	require.NoError(t, err)
	assert.Equal(t, NetworkAccess{Mode: NetworkNone}, resolved.Network)

	_, err = ResolvePlugin(wasmPlugin(map[string]any{"a": "${secret:nope}"}, nil), disabled)
	var unknown *UnknownSecretError
	assert.ErrorAs(t, err, &unknown)
}

func TestResolveOIDCSecretsNeedTheProxy(t *testing.T) {
	disabled := resolveContext()
	disabled.ProxyDisabled = true
	disabled.Secrets["azure"] = BotSecret{Source: doupproxy.SecretSource{OIDC: &doupproxy.OIDCCredential{
		Azure: &doupproxy.OIDCAzure{TenantID: "t", ClientID: "c"},
	}}}
	_, err := ResolvePlugin(wasmPlugin(map[string]any{"a": "${secret:azure}"}, nil), disabled)
	var needsProxy *OIDCNeedsProxyError
	require.ErrorAs(t, err, &needsProxy)
	assert.Equal(t, "azure", needsProxy.Name)
}

func TestNewResolveContextTakesTheBotsSettings(t *testing.T) {
	bot := &DoupBotConfigFile{
		Secrets: resolveContext().Secrets,
		Network: BotNetwork{Allow: []string{"a"}, Deny: []string{"b"}},
		Proxy:   ProxyConfig{Disabled: true},
	}
	assert.Equal(t, ResolveContext{
		Secrets: bot.Secrets, Allow: []string{"a"}, Deny: []string{"b"}, ProxyDisabled: true,
	}, NewResolveContext(bot))
}
