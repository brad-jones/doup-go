package src

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
	hostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/host-api"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/samyfodil/wazy/component/witgo"
)

const (
	// workspaceDir is where the guest's workspace is mounted in its containers, & their default working dir.
	workspaceDir = "/workspace"

	// initDir is where the guest's `/container-init` dir is mounted in its containers.
	initDir = "/container-init"

	// containerCacheDir is where the plugin's cache dir is mounted in its containers.
	containerCacheDir = "/container-cache"

	// runTimeout is the longest a container may take, pulling its image included, before it's killed.
	runTimeout = 30 * time.Minute

	// maxErrorStderr is how much of a failed command's stderr the guest gets.
	maxErrorStderr = 4096
)

type runResult = witgo.Result[hostapi.RunOutput, hostapi.RunError]

// containerNetworkMode is how a guest's containers reach the network.
type containerNetworkMode int

const (
	// containersNone is no network at all, the zero value.
	containersNone containerNetworkMode = iota

	// containersProxied is only through a sidecar proxy, see sidecarSpec.
	containersProxied

	// containersDirect is straight onto the daemon's default network, no rules are enforced. Only for when the bot
	// config has disabled the proxy.
	containersDirect
)

// containerNetwork is how a plugin's containers reach the network, sidecar is set when proxied.
type containerNetwork struct {
	mode    containerNetworkMode
	sidecar *sidecarSpec
}

// containerMounts are the host dirs mounted into every container a guest runs.
type containerMounts struct {
	// workspace is mounted at /workspace, the same dir (& permissions) the guest sees as /workspace.
	workspace         string
	workspaceReadOnly bool

	// init is mounted read-only at /container-init, the same dir the guest sees as /container-init.
	init string

	// cache is mounted read-write at /container-cache, the guest can't see it. It's the plugin's, shared by every
	// container it runs.
	cache string
}

// containerPolicy permits a session's guest to run containers with host-api.run.
type containerPolicy struct {
	plugin  string
	engine  *doupcontainer.Engine
	logger  *slog.Logger
	mounts  containerMounts
	network containerNetwork

	// sandbox is the call's sidecar proxy, when proxied.
	sandbox *callSandbox
}

// run runs request to completion, as host-api.run.
func (p *containerPolicy) run(ctx context.Context, request hostapi.RunRequest) runResult {
	if len(request.Command) == 0 {
		return runFailed(hostapi.RunErrorInvalidRequest("a container command must be given"))
	}
	if p.engine == nil {
		return runFailed(hostapi.RunErrorRuntime("no container engine is available to the plugin host"))
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	output := func(stream doupcontainer.Stream, line string) {
		if strings.TrimSpace(line) != "" {
			p.logger.Debug(line, "plugin", p.plugin, "image", request.Image, "stream", stream)
		}
	}
	var (
		result *doupcontainer.Result
		err    error
	)
	if p.network.mode == containersProxied {
		sandbox, caFile, sandboxErr := p.sandbox.get(ctx)
		if sandboxErr != nil {
			return runFailed(
				hostapi.RunErrorRuntime(fmt.Sprintf("failed to start the proxy for %s: %v", request.Image, sandboxErr)),
			)
		}
		result, err = sandbox.Run(ctx, containerSpec(request, p.mounts, p.network.mode, caFile, output))
	} else {
		result, err = p.engine.Run(ctx, containerSpec(request, p.mounts, p.network.mode, "", output))
	}
	return runOutcome(request, result, err)
}

// containerSpec is what's run for request. With containersProxied, caFile is the sidecar proxy's CA.
func containerSpec(
	request hostapi.RunRequest,
	mounts containerMounts,
	network containerNetworkMode,
	caFile string,
	output func(doupcontainer.Stream, string),
) doupcontainer.Spec {
	spec := doupcontainer.Spec{
		Image:      request.Image,
		Command:    request.Command,
		WorkingDir: workspaceDir,
		// So what it writes stays the workspace owner's.
		User: doupcontainer.OwnerOf(mounts.workspace),
		Mounts: []doupcontainer.Mount{
			{Source: mounts.workspace, Target: workspaceDir, ReadOnly: mounts.workspaceReadOnly},
			{Source: mounts.init, Target: initDir, ReadOnly: true},
			{Source: mounts.cache, Target: containerCacheDir},
		},
		Output: output,
	}
	if request.Entrypoint != nil {
		spec.Entrypoint = []string{*request.Entrypoint}
	}
	if request.WorkingDir != nil {
		spec.WorkingDir = *request.WorkingDir
	}
	for _, env := range request.Env {
		spec.Env = append(spec.Env, env.F0+"="+env.F1)
	}
	switch network {
	case containersProxied:
		// Its only route anywhere is the proxy, set last so the plugin can't point the container elsewhere.
		for _, env := range doupproxy.ProxyEnv() {
			spec.Env = append(spec.Env, env.Name+"="+env.Value)
		}
		spec.Mounts = append(spec.Mounts, doupcontainer.Mount{Source: caFile, Target: doupproxy.CACertPath, ReadOnly: true})
	case containersDirect:
		spec.Network = doupcontainer.NetworkDirect
	default:
		spec.Network = doupcontainer.NetworkNone
	}
	return spec
}

// runOutcome is what the guest gets for a container that ran with result & err.
func runOutcome(request hostapi.RunRequest, result *doupcontainer.Result, err error) runResult {
	var exit *doupcontainer.ExitError
	switch {
	case errors.As(err, &exit):
		code := int64(exit.ExitCode)
		return runFailed(hostapi.RunErrorExited(hostapi.RunExit{
			Code:   &code,
			Stdout: string(exit.Stdout),
			Stderr: tail(strings.TrimRight(string(exit.Stderr), " \t\r\n"), maxErrorStderr),
		}))
	case err != nil:
		return runFailed(hostapi.RunErrorRuntime(fmt.Sprintf("failed to run %s: %v", request.Image, err)))
	}
	return runResult{Ok: hostapi.RunOutput{Stdout: string(result.Stdout), Stderr: string(result.Stderr)}}
}

func runFailed(err hostapi.RunError) runResult {
	return runResult{Err: err, IsErr: true}
}

// tail is the last limit bytes of text, moved forward to the start of a rune.
func tail(text string, limit int) string {
	start := max(len(text)-limit, 0)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}
