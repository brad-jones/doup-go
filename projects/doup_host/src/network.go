package src

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// proxyImageRepo is where the proxy's image is published, its tag is the host's Version.
const proxyImageRepo = "ghcr.io/brad-jones/doup-go/proxy"

// DefaultProxyImage is the proxy's image matching this version of doup.
func DefaultProxyImage() string {
	return proxyImageRepo + ":" + Version
}

// ProxyOptions configures ProxySettings, see DefaultProxyOptions.
type ProxyOptions struct {
	// Image is the sidecar proxy's image, run beside every proxied container.
	Image string

	// Cache is the shared response cache's limits, nil turns it off.
	Cache *doupproxy.CacheOptions

	// CacheDir is where the response cache is kept, "" for doupproxy.DefaultCacheDir.
	CacheDir string

	// IDToken is where OIDC secrets get their ID tokens, nil when there's nowhere.
	IDToken *doupproxy.GithubIDToken

	// Client sends the proxy's own requests, eg: OIDC token exchanges, nil for doupproxy.DefaultFetchClient.
	Client *http.Client

	// Logger gets every request plugins make (see doupproxy.Trace) & warnings, eg: a response cache that can't be
	// opened. Discarded when nil.
	Logger *slog.Logger
}

// DefaultProxyOptions is DefaultProxyImage, the default response cache & ID tokens from GitHub Actions when
// available.
func DefaultProxyOptions() ProxyOptions {
	cache := doupproxy.DefaultCacheOptions()
	return ProxyOptions{Image: DefaultProxyImage(), Cache: &cache, IDToken: doupproxy.GithubIDTokenFromEnv()}
}

// ProxySettings is what every plugin's proxy shares, make one per doup run: the sidecar's image, the response cache
// (opened on first use, so nothing is created on disk until a plugin needs it), upstream connections, DNS lookups &
// where OIDC ID tokens come from. It's safe for concurrent use.
type ProxySettings struct {
	options  ProxyOptions
	logger   *slog.Logger
	upstream *doupproxy.Upstream
	resolver doupproxy.Resolver
	idTokens doupproxy.IDTokenSource
	cache    func() (*doupproxy.ResponseCache, string)
}

// NewProxySettings shares options' settings between every plugin's proxy.
func NewProxySettings(options ProxyOptions) *ProxySettings {
	if options.Image == "" {
		options.Image = DefaultProxyImage()
	}
	if options.Client == nil {
		options.Client = doupproxy.DefaultFetchClient()
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	settings := &ProxySettings{
		options:  options,
		logger:   logger,
		upstream: doupproxy.NewUpstream(nil),
		resolver: doupproxy.CachingResolver(doupproxy.SystemResolver(), doupproxy.DNSCacheTTL),
	}
	if options.IDToken != nil {
		settings.idTokens = doupproxy.NewGitHubActions(*options.IDToken, options.Client)
	}
	settings.cache = sync.OnceValues(settings.openCache)
	return settings
}

// openCache opens the response cache, nil (with a warning) when it's off or can't be used.
func (s *ProxySettings) openCache() (*doupproxy.ResponseCache, string) {
	if s.options.Cache == nil {
		return nil, ""
	}
	dir := s.options.CacheDir
	if dir == "" {
		var err error
		if dir, err = doupproxy.DefaultCacheDir(); err != nil {
			s.logger.Warn("the response cache is off", "error", err)
			return nil, ""
		}
	}
	cache, err := doupproxy.OpenResponseCache(dir, *s.options.Cache)
	if err != nil {
		s.logger.Warn("the response cache is off", "dir", dir, "error", err)
		return nil, ""
	}
	return cache, dir
}

// PluginNetwork is a plugin's view of the network, see NewPluginNetwork. It's safe for concurrent use.
type PluginNetwork struct {
	http       httpPolicy
	containers containerNetwork
}

// NoNetwork is no network at all: requests are denied & containers have no network.
func NoNetwork() *PluginNetwork {
	return &PluginNetwork{}
}

// NewPluginNetwork is the network of plugin, named name in logs (eg: DoupRepoPlugin.Name), as its config resolved
// to (see doupconfig.ResolvePlugin):
//
//   - NetworkNone: requests are denied & containers have no network.
//   - NetworkProxied: requests go through an in process proxy session & each call's containers through a sidecar
//     proxy, both with the plugin's rules & secrets.
//   - NetworkDirect (the bot config disabled the proxy): requests & containers reach the network directly.
//
// It fails with a *NetworkError when a rule or secret is invalid.
func NewPluginNetwork(name string, plugin *doupconfig.ResolvedPlugin, settings *ProxySettings) (*PluginNetwork, error) {
	switch plugin.Network.Mode {
	case doupconfig.NetworkDirect:
		return &PluginNetwork{
			http:       httpPolicy{mode: httpDirect},
			containers: containerNetwork{mode: containersDirect},
		}, nil
	case doupconfig.NetworkProxied:
	default:
		return NoNetwork(), nil
	}

	network := plugin.Network.Proxy
	if network == nil {
		network = &doupconfig.ResolvedNetwork{}
	}
	spec := doupproxy.SessionSpec{
		ID:       name + "-" + strings.TrimPrefix(doupconfig.NewPlaceholder(), doupproxy.PlaceholderPrefix),
		Allow:    network.Allow,
		Deny:     network.Deny,
		BotAllow: network.BotAllow,
		Cache:    network.Cache,
		Secrets:  plugin.Secrets,
	}
	cache, cacheDir := settings.cache()
	session, err := doupproxy.NewSession(spec, doupproxy.SessionOptions{
		Cache:    cache,
		Resolver: settings.resolver,
		Upstream: settings.upstream,
		IDTokens: settings.idTokens,
		Client:   settings.options.Client,
		Log:      func(entry doupproxy.LogEntry) { doupproxy.Trace(settings.logger, name, entry) },
	})
	if err != nil {
		return nil, &NetworkError{Plugin: plugin.Plugin.Use, Err: err}
	}

	sidecar := &sidecarSpec{plugin: name, image: settings.options.Image, session: spec}
	if cache != nil {
		sidecar.cacheDir, sidecar.cache = cacheDir, settings.options.Cache
	}
	for _, secret := range plugin.Secrets {
		if secret.Source.IsOIDC() {
			sidecar.idToken = settings.options.IDToken
			break
		}
	}
	return &PluginNetwork{
		http:       httpPolicy{mode: httpProxied, session: session},
		containers: containerNetwork{mode: containersProxied, sidecar: sidecar},
	}, nil
}
