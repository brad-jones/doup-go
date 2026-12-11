package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// gatewayStopGrace is how long a gateway has to exit once its stdin is closed, before it's killed.
const gatewayStopGrace = 5 * time.Second

// SandboxSpec describes a Sandbox.
type SandboxSpec struct {
	// Gateway is the sandbox's gateway container, eg: doup's proxy. Its Network is ignored: it's on the sandbox's
	// network & the daemon's default network, so it's the only route anywhere for the jobs in the sandbox.
	Gateway Spec

	// GatewayAlias is the name the jobs reach the gateway by, eg: "doup-proxy".
	GatewayAlias string
}

// Sandbox is a network of its own, cut off from everything (the host included) but its gateway, a container that
// does have access to the network. The jobs run in it (Sandbox.Run) can only reach the gateway. The gateway's stdin
// & stdout are attached, eg: to configure it & read its events. It's safe for concurrent use.
type Sandbox struct {
	engine  *Engine
	network string
	gateway string
	address netip.Addr

	attached  client.ContainerAttachResult
	stdout    *io.PipeReader
	done      chan struct{}
	copied    chan struct{}
	closeOnce sync.Once
	closeErr  error

	mu     sync.Mutex
	closed bool
	jobs   map[string]struct{}
}

// NewSandbox creates a sandbox & starts its gateway. It needs Docker Engine 28 or newer (an *EngineTooOldError
// otherwise), for isolated bridge gateways. Close it once done.
func (e *Engine) NewSandbox(ctx context.Context, spec SandboxSpec) (*Sandbox, error) {
	if err := e.checkOpen(); err != nil {
		return nil, err
	}
	if spec.GatewayAlias == "" {
		return nil, &InvalidSpecError{Reason: "a sandbox's gateway needs an alias"}
	}
	gateway := spec.Gateway
	gateway.Network = NetworkNone
	if err := gateway.validate(); err != nil {
		return nil, err
	}
	if err := e.checkSandboxSupport(ctx); err != nil {
		return nil, err
	}
	e.startReaper()
	if err := e.ensureImage(ctx, gateway.Image); err != nil {
		return nil, err
	}

	name := "doup-" + randomHex(6)
	_, err := e.client.NetworkCreate(ctx, name, client.NetworkCreateOptions{
		Driver:   "bridge",
		Internal: true,
		Labels:   labels(e.session, roleSandbox),
		// Otherwise the host has an address on the network, & the jobs could reach its services.
		Options: map[string]string{
			"com.docker.network.bridge.gateway_mode_ipv4": "isolated",
			"com.docker.network.bridge.gateway_mode_ipv6": "isolated",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create a sandbox network: %w", err)
	}
	sandbox := &Sandbox{engine: e, network: name, jobs: map[string]struct{}{}}
	if err := sandbox.startGateway(ctx, &gateway, spec.GatewayAlias); err != nil {
		return nil, errors.Join(err, sandbox.Close(ctx))
	}
	return sandbox, nil
}

func (s *Sandbox) startGateway(ctx context.Context, spec *Spec, alias string) error {
	e := s.engine
	created, err := e.client.ContainerCreate(ctx, createOptions(spec, placement{
		session:     e.session,
		role:        roleGateway,
		networkMode: s.network,
		aliases:     []string{alias},
		stdin:       true,
	}))
	if err != nil {
		return fmt.Errorf("create the sandbox's gateway, %s: %w", spec.Image, err)
	}
	s.gateway = created.ID

	// Its route to everywhere else.
	if _, err := e.client.NetworkConnect(ctx, "bridge", client.NetworkConnectOptions{Container: s.gateway}); err != nil {
		return fmt.Errorf("connect the sandbox's gateway to the network: %w", err)
	}

	// Waiting & attaching before it starts, so neither its exit nor any of its output is missed.
	wait := e.client.ContainerWait(e.ctx, s.gateway, client.ContainerWaitOptions{
		Condition: container.WaitConditionNextExit,
	})
	s.attached, err = e.client.ContainerAttach(ctx, s.gateway, client.ContainerAttachOptions{
		Stream: true, Stdin: true, Stdout: true, Stderr: true,
	})
	if err != nil {
		return fmt.Errorf("attach to the sandbox's gateway: %w", err)
	}
	stdoutReader, stdoutWriter := io.Pipe()
	s.stdout = stdoutReader
	stderr, flushStderr := outputWriter(nil, Stderr, spec.Output)
	if stderr == nil {
		stderr = io.Discard
	}
	s.copied = make(chan struct{})
	go func() {
		defer close(s.copied)
		_, err := stdcopy.StdCopy(stdoutWriter, stderr, s.attached.Reader)
		flushStderr()
		_ = stdoutWriter.CloseWithError(err)
	}()
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		select {
		case <-wait.Result:
		case err := <-wait.Error:
			if e.ctx.Err() == nil {
				e.logger.Warn("lost track of a sandbox's gateway", "error", err)
			}
		}
	}()

	if _, err := e.client.ContainerStart(ctx, s.gateway, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start the sandbox's gateway, %s: %w", spec.Image, err)
	}
	inspected, err := e.client.ContainerInspect(ctx, s.gateway, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect the sandbox's gateway: %w", err)
	}
	s.address = endpointAddress(inspected.Container.NetworkSettings, s.network)
	if !s.address.IsValid() {
		return errors.New("the sandbox's gateway has no address on the sandbox's network")
	}
	return nil
}

// endpointAddress is a container's address on a network, IPv4 if it has one.
func endpointAddress(settings *container.NetworkSettings, name string) netip.Addr {
	if settings == nil {
		return netip.Addr{}
	}
	var endpoint *network.EndpointSettings
	if endpoint = settings.Networks[name]; endpoint == nil {
		return netip.Addr{}
	}
	if endpoint.IPAddress.IsValid() {
		return endpoint.IPAddress
	}
	return endpoint.GlobalIPv6Address
}

// GatewayAddress is the gateway's address on the sandbox's network, the only address the jobs can reach.
func (s *Sandbox) GatewayAddress() netip.Addr {
	return s.address
}

// Stdin is the gateway's stdin. Closing it closes the gateway's stdin, nothing else.
func (s *Sandbox) Stdin() io.WriteCloser {
	return stdinWriter{&s.attached}
}

// Stdout is the gateway's stdout. It must be read (eg: io.Copy(io.Discard, ...)) or the gateway blocks once it has
// written enough. It ends once the gateway exits.
func (s *Sandbox) Stdout() io.Reader {
	return s.stdout
}

// Done is closed once the gateway has exited.
func (s *Sandbox) Done() <-chan struct{} {
	return s.done
}

// Run runs a job in the sandbox to completion, as Engine.Run does. Its only route anywhere is the gateway, whatever
// its Network says.
func (s *Sandbox) Run(ctx context.Context, spec Spec) (*Result, error) {
	if err := s.engine.checkOpen(); err != nil {
		return nil, err
	}
	spec.Network = NetworkNone
	if err := spec.validate(); err != nil {
		return nil, err
	}
	return s.engine.run(ctx, &spec, placement{session: s.engine.session, role: roleJob, networkMode: s.network},
		s.track)
}

// track remembers a job, so Close can remove it before the network.
func (s *Sandbox) track(id string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	s.jobs[id] = struct{}{}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.jobs, id)
	}, nil
}

