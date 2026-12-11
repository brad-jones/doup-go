package src

import (
	"context"
	"os"
	"sync"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/component"
	"github.com/samyfodil/wazy/component/witgo"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/types"
	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/ecosystem"
)

type (
	// Dependency is a dependency an ecosystem plugin found, see the WIT `dependency` record.
	Dependency = ecosystem.Dependency
	// Occurrence is one place a Dependency is declared, see the WIT `occurrence` record.
	Occurrence = ecosystem.Occurrence
	// Versions is what a dependency may be updated to, see the WIT `versions` record.
	Versions = ecosystem.Versions
	// ReleaseNote is the release notes of one version, see the WIT `release-note` record.
	ReleaseNote = ecosystem.ReleaseNote
)

// EcosystemPlugin is a loaded ecosystem plugin, which teaches doup about a package ecosystem (eg: cargo). It's safe
// for concurrent use, each call runs on an instance of its own. Close it once done.
type EcosystemPlugin struct {
	pool *pool[*ecosystem.Ecosystem]

	// cacheDir backs the /container-cache dir of every container the plugin runs, created on first use & removed
	// once the plugin's closed & no ApplyUpdates (cacheUsers) still uses it.
	cacheMu    sync.Mutex
	cacheDir   string
	cacheUsers int
	closed     bool
}

func instantiateEcosystem(
	ctx context.Context,
	runtime wazy.Runtime,
	wasm []byte,
	api *hostAPI,
	options ...component.Option,
) (*ecosystem.Ecosystem, error) {
	return ecosystem.Instantiate(ctx, runtime, wasm, ecosystem.Imports{Types: typesHost{}, HostAPI: api}, options...)
}

// NewEcosystemPlugin is plugin (as in the repo config, its `with` holding placeholders rather than secrets), whose
// wasm module is module (see ModuleResolver) & who reaches the network with network (nil for none). The module is
// read & checked to be an ecosystem plugin, of either WASI 0.3 or 0.2, but not instantiated, see LoadEcosystemPlugin.
func (h *Host) NewEcosystemPlugin(
	plugin doupconfig.DoupRepoPlugin,
	module ResolvedModule,
	network *PluginNetwork,
) (*EcosystemPlugin, error) {
	loaded, err := loadModule(module, ecosystemWorld)
	if err != nil {
		return nil, err
	}
	pool, err := newPool(h, plugin, loaded, network, instantiateEcosystem, policy{stdio: true})
	if err != nil {
		return nil, err
	}
	return &EcosystemPlugin{pool: pool}, nil
}

// LoadEcosystemPlugin is NewEcosystemPlugin, but first finds the plugin's module with resolver (downloading a
// package if need be), then creates, instantiates & configures an instance up front, so a plugin that can't be
// found, loaded or configured fails here rather than part way through real work. The instance is pooled.
func (h *Host) LoadEcosystemPlugin(
	ctx context.Context,
	plugin doupconfig.DoupRepoPlugin,
	resolver *ModuleResolver,
	network *PluginNetwork,
) (*EcosystemPlugin, error) {
	module, err := resolver.Resolve(ctx, plugin)
	if err != nil {
		return nil, err
	}
	loaded, err := h.NewEcosystemPlugin(plugin, module, network)
	if err != nil {
		return nil, err
	}
	if err := loaded.pool.warm(ctx); err != nil {
		_ = loaded.Close(ctx)
		return nil, err
	}
	return loaded, nil
}

// Digest is the `sha256:<hex>` digest of the plugin's wasm module, see ResolvedModule.Digest.
func (p *EcosystemPlugin) Digest() string {
	return p.pool.module.Digest
}

// Close closes the plugin's instances & removes its /container-cache dir, once the calls still running are done.
// Calls fail with ErrClosed afterwards.
func (p *EcosystemPlugin) Close(ctx context.Context) error {
	p.pool.close(ctx)
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.closed = true
	return p.removeCacheDir()
}

// removeCacheDir removes the /container-cache dir once the plugin's closed & nothing uses it, call with cacheMu held.
func (p *EcosystemPlugin) removeCacheDir() error {
	if !p.closed || p.cacheUsers > 0 || p.cacheDir == "" {
		return nil
	}
	err := os.RemoveAll(p.cacheDir)
	p.cacheDir = ""
	return err
}

