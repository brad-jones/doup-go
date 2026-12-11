package src

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// DefaultReaperImage is the Ryuk image run as the reaper, see ReaperOptions.
const DefaultReaperImage = "docker.io/testcontainers/ryuk:0.14.0"

const (
	// reaperPort is where Ryuk listens.
	reaperPort = "8080/tcp"
	// reaperConnectTimeout bounds connecting to the reaper once it's started.
	reaperConnectTimeout = 30 * time.Second
	// defaultSocket is where the daemon's socket usually is, on the daemon's host.
	defaultSocket = "/var/run/docker.sock"
)

// ReaperOptions configure the reaper: a [Ryuk](https://github.com/testcontainers/moby-ryuk) container that removes
// everything an Engine created once the Engine's connection to it drops for 10 seconds, ie: once doup has exited,
// however it exited (eg: SIGKILL, a crash or the power going). It's started in the background alongside the first
// container, nothing waits for it, & when it can't be started a warning is logged & everything carries on without it.
type ReaperOptions struct {
	// Disabled turns the reaper off, eg: for a daemon that can't run it (Podman, a remote daemon without its socket at
	// /var/run/docker.sock). Leftovers of a crash then need Prune.
	Disabled bool

	// Image overrides DefaultReaperImage, eg: with a mirror.
	Image string

	// SocketPath is the daemon's socket on the daemon's host, mounted into the reaper so it can remove things. It's
	// worked out from the daemon's address when empty (Docker Desktop's is always /var/run/docker.sock).
	SocketPath string

	// Privileged runs the reaper privileged, needed where eg: SELinux stops it using the socket.
	Privileged bool
}

// reaper is an Engine's connection to its reaper.
type reaper struct {
	once    sync.Once
	started atomic.Bool
	done    chan struct{} // closed once the reaper is connected, or failed to be
	err     error
	conn    net.Conn
}

// startReaper starts the reaper in the background, the first time it's called.
func (e *Engine) startReaper() {
	if e.reaperOpts.Disabled {
		return
	}
	e.reaper.once.Do(func() {
		e.reaper.done = make(chan struct{})
		e.reaper.started.Store(true)
		go func() {
			defer close(e.reaper.done)
			conn, err := e.connectReaper(e.ctx)
			if err != nil {
				e.reaper.err = err
				if e.ctx.Err() == nil {
					e.logger.Warn("the container reaper is unavailable, containers left behind by a crash need pruning",
						"error", err)
				}
				return
			}
			e.reaper.conn = conn
		}()
	})
}