// Close removes the sandbox: its jobs are killed, the gateway's stdin is closed (giving it a few seconds to exit
// before it's killed) & then the network is removed. Errors are logged too, as removal is attempted regardless.
func (s *Sandbox) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		jobs := make([]string, 0, len(s.jobs))
		for id := range s.jobs {
			jobs = append(jobs, id)
		}
		s.mu.Unlock()

		e := s.engine
		var errs []error
		for _, id := range jobs {
			errs = append(errs, e.removeContainer(ctx, id))
		}
		if s.gateway != "" {
			if s.done != nil {
				_ = s.attached.CloseWrite()
				select {
				case <-s.done:
				case <-time.After(gatewayStopGrace):
				}
			}
			errs = append(errs, e.removeContainer(ctx, s.gateway))
		}
		if s.copied != nil {
			// Unblocks the copy when nobody is reading stdout.
			_ = s.stdout.CloseWithError(ErrClosed)
			s.attached.Close()
			<-s.copied
		}
		errs = append(errs, e.removeNetwork(ctx, s.network))
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

// stdinWriter is a gateway's stdin.
type stdinWriter struct {
	attached *client.ContainerAttachResult
}

func (w stdinWriter) Write(p []byte) (int, error) {
	return w.attached.Conn.Write(p)
}

func (w stdinWriter) Close() error {
	return w.attached.CloseWrite()
}