// DiscoverDeps lists the dependencies found in workspace, which the plugin gets read-only at /workspace.
func (p *EcosystemPlugin) DiscoverDeps(ctx context.Context, workspace string) ([]Dependency, error) {
	pol := p.pool.defaultPolicy.withMount(workspace, workspaceDir, true)
	return call(ctx, p.pool, "discover-deps", pol,
		func(ctx context.Context, inst *ecosystem.Ecosystem) (witgo.Result[[]Dependency, types.GuestError], error) {
			return inst.DiscoverDeps(ctx)
		})
}

// LookupVersions looks up the versions dependency may be updated to, nil when it's up to date. The plugin may make
// HTTP requests, through its network, & nothing else.
func (p *EcosystemPlugin) LookupVersions(ctx context.Context, dependency Dependency) (*Versions, error) {
	pol := p.pool.defaultPolicy.withHTTP(p.pool.network.http)
	return call(ctx, p.pool, "lookup-versions", pol,
		func(ctx context.Context, inst *ecosystem.Ecosystem) (witgo.Result[*Versions, types.GuestError], error) {
			return inst.LookupVersions(ctx, dependency)
		})
}

// FetchReleaseNotes fetches the release notes of dependency up to version to. The plugin may make HTTP requests,
// through its network, & nothing else.
func (p *EcosystemPlugin) FetchReleaseNotes(
	ctx context.Context,
	dependency Dependency,
	to string,
) ([]ReleaseNote, error) {
	pol := p.pool.defaultPolicy.withHTTP(p.pool.network.http)
	return call(ctx, p.pool, "fetch-release-notes", pol,
		func(ctx context.Context, inst *ecosystem.Ecosystem) (witgo.Result[[]ReleaseNote, types.GuestError], error) {
			return inst.FetchReleaseNotes(ctx, dependency, to)
		})
}

// ApplyUpdates updates every occurrence of dependency in workspace to version to.
//
// The plugin gets workspace read-write at /workspace, may make HTTP requests & run containers (host-api.run), both
// through its network: the call's containers share a sidecar proxy of their own, see PluginNetwork. It also gets an
// empty read-write /container-init dir, mounted read-only into its containers to keep its scripts out of the
// workspace, removed after the call. Its containers also get a read-write /container-cache dir the plugin can't
// see, shared by every call until Close, for their tooling's caches.
func (p *EcosystemPlugin) ApplyUpdates(ctx context.Context, workspace string, dependency Dependency, to string) error {
	cacheDir, release, err := p.containerCacheDir()
	if err != nil {
		return err
	}
	defer release()
	initDirOnHost, err := os.MkdirTemp("", "doup-container-init-")
	if err != nil {
		return &SandboxError{Plugin: p.pool.plugin, Err: err}
	}
	defer func() { _ = os.RemoveAll(initDirOnHost) }()

	containers := &containerPolicy{
		plugin:  p.pool.name,
		engine:  p.pool.host.containers,
		logger:  p.pool.host.logger,
		network: p.pool.network.containers,
		mounts:  containerMounts{workspace: workspace, init: initDirOnHost, cache: cacheDir},
	}
	if containers.network.mode == containersProxied {
		containers.sandbox = &callSandbox{
			engine: p.pool.host.containers,
			spec:   containers.network.sidecar,
			logger: p.pool.host.logger,
		}
		defer containers.sandbox.close(ctx)
	}
	pol := p.pool.defaultPolicy.
		withHTTP(p.pool.network.http).
		withContainers(containers).
		withMount(workspace, workspaceDir, false).
		withMount(initDirOnHost, initDir, false)
	_, err = call(ctx, p.pool, "apply-updates", pol,
		func(ctx context.Context, inst *ecosystem.Ecosystem) (witgo.Result[struct{}, types.GuestError], error) {
			return inst.ApplyUpdates(ctx, dependency, to)
		})
	return err
}

// containerCacheDir is the host dir of /container-cache, created if it doesn't exist yet. It's kept until release is
// called, even should the plugin be closed meanwhile.
func (p *EcosystemPlugin) containerCacheDir() (dir string, release func(), err error) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.closed {
		return "", nil, ErrClosed
	}
	if p.cacheDir == "" {
		dir, err := os.MkdirTemp("", "doup-container-cache-")
		if err != nil {
			return "", nil, &SandboxError{Plugin: p.pool.plugin, Err: err}
		}
		p.cacheDir = dir
	}
	p.cacheUsers++
	return p.cacheDir, func() {
		p.cacheMu.Lock()
		defer p.cacheMu.Unlock()
		p.cacheUsers--
		if err := p.removeCacheDir(); err != nil {
			p.pool.host.logger.Warn("failed to remove a plugin's container cache", "plugin", p.pool.name, "error", err)
		}
	}, nil
}