// WaitReaper starts the reaper (unless it's already started) & waits for it to be connected, returning why it
// couldn't be. Nothing needs to wait for it, but those that care can. It's nil when the reaper is disabled.
func (e *Engine) WaitReaper(ctx context.Context) error {
	if e.reaperOpts.Disabled {
		return nil
	}
	if err := e.checkOpen(); err != nil {
		return err
	}
	e.startReaper()
	select {
	case <-e.reaper.done:
		return e.reaper.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stop disconnects from the reaper, once it's started (it's cancelled by then), which then reaps & exits.
func (r *reaper) stop() {
	if !r.started.Load() {
		return
	}
	<-r.done
	if r.conn != nil {
		_ = r.conn.Close()
	}
}

// connectReaper runs the reaper & registers this Engine's session with it.
func (e *Engine) connectReaper(ctx context.Context) (net.Conn, error) {
	image := e.reaperOpts.Image
	if image == "" {
		image = DefaultReaperImage
	}
	if err := e.ensureImage(ctx, image); err != nil {
		return nil, err
	}
	socket := e.reaperOpts.SocketPath
	if socket == "" {
		info, err := e.client.Info(ctx, client.InfoOptions{})
		if err != nil {
			return nil, fmt.Errorf("get the docker daemon's info: %w", err)
		}
		socket = reaperSocket(e.client.DaemonHost(), info.Info.OperatingSystem)
	}
	address, err := reaperAddress(e.client.DaemonHost())
	if err != nil {
		return nil, err
	}

	port := network.MustParsePort(reaperPort)
	created, err := e.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:        image,
			Labels:       map[string]string{ManagedLabel: "true", ReaperLabel: e.session, roleLabel: "reaper"},
			ExposedPorts: network.PortSet{port: {}},
		},
		HostConfig: &container.HostConfig{
			AutoRemove: true,
			Privileged: e.reaperOpts.Privileged,
			Mounts: []mount.Mount{
				{Type: mount.TypeBind, Source: socket, Target: defaultSocket},
			},
			PortBindings: network.PortMap{port: {{HostIP: address.bind}}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create the reaper: %w", err)
	}
	conn, err := e.startAndConnectReaper(ctx, created.ID, port, address.dial)
	if err != nil {
		_ = e.removeContainer(ctx, created.ID)
		return nil, err
	}
	return conn, nil
}

func (e *Engine) startAndConnectReaper(ctx context.Context, id string, port network.Port, host string) (
	net.Conn, error,
) {
	if _, err := e.client.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("start the reaper: %w", err)
	}
	inspected, err := e.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect the reaper: %w", err)
	}
	var hostPort string
	if settings := inspected.Container.NetworkSettings; settings != nil {
		for _, binding := range settings.Ports[port] {
			if binding.HostPort != "" {
				hostPort = binding.HostPort
				break
			}
		}
	}
	if hostPort == "" {
		return nil, errors.New("the reaper's port isn't published")
	}

	// The port is published before the reaper listens, so connecting is retried until it answers.
	ctx, cancel := context.WithTimeout(ctx, reaperConnectTimeout)
	defer cancel()
	filter := reaperFilter(e.session)
	var dialer net.Dialer
	for {
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, hostPort))
		if err == nil {
			if err = reaperHandshake(ctx, conn, filter); err == nil {
				return conn, nil
			}
			_ = conn.Close()
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("connect to the reaper at %s:%s: %w", host, hostPort, err)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// reaperFilter is the line telling the reaper what to reap: everything labelled with session.
func reaperFilter(session string) string {
	return url.Values{"label": {SessionLabel + "=" + session}}.Encode() + "\n"
}

// reaperHandshake sends the filter & waits for the reaper's ACK.
func reaperHandshake(ctx context.Context, conn net.Conn, filter string) error {
	deadline := time.Now().Add(5 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := conn.Write([]byte(filter)); err != nil {
		return fmt.Errorf("send the reaper its filter: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return fmt.Errorf("read the reaper's ACK: %w", err)
	}
	if strings.TrimSpace(line) != "ACK" {
		return fmt.Errorf("the reaper answered %q rather than ACK", strings.TrimSpace(line))
	}
	return conn.SetDeadline(time.Time{})
}

// reaperSocket is where the daemon's socket is on the daemon's host, given the daemon's address & operating system.
func reaperSocket(daemonHost, operatingSystem string) string {
	if strings.Contains(operatingSystem, "Docker Desktop") {
		return defaultSocket
	}
	if path, ok := strings.CutPrefix(daemonHost, "unix://"); ok && path != "" {
		return path
	}
	return defaultSocket
}

// address is where the reaper's port is published (bind) & where it's reached (dial).
type address struct {
	bind netip.Addr
	dial string
}

// reaperAddress is where the reaper's port is published & reached for a daemon at daemonHost: the loopback for a
// local daemon (a socket or named pipe), the daemon's host otherwise.
func reaperAddress(daemonHost string) (address, error) {
	parsed, err := url.Parse(daemonHost)
	if err != nil {
		return address{}, fmt.Errorf("parse the docker host %q: %w", daemonHost, err)
	}
	switch parsed.Scheme {
	case "unix", "npipe":
		return address{bind: netip.MustParseAddr("127.0.0.1"), dial: "127.0.0.1"}, nil
	case "tcp", "http", "https":
		host := parsed.Hostname()
		if host == "" {
			return address{}, fmt.Errorf("the docker host %q has no hostname", daemonHost)
		}
		return address{dial: host}, nil
	default:
		return address{}, fmt.Errorf("the docker host %q isn't supported by the reaper", daemonHost)
	}
}
