package tests

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

func TestRunCollectsStdoutAndStderrSeparately(t *testing.T) {
	engine := connect(t, noReaper)
	workspace := t.TempDir()
	var mu sync.Mutex
	var lines []string

	result, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image:      image,
		Command:    []string{"sh", "-c", `echo out; echo err >&2; echo "$GREETING from $(pwd)" | tee out.txt`},
		Env:        []string{"GREETING=hi", "GREETING=hello"},
		WorkingDir: "/workspace",
		User:       doupcontainer.OwnerOf(workspace),
		Mounts:     []doupcontainer.Mount{{Source: workspace, Target: "/workspace"}},
		Output: func(stream doupcontainer.Stream, line string) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, stream.String()+": "+line)
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 0, result.ExitCode)
	assert.Equal(t, "out\nhello from /workspace\n", string(result.Stdout))
	assert.Equal(t, "err\n", string(result.Stderr))
	assert.ElementsMatch(t, []string{"stdout: out", "stderr: err", "stdout: hello from /workspace"}, lines)

	// Written as the workspace's owner, not root.
	written := filepath.Join(workspace, "out.txt")
	content, err := os.ReadFile(written)
	require.NoError(t, err)
	assert.Equal(t, "hello from /workspace\n", string(content))
	assert.Equal(t, doupcontainer.OwnerOf(workspace), doupcontainer.OwnerOf(written))
}

func TestANonZeroExitIsAnExitError(t *testing.T) {
	engine := connect(t, noReaper)
	result, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image:   image,
		Command: []string{"sh", "-c", "echo partial; echo oops >&2; exit 3"},
	})
	var exit *doupcontainer.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.ExitCode)
	assert.Equal(t, "partial\n", string(exit.Stdout))
	assert.Equal(t, "oops\n", string(exit.Stderr))
	assert.Same(t, exit.Result, result)
	assert.Equal(t, "`sh -c echo partial; echo oops >&2; exit 3` in "+image+" exited with code 3", err.Error())
}

func TestEntrypointsAreOverridden(t *testing.T) {
	engine := connect(t, noReaper)
	result, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image:      image,
		Entrypoint: []string{"echo", "from the entrypoint"},
		Command:    []string{"& the command"},
	})
	require.NoError(t, err)
	assert.Equal(t, "from the entrypoint & the command\n", string(result.Stdout))
}

func TestMountsMayBeReadOnly(t *testing.T) {
	engine := connect(t, noReaper)
	readOnly, readWrite := t.TempDir(), t.TempDir()
	spec := func(script string) doupcontainer.Spec {
		return doupcontainer.Spec{
			Image:   image,
			Command: []string{"sh", "-c", script},
			User:    doupcontainer.OwnerOf(readWrite),
			Mounts: []doupcontainer.Mount{
				{Source: readOnly, Target: "/ro", ReadOnly: true},
				{Source: readWrite, Target: "/rw"},
			},
		}
	}

	_, err := engine.Run(timeout(t, 5*time.Minute), spec("touch /ro/new"))
	var exit *doupcontainer.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Contains(t, string(exit.Stderr), "Read-only file system")
	assert.NoFileExists(t, filepath.Join(readOnly, "new"))

	_, err = engine.Run(timeout(t, 5*time.Minute), spec("echo kept > /rw/new"))
	require.NoError(t, err)
	result, err := engine.Run(timeout(t, 5*time.Minute), spec("cat /rw/new"))
	require.NoError(t, err)
	assert.Equal(t, "kept\n", string(result.Stdout))
}

func TestContainersHaveNoNetworkUnlessDirect(t *testing.T) {
	engine := connect(t, noReaper)
	interfaces := func(network doupcontainer.Network) []string {
		t.Helper()
		result, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
			Image: image, Command: []string{"ls", "/sys/class/net"}, Network: network,
		})
		require.NoError(t, err)
		return strings.Fields(string(result.Stdout))
	}
	assert.Equal(t, []string{"lo"}, interfaces(doupcontainer.NetworkNone))
	assert.Contains(t, interfaces(doupcontainer.NetworkDirect), "eth0")
}

func TestHardenedContainersAreLockedDown(t *testing.T) {
	engine := connect(t, noReaper)
	result, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image:    image,
		Command:  []string{"sh", "-c", "grep -E '^(CapEff|NoNewPrivs)' /proc/self/status; touch /new || echo read-only"},
		Hardened: true,
	})
	require.NoError(t, err)
	assert.Regexp(t, `CapEff:\s+0000000000000000`, string(result.Stdout))
	assert.Regexp(t, `NoNewPrivs:\s+1`, string(result.Stdout))
	assert.Contains(t, string(result.Stdout), "read-only")
}

func TestACancelledRunIsKilledAndRemoved(t *testing.T) {
	engine := connect(t, noReaper)
	// Pulled first, so the deadline is only spent on the container.
	_, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{Image: image, Command: []string{"true"}})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	started := time.Now()
	_, err = engine.Run(ctx, doupcontainer.Spec{Image: image, Command: []string{"sleep", "300"}})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 30*time.Second)
	assertNothingLeft(t, engine.Session())
}

func TestAMissingImageIsAnImagePullError(t *testing.T) {
	engine := connect(t, noReaper)
	_, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image: "docker.io/library/busybox:doup-no-such-tag", Command: []string{"true"},
	})
	var pullErr *doupcontainer.ImagePullError
	require.ErrorAs(t, err, &pullErr)
	assert.Equal(t, "docker.io/library/busybox:doup-no-such-tag", pullErr.Image)
}

func TestAClosedEngineRunsNothing(t *testing.T) {
	engine := connect(t, noReaper)
	require.NoError(t, engine.Close(t.Context()))
	_, err := engine.Run(t.Context(), doupcontainer.Spec{Image: image})
	assert.ErrorIs(t, err, doupcontainer.ErrClosed)
}
