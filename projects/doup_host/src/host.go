package src

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync/atomic"

	"github.com/samyfodil/wazy"
	"github.com/samyfodil/wazy/component"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

// Options configures a Host.
type Options struct {
	// Logger gets the output of the containers plugins run (at debug) & warnings. Discarded when nil.
	Logger *slog.Logger

	// Containers runs the containers plugins ask for (host-api.run), nil fails every run with a `runtime` error.
	Containers *doupcontainer.Engine

	// Stdout & Stderr get plugins' output, os.Stdout & os.Stderr when nil. Plugins write to them concurrently.
	Stdout io.Writer
	Stderr io.Writer
}

// Host runs doup's WASM plugins, make one per doup run & Close it once done. It holds the WebAssembly runtime &
// what it has compiled, shared by every plugin. It's safe for concurrent use.
type Host struct {
	runtime    wazy.Runtime
	cache      *component.CompileCache
	logger     *slog.Logger
	containers *doupcontainer.Engine
	stdout     io.Writer
	stderr     io.Writer
	closed     atomic.Bool
}

// New creates a Host.
func New(ctx context.Context, options Options) *Host {
	host := &Host{
		runtime:    wazy.NewRuntime(ctx),
		cache:      component.NewCompileCache(),
		logger:     options.Logger,
		containers: options.Containers,
		stdout:     options.Stdout,
		stderr:     options.Stderr,
	}
	if host.logger == nil {
		host.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if host.stdout == nil {
		host.stdout = os.Stdout
	}
	if host.stderr == nil {
		host.stderr = os.Stderr
	}
	return host
}

// Close closes the runtime & everything it runs: plugins fail with ErrClosed afterwards. Close plugins first, to
// remove their temp dirs.
func (h *Host) Close(ctx context.Context) error {
	if !h.closed.CompareAndSwap(false, true) {
		return nil
	}
	return errors.Join(h.cache.Close(ctx), h.runtime.Close(ctx))
}
