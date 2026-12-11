package src

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/component"
	"github.com/samyfodil/wazy/component/witgo"
	"github.com/samyfodil/wazy/imports/wasip2"
	"github.com/samyfodil/wazy/imports/wasip3"
	"github.com/samyfodil/wazy/sysfs"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	synchostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin-sync/v0.1.0/host-api"
	synctypes "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin-sync/v0.1.0/types"
	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/types"
)

// instance is one instance of a plugin, the world's generated bindings.
type instance interface {
	Configure(ctx context.Context, config string) (witgo.Result[struct{}, types.GuestError], error)
	Close(ctx context.Context) error
}

// instantiateFunc instantiates a plugin of a world with the generated bindings, api implementing its host-api.
type instantiateFunc[I instance] func(
	ctx context.Context,
	runtime wazy.Runtime,
	wasm []byte,
	api *hostAPI,
	options ...component.Option,
) (I, error)

// pool hands out sessions (instances, with the host state they were made with) of one plugin: it's the lifecycle every
// plugin world shares. Instances aren't safe for concurrent use, so a session is only ever used by one call at a time.
//
//  1. A session is created with a policy: its instance gets the host's WASI & host-api, all gated.
//  2. The plugin's `configure` export is called with its config, with no I/O at all whatever the policy grants.
//  3. Only then is the policy granted (the gate opened), & the session used for calls.
//
// Calls needing more than the world's default policy get a session of their own (call), the rest share idle
// sessions (callPooled). A session that traps is closed rather than reused.
type pool[I instance] struct {
	host        *Host
	plugin      string
	name        string
	module      *module
	config      string
	network     *PluginNetwork
	instantiate instantiateFunc[I]

	// defaultPolicy is what pooled sessions are granted & what call specific policies build on.
	defaultPolicy policy

	mu     sync.Mutex
	idle   []*session[I]
	closed bool
}

func newPool[I instance](
	host *Host,
	plugin doupconfig.DoupRepoPlugin,
	module *module,
	network *PluginNetwork,
	instantiate instantiateFunc[I],
	defaultPolicy policy,
) (*pool[I], error) {
	with := plugin.With
	if with == nil {
		with = map[string]any{}
	}
	config, err := json.Marshal(with)
	if err != nil {
		return nil, &InstantiateError{Plugin: plugin.Use, Err: fmt.Errorf("its config can't be serialized: %w", err)}
	}
	if network == nil {
		network = NoNetwork()
	}
	return &pool[I]{
		host:          host,
		plugin:        plugin.Use,
		name:          plugin.Name(),
		module:        module,
		config:        string(config),
		network:       network,
		instantiate:   instantiate,
		defaultPolicy: defaultPolicy,
	}, nil
}

// session is an instance & the host side of it, see hostAPI.
type session[I instance] struct {
	inst I
	api  *hostAPI
}

// isClosed is whether the pool, or its host, has been closed.
func (p *pool[I]) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed || p.host.closed.Load()
}

// create instantiates & configures a new session that's granted pol once configured.
func (p *pool[I]) create(ctx context.Context, pol policy) (*session[I], error) {
	if p.isClosed() {
		return nil, ErrClosed
	}
	gate := &gate{}
	api := newHostAPI(gate, pol.containers)

	var fs wazy.FSConfig
	for _, m := range pol.mounts {
		if info, err := os.Stat(m.host); err != nil || !info.IsDir() {
			if err == nil {
				err = fmt.Errorf("%s is not a directory", m.host)
			}
			return nil, &SandboxError{Plugin: p.plugin, Err: err}
		}
		if fs == nil {
			fs = wazy.NewFSConfig()
		}
		fs = fs.WithSysFSMount(&mountFS{fs: sysfs.DirFS(m.host), gate: gate, readOnly: m.readOnly}, m.guest)
	}
	var stdout, stderr *gatedWriter
	if pol.stdio {
		stdout, stderr = &gatedWriter{gate: gate, w: p.host.stdout}, &gatedWriter{gate: gate, w: p.host.stderr}
	}
	client := guestClient(gate, pol.http)

	options := []component.Option{
		component.WithCompileCache(p.host.cache),
		component.WithInstanceHook(func(inst *component.Instance) { api.inst = inst }),
	}
	switch p.module.flavour {
	case flavourP2:
		config := wasip2.WASIConfig{FS: fs, EnableHTTP: true, HTTPClient: client}
		if stdout != nil {
			config.Stdout, config.Stderr = stdout, stderr
		}
		options = append(options, wasip2.WithWASI(config)...)
		options = append(options, synchostapi.Options(syncHostAPI{api})...)
		options = append(options, synctypes.Options(typesHost{})...)
	default:
		config := wasip3.Config{FS: fs, HTTPClient: client}
		if stdout != nil {
			config.Stdout, config.Stderr = stdout, stderr
		}
		options = append(options, wasip3.With(config)...)
		if p.module.wasiP2 {
			// Only for the guest's own runtime (see module.wasiP2): its HTTP is WASI 0.3's.
			p2 := wasip2.WASIConfig{FS: fs}
			if stdout != nil {
				p2.Stdout, p2.Stderr = stdout, stderr
			}
			options = append(options, wasip2.WithWASI(p2)...)
		}
	}

	inst, err := p.instantiate(ctx, p.host.runtime, p.module.wasm, api, options...)
	if err != nil {
		api.stop()
		return nil, &InstantiateError{Plugin: p.plugin, Err: err}
	}
	s := &session[I]{inst: inst, api: api}

	// What the guest starts within configure (eg: a request it doesn't await) is refused & cancelled once it returns,
	// as wazy may carry it on later, on goroutines of its own.
	configureCtx, cancelConfigure := context.WithCancel(context.WithValue(ctx, configuringKey{}, true))
	result, err := inst.Configure(configureCtx, p.config)
	cancelConfigure()
	if err != nil {
		p.closeSession(ctx, s)
		return nil, &TrapError{Plugin: p.plugin, Export: "configure", Err: err}
	}
	if result.IsErr {
		p.closeSession(ctx, s)
		return nil, &ConfigureError{Plugin: p.plugin, Err: newGuestError(result.Err)}
	}

	// Only now that the guest is configured is it given the I/O its policy describes.
	gate.grant()
	return s, nil
}

