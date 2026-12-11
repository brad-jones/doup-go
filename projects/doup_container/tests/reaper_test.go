package tests

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

// runHelper runs a helper, in a process of its own (see TestMain).
func runHelper(name string) error {
	switch name {
	case "crash":
		return crashingEngine()
	default:
		return fmt.Errorf("unknown helper %q", name)
	}
}

// crashingEngine creates a sandbox (a network & a container) with the reaper watching, prints its session & then
// waits to be killed, never cleaning up.
func crashingEngine() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	engine, err := doupcontainer.Connect(ctx, doupcontainer.Options{})
	if err != nil {
		return err
	}
	_, err = engine.NewSandbox(ctx, doupcontainer.SandboxSpec{
		Gateway:      doupcontainer.Spec{Image: image, Command: []string{"sleep", "600"}},
		GatewayAlias: "gateway",
	})
	if err != nil {
		return err
	}
	if err := engine.WaitReaper(ctx); err != nil {
		return err
	}
	fmt.Println(engine.Session())
	select {}
}

func TestTheReaperRemovesWhatACrashedEngineLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs SIGKILL")
	}
	connect(t, noReaper) // skips without a daemon

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperEnv+"=crash")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	sessions := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		sessions <- strings.TrimSpace(line)
	}()
	var session string
	select {
	case session = <-sessions:
		require.NotEmpty(t, session, "the helper failed: %s", stderr.String())
	case <-time.After(5 * time.Minute):
		t.Fatalf("the helper didn't start: %s", stderr.String())
	}
	containers, networks := leftovers(t, session)
	require.Len(t, containers, 1)
	require.Len(t, networks, 1)

	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()
	assert.Eventually(t, func() bool {
		containers, networks := leftovers(t, session)
		return len(containers) == 0 && len(networks) == 0
	}, 2*time.Minute, time.Second, "the reaper didn't remove what the helper left")
}

func TestTheReaperIsStartedForAnEngine(t *testing.T) {
	engine := connect(t, doupcontainer.Options{})
	_, err := engine.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{Image: image, Command: []string{"true"}})
	require.NoError(t, err)
	require.NoError(t, engine.WaitReaper(timeout(t, 5*time.Minute)))
	reapers := docker(t, "ps", "-q", "--filter", "label="+doupcontainer.ReaperLabel+"="+engine.Session())
	assert.Len(t, reapers, 1)
}
