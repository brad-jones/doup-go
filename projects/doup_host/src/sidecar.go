package src

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

const (
	// proxyStartTimeout is the longest a sidecar proxy may take to be ready, pulling its image included.
	proxyStartTimeout = 5 * time.Minute

	// nobody is who the proxy runs as without a cache dir to own.
	nobody = "65534:65534"
)

// sidecarSpec is the sidecar proxy a plugin's containers reach the network through, see doupproxy's README.
type sidecarSpec struct {
	// plugin is the plugin's name, attached to the proxy's logs.
	plugin string
	image  string

	// session is the plugin's view of the network, the same as its in process session's.
	session doupproxy.SessionSpec

	// cacheDir is the shared response cache's dir on the host, "" when it's off.
	cacheDir string
	cache    *doupproxy.CacheOptions

	// idToken is for OIDC secrets, only set when the plugin has one.
	idToken *doupproxy.GithubIDToken
}

// callSandbox is the sidecar proxy of one call's containers, started on its first host-api.run & shared by every
// container of the call, then closed with it. It's only ever the calling plugin's: its own session, rules & secrets.
type callSandbox struct {
	engine *doupcontainer.Engine
	spec   *sidecarSpec
	logger *slog.Logger

	mu      sync.Mutex
	started bool
	closed  bool
	sandbox *doupcontainer.Sandbox
	caFile  string
	err     error
}

// get starts the sandbox, if it isn't already, returning it & the path of its proxy's CA certificate.
func (s *callSandbox) get(ctx context.Context) (*doupcontainer.Sandbox, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, "", ErrClosed
	}
	if !s.started {
		s.started = true
		// Shared by every run of the call, so not stopped by the one that happens to start it being cancelled. It's
		// bounded by proxyStartTimeout, & removed with the call.
		s.sandbox, s.caFile, s.err = startSidecar(context.WithoutCancel(ctx), s.engine, s.spec, s.logger)
	}
	return s.sandbox, s.caFile, s.err
}

// close removes the sandbox (killing what's still running in it) & the CA certificate. Never fails, what can't be
// removed is logged.
func (s *callSandbox) close(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.sandbox != nil {
		if err := s.sandbox.Close(context.WithoutCancel(ctx)); err != nil {
			s.logger.Warn("failed to remove a plugin's sidecar proxy", "plugin", s.spec.plugin, "error", err)
		}
	}
	if s.caFile != "" {
		_ = os.Remove(s.caFile)
	}
}

// startSidecar runs the proxy in a new sandbox & waits for it to be ready, returning the sandbox & a file holding the
// proxy's CA certificate (for the containers behind it to trust).
func startSidecar(
	ctx context.Context,
	engine *doupcontainer.Engine,
	spec *sidecarSpec,
	logger *slog.Logger,
) (*doupcontainer.Sandbox, string, error) {
	ctx, cancel := context.WithTimeout(ctx, proxyStartTimeout)
	defer cancel()

	gateway := doupcontainer.Spec{
		Image:    spec.image,
		User:     nobody,
		Hardened: true,
		Output: func(_ doupcontainer.Stream, line string) {
			if strings.TrimSpace(line) != "" {
				logger.Debug("proxy: "+line, "plugin", spec.plugin)
			}
		},
	}
	if spec.cacheDir != "" {
		// As the cache's owner, so what it writes there stays theirs.
		if owner := doupcontainer.OwnerOf(spec.cacheDir); owner != "" {
			gateway.User = owner
		}
		gateway.Mounts = []doupcontainer.Mount{{Source: spec.cacheDir, Target: doupproxy.CacheDir}}
	}
	sandbox, err := engine.NewSandbox(
		ctx,
		doupcontainer.SandboxSpec{Gateway: gateway, GatewayAlias: doupproxy.ProxyAlias},
	)
	if err != nil {
		return nil, "", err
	}
	fail := func(err error) (*doupcontainer.Sandbox, string, error) {
		if closeErr := sandbox.Close(context.WithoutCancel(ctx)); closeErr != nil {
			logger.Warn("failed to remove a plugin's sidecar proxy", "plugin", spec.plugin, "error", closeErr)
		}
		return nil, "", err
	}

	// Its stdout must be read until it exits, or it blocks once it has written enough.
	ready := make(chan proxyReady, 1)
	go readProxyEvents(sandbox.Stdout(), spec.plugin, logger, func(r proxyReady) { ready <- r })

	// The config holds secrets, so it only ever goes over stdin, never in the env, the args or `docker inspect`.
	config := doupproxy.ProxyConfig{
		ListenAddress: sandbox.GatewayAddress(),
		Port:          doupproxy.ProxyPort,
		Session:       spec.session,
		IDToken:       spec.idToken,
	}
	if spec.cacheDir != "" {
		config.Cache = spec.cache
	}
	if err := json.NewEncoder(sandbox.Stdin()).Encode(config); err != nil {
		return fail(fmt.Errorf("failed to configure the proxy: %w", err))
	}

	var caPEM string
	select {
	case r := <-ready:
		if r.err != nil {
			return fail(fmt.Errorf("the proxy did not start: %w", r.err))
		}
		caPEM = r.caPEM
	case <-ctx.Done():
		return fail(fmt.Errorf("timed out starting the proxy: %w", ctx.Err()))
	}

	caFile, err := writeCAFile(caPEM)
	if err != nil {
		return fail(err)
	}
	return sandbox, caFile, nil
}

// writeCAFile writes the proxy's CA certificate to a temp file readable by whoever the containers run as.
func writeCAFile(caPEM string) (string, error) {
	file, err := os.CreateTemp("", "doup-proxy-ca-*.pem")
	if err != nil {
		return "", fmt.Errorf("failed to write the proxy's CA: %w", err)
	}
	_, err = file.WriteString(caPEM)
	err = errors.Join(err, file.Close(), os.Chmod(file.Name(), 0o644))
	if err != nil {
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("failed to write the proxy's CA: %w", err)
	}
	return file.Name(), nil
}

// proxyReady is the proxy's CA certificate once it's ready, or why it didn't start.
type proxyReady struct {
	caPEM string
	err   error
}

// readProxyEvents reads the proxy's events (lines of JSON) from stdout until it's closed: ready is called once, with
// its CA certificate or why it didn't start, & its logs are traced as the plugin's.
func readProxyEvents(stdout io.Reader, plugin string, logger *slog.Logger, ready func(proxyReady)) {
	isReady := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var event doupproxy.ProxyEvent
		if err := json.Unmarshal(line, &event); err != nil {
			if text := strings.TrimSpace(string(line)); text != "" {
				logger.Debug("proxy: "+text, "plugin", plugin)
			}
			continue
		}
		switch {
		case event.Ready != nil && !isReady:
			isReady = true
			ready(proxyReady{caPEM: event.Ready.CACertPEM})
		case event.Log != nil:
			doupproxy.Trace(logger, plugin, *event.Log)
		case event.Error != nil && !isReady:
			isReady = true
			ready(proxyReady{err: errors.New(event.Error.Message)})
		case event.Error != nil:
			logger.Warn("the proxy failed: "+event.Error.Message, "plugin", plugin)
		}
	}
	if !isReady {
		ready(proxyReady{err: errors.New("it exited before it was ready")})
	}
	// The scanner stops at a line too long for it, but the proxy's output must still be read.
	_, _ = io.Copy(io.Discard, stdout)
}
