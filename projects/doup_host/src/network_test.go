package src

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

func resolved(mode doupconfig.NetworkMode, secrets ...doupproxy.SessionSecret) *doupconfig.ResolvedPlugin {
	return &doupconfig.ResolvedPlugin{
		Plugin:  doupconfig.DoupRepoPlugin{Use: "cargo.wasm"},
		Secrets: secrets,
		Network: doupconfig.NetworkAccess{Mode: mode, Proxy: &doupconfig.ResolvedNetwork{Allow: []string{"crates.io"}}},
	}
}

func TestPluginsWithoutANetworkGetNone(t *testing.T) {
	network, err := NewPluginNetwork("cargo", resolved(doupconfig.NetworkNone), NewProxySettings(ProxyOptions{}))
	require.NoError(t, err)
	assert.Equal(t, httpDenied, network.http.mode)
	assert.Equal(t, containersNone, network.containers.mode)
}

func TestPluginsWithTheProxyDisabledGoDirect(t *testing.T) {
	network, err := NewPluginNetwork("cargo", resolved(doupconfig.NetworkDirect), NewProxySettings(ProxyOptions{}))
	require.NoError(t, err)
	assert.Equal(t, httpDirect, network.http.mode)
	assert.Equal(t, containersDirect, network.containers.mode)
}

func TestProxiedPluginsShareOneSpecInAndOutOfProcess(t *testing.T) {
	cache := doupproxy.DefaultCacheOptions()
	dir := t.TempDir()
	idToken := &doupproxy.GithubIDToken{RequestURL: "https://example.com", RequestToken: "t"}
	settings := NewProxySettings(ProxyOptions{Image: "proxy:test", Cache: &cache, CacheDir: dir, IDToken: idToken})

	network, err := NewPluginNetwork("cargo", resolved(doupconfig.NetworkProxied), settings)
	require.NoError(t, err)
	require.Equal(t, httpProxied, network.http.mode)
	require.Equal(t, containersProxied, network.containers.mode)
	sidecar := network.containers.sidecar
	assert.Equal(t, network.http.session.ID(), sidecar.session.ID)
	assert.True(t, strings.HasPrefix(sidecar.session.ID, "cargo-"), sidecar.session.ID)
	assert.Equal(t, []string{"crates.io"}, sidecar.session.Allow)
	assert.Equal(t, "proxy:test", sidecar.image)
	assert.Equal(t, dir, sidecar.cacheDir)
	assert.Equal(t, &cache, sidecar.cache)
	// Only a plugin with an OIDC secret gets the ID token.
	assert.Nil(t, sidecar.idToken)

	oidc := doupproxy.SessionSecret{
		Name:        "jfrog",
		Placeholder: placeholder,
		Hosts:       []string{"acme.jfrog.io"},
		Source: doupproxy.SecretSource{
			OIDC: &doupproxy.OIDCCredential{
				Jfrog: &doupproxy.OIDCJfrog{URL: "https://acme.jfrog.io", ProviderName: "github"},
			},
		},
	}
	network, err = NewPluginNetwork("cargo", resolved(doupconfig.NetworkProxied, oidc), settings)
	require.NoError(t, err)
	assert.Same(t, idToken, network.containers.sidecar.idToken)
}

func TestTheSidecarHasNoCacheWhenItsOff(t *testing.T) {
	network, err := NewPluginNetwork("cargo", resolved(doupconfig.NetworkProxied), NewProxySettings(ProxyOptions{}))
	require.NoError(t, err)
	assert.Empty(t, network.containers.sidecar.cacheDir)
	assert.Nil(t, network.containers.sidecar.cache)
	assert.Equal(t, DefaultProxyImage(), network.containers.sidecar.image)
}

func TestInvalidRulesAreNetworkErrors(t *testing.T) {
	plugin := resolved(doupconfig.NetworkProxied)
	plugin.Network.Proxy.Allow = []string{"not a rule!"}
	_, err := NewPluginNetwork("cargo", plugin, NewProxySettings(ProxyOptions{}))
	var networkErr *NetworkError
	require.ErrorAs(t, err, &networkErr)
	assert.Equal(t, "cargo.wasm", networkErr.Plugin)
}
