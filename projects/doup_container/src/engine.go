package src

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/moby/moby/client"
	"golang.org/x/sync/singleflight"
)

// removeTimeout bounds removing a container or network, which happens even once the caller's context is done.
const removeTimeout = 30 * time.Second

// Options configure an Engine.
type Options struct {
	// Logger gets warnings, eg: a container that couldn't be removed or a reaper that couldn't start. Discarded when
	// nil.
	Logger *slog.Logger

	// Reaper configures the crash safety net, see ReaperOptions.
	Reaper ReaperOptions
}

// Engine runs containers. Make one per process (or doup run) & Close it once done. It's safe for concurrent use.
type Engine struct {
	client  *client.Client
	logger  *slog.Logger
	session string

	// ctx lives until Close, for work shared between callers (image pulls, the reaper).
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool

	pulls      singleflight.Group
	reaper     reaper
	sandboxes  sandboxSupport
	reaperOpts ReaperOptions
}

// Connect finds the docker daemon the way the docker CLI does (`DOCKER_HOST`, `DOCKER_CONTEXT`, the current context,
// the default socket) & checks it's reachable.
func Connect(ctx context.Context, options Options) (*Engine, error) {
	clientOpts, err := clientOptions()
	if err != nil {
		return nil, err
	}
	cli, err := client.New(clientOpts...)
	if err != nil {
		return nil, fmt.Errorf("configure the docker client: %w", err)
	}
	engine, err := newEngine(ctx, cli, options)
	if err != nil {
		_ = cli.Close()
		return nil, err
	}
	return engine, nil
}

// newEngine wraps a client, which it then owns.
func newEngine(ctx context.Context, cli *client.Client, options Options) (*Engine, error) {
	if _, err := cli.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		return nil, &DaemonUnreachableError{Host: cli.DaemonHost(), Err: err}
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	engineCtx, cancel := context.WithCancel(context.Background())
	return &Engine{
		client:     cli,
		logger:     logger,
		session:    randomHex(8),
		ctx:        engineCtx,
		cancel:     cancel,
		reaperOpts: options.Reaper,
	}, nil
}

// Session identifies this Engine's containers & networks, by their SessionLabel.
func (e *Engine) Session() string {
	return e.session
}

// Close removes whatever this Engine created that's still around (eg: a Sandbox that wasn't closed), disconnects the
// reaper & releases the client. Anything left after an error is removed by the reaper, or Prune.
func (e *Engine) Close(ctx context.Context) error {
	if !e.closed.CompareAndSwap(false, true) {
		return nil
	}
	_, err := e.removeWhere(ctx, func(session string) bool { return session == e.session })
	e.cancel()
	e.reaper.stop()
	return errors.Join(err, e.client.Close())
}

func (e *Engine) checkOpen() error {
	if e.closed.Load() {
		return ErrClosed
	}
	return nil
}

// removeContainer force removes (killing it when it's running) a container, whatever ctx's state.
func (e *Engine) removeContainer(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	_, err := e.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	if err != nil && !isNotFound(err) {
		e.logger.Warn("failed to remove a container", "container", id, "error", err)
		return fmt.Errorf("remove container %s: %w", id, err)
	}
	return nil
}

// removeNetwork removes a network, whatever ctx's state.
func (e *Engine) removeNetwork(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	_, err := e.client.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	if err != nil && !isNotFound(err) {
		e.logger.Warn("failed to remove a network", "network", name, "error", err)
		return fmt.Errorf("remove network %s: %w", name, err)
	}
	return nil
}

// randomHex is n random bytes, hex encoded.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// sandboxSupport remembers that the daemon can isolate sandboxes, once it's been checked.
type sandboxSupport struct {
	mu        sync.Mutex
	supported bool
}
