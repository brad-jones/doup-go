package src

import (
	"errors"
	"strings"
	"testing"

	"github.com/samyfodil/wazy/component/witgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
	hostapi "github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/host-api"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

func request(command ...string) hostapi.RunRequest {
	return hostapi.RunRequest{
		Image:   "docker.io/library/busybox:stable",
		Command: command,
		Env:     []witgo.Tuple2[string, string]{{F0: "GREETING", F1: "hello"}, {F0: "HTTP_PROXY", F1: "http://elsewhere"}},
	}
}

func TestContainersGetTheGuestsDirs(t *testing.T) {
	mounts := containerMounts{workspace: "/ws", workspaceReadOnly: true, init: "/init", cache: "/cache"}
	spec := containerSpec(request("true"), mounts, containersNone, "", nil)

	assert.Equal(t, "docker.io/library/busybox:stable", spec.Image)
	assert.Equal(t, []string{"true"}, spec.Command)
	assert.Equal(t, "/workspace", spec.WorkingDir)
	assert.Nil(t, spec.Entrypoint)
	assert.Equal(t, doupcontainer.NetworkNone, spec.Network)
	assert.Equal(t, []doupcontainer.Mount{
		{Source: "/ws", Target: "/workspace", ReadOnly: true},
		{Source: "/init", Target: "/container-init", ReadOnly: true},
		{Source: "/cache", Target: "/container-cache"},
	}, spec.Mounts)
	assert.Equal(t, []string{"GREETING=hello", "HTTP_PROXY=http://elsewhere"}, spec.Env)
}

func TestTheGuestMayOverrideTheEntrypointAndWorkingDir(t *testing.T) {
	req := request("x")
	entrypoint, dir := "/bin/sh", "/workspace/sub"
	req.Entrypoint, req.WorkingDir = &entrypoint, &dir
	spec := containerSpec(req, containerMounts{}, containersDirect, "", nil)
	assert.Equal(t, []string{"/bin/sh"}, spec.Entrypoint)
	assert.Equal(t, "/workspace/sub", spec.WorkingDir)
	assert.Equal(t, doupcontainer.NetworkDirect, spec.Network)
}

func TestProxiedContainersCantEscapeTheirProxy(t *testing.T) {
	spec := containerSpec(request("true"), containerMounts{}, containersProxied, "/tmp/ca.pem", nil)
	assert.Contains(
		t,
		spec.Mounts,
		doupcontainer.Mount{Source: "/tmp/ca.pem", Target: doupproxy.CACertPath, ReadOnly: true},
	)

	// The proxy's env comes last, so it wins over the guest's.
	last := map[string]string{}
	for _, env := range spec.Env {
		name, value, _ := strings.Cut(env, "=")
		last[name] = value
	}
	for _, env := range doupproxy.ProxyEnv() {
		assert.Equal(t, env.Value, last[env.Name], env.Name)
	}
	assert.NotEqual(t, "http://elsewhere", last["HTTP_PROXY"])
}

func TestExitsKeepTheTailOfStderrForTheGuest(t *testing.T) {
	result := &doupcontainer.Result{
		ExitCode: 3,
		Stdout:   []byte("out"),
		Stderr:   []byte(strings.Repeat("x", maxErrorStderr) + "tail\n"),
	}
	outcome := runOutcome(request("false"), nil, &doupcontainer.ExitError{Image: "busybox", Result: result})
	require.True(t, outcome.IsErr)
	exit, ok := outcome.Err.Exited()
	require.True(t, ok)
	require.NotNil(t, exit.Code)
	assert.Equal(t, int64(3), *exit.Code)
	assert.Equal(t, "out", exit.Stdout)
	assert.Len(t, exit.Stderr, maxErrorStderr)
	assert.True(t, strings.HasSuffix(exit.Stderr, "tail"), exit.Stderr)
}

func TestOtherFailuresAreRuntimeErrors(t *testing.T) {
	outcome := runOutcome(request("true"), nil, errors.New("daemon unreachable"))
	message, ok := outcome.Err.Runtime()
	require.True(t, ok)
	assert.Contains(t, message, "daemon unreachable")
}

func TestSuccessesReturnTheirOutput(t *testing.T) {
	outcome := runOutcome(request("true"), &doupcontainer.Result{Stdout: []byte("out"), Stderr: []byte("err")}, nil)
	require.False(t, outcome.IsErr)
	assert.Equal(t, hostapi.RunOutput{Stdout: "out", Stderr: "err"}, outcome.Ok)
}

func TestRunsNeedACommandAndAnEngine(t *testing.T) {
	policy := &containerPolicy{plugin: "test"}
	outcome := policy.run(t.Context(), request())
	message, ok := outcome.Err.InvalidRequest()
	require.True(t, ok)
	assert.Contains(t, message, "command")

	outcome = policy.run(t.Context(), request("true"))
	message, ok = outcome.Err.Runtime()
	require.True(t, ok)
	assert.Contains(t, message, "no container engine")
}

func TestTailKeepsTheEndOnARuneBoundary(t *testing.T) {
	assert.Equal(t, "hello", tail("hello", 10))
	assert.Equal(t, "llo", tail("hello", 3))
	assert.Empty(t, tail("aé", 1))
}