// checkout takes an idle session, or creates one with the default policy. Hand it back with checkin.
func (p *pool[I]) checkout(ctx context.Context) (*session[I], error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrClosed
	}
	if n := len(p.idle); n > 0 {
		s := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return s, nil
	}
	p.mu.Unlock()
	return p.create(ctx, p.defaultPolicy)
}

// checkin returns a healthy session to the pool, or closes it when the pool's been closed.
func (p *pool[I]) checkin(ctx context.Context, s *session[I]) {
	p.mu.Lock()
	if !p.closed {
		p.idle = append(p.idle, s)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.closeSession(ctx, s)
}

// warm creates an instance (compiling the module if need be) & pools it, so a plugin that can't be instantiated or
// configured fails up front.
func (p *pool[I]) warm(ctx context.Context) error {
	s, err := p.checkout(ctx)
	if err != nil {
		return err
	}
	p.checkin(ctx, s)
	return nil
}

// close closes every idle session, those in use are closed as they're returned.
func (p *pool[I]) close(ctx context.Context) {
	p.mu.Lock()
	idle := p.idle
	p.idle, p.closed = nil, true
	p.mu.Unlock()
	for _, s := range idle {
		p.closeSession(ctx, s)
	}
}

// closeSession stops (& waits for) the containers the session's guest still has running, then closes its instance.
func (p *pool[I]) closeSession(ctx context.Context, s *session[I]) {
	s.api.stop()
	if err := s.inst.Close(context.WithoutCancel(ctx)); err != nil && !p.host.closed.Load() {
		p.host.logger.Warn("failed to close a plugin instance", "plugin", p.name, "error", err)
	}
}

// callFunc calls an export on an instance, returning the guest's result & any error within the runtime (a trap).
type callFunc[I instance, R any] func(ctx context.Context, inst I) (witgo.Result[R, types.GuestError], error)

// call calls export (its WIT name, used in errors) on a session of its own, granted pol & closed afterwards, once
// anything it left running has stopped.
func call[I instance, R any](ctx context.Context, p *pool[I], export string, pol policy, fn callFunc[I, R]) (R, error) {
	s, err := p.create(ctx, pol)
	if err != nil {
		var zero R
		return zero, err
	}
	defer p.closeSession(ctx, s)
	result, _, err := invoke(ctx, p, s.inst, export, fn)
	return result, err
}

// callPooled is call on a pooled session (granted the default policy), returned to the pool afterwards unless it
// trapped. A guest returning an error leaves its session healthy.
func callPooled[I instance, R any](ctx context.Context, p *pool[I], export string, fn callFunc[I, R]) (R, error) {
	s, err := p.checkout(ctx)
	if err != nil {
		var zero R
		return zero, err
	}
	result, healthy, err := invoke(ctx, p, s.inst, export, fn)
	if healthy {
		p.checkin(ctx, s)
	} else {
		p.closeSession(ctx, s)
	}
	return result, err
}

// invoke calls fn on inst, wrapping a trap as a *TrapError & a guest's error as a *GuestCallError. An instance that
// trapped isn't healthy, it can't be called again.
func invoke[I instance, R any](
	ctx context.Context,
	p *pool[I],
	inst I,
	export string,
	fn callFunc[I, R],
) (result R, healthy bool, err error) {
	got, err := fn(ctx, inst)
	switch {
	case err != nil:
		return result, false, &TrapError{Plugin: p.plugin, Export: export, Err: err}
	case got.IsErr:
		return result, true, &GuestCallError{Plugin: p.plugin, Export: export, Err: newGuestError(got.Err)}
	}
	return got.Ok, true, nil
}
