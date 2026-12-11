package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

// image is what every test runs, small & with a shell, wget, httpd & friends.
const image = "docker.io/library/busybox:stable"

// helperEnv makes the test binary run a helper (see TestMain) rather than the tests.
const helperEnv = "DOUP_CONTAINER_TEST_HELPER"

func TestMain(m *testing.M) {
	if helper := os.Getenv(helperEnv); helper != "" {
		if err := runHelper(helper); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// connect is an Engine closed once the test is done, skipping the test without a docker daemon (outside CI).
func connect(t *testing.T, options doupcontainer.Options) *doupcontainer.Engine {
	t.Helper()
	engine, err := doupcontainer.Connect(t.Context(), options)
	var unreachable *doupcontainer.DaemonUnreachableError
	if errors.As(err, &unreachable) {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, engine.Close(context.Background()))
		assertNothingLeft(t, engine.Session())
	})
	return engine
}

// noReaper is the Options of most tests, which have no need for a reaper.
var noReaper = doupcontainer.Options{Reaper: doupcontainer.ReaperOptions{Disabled: true}}

// leftovers are the ids of the containers & networks of session.
func leftovers(t *testing.T, session string) (containers, networks []string) {
	t.Helper()
	filter := "label=" + doupcontainer.SessionLabel + "=" + session
	return docker(t, "ps", "-aq", "--no-trunc", "--filter", filter),
		docker(t, "network", "ls", "-q", "--no-trunc", "--filter", filter)
}

func assertNothingLeft(t *testing.T, session string) {
	t.Helper()
	containers, networks := leftovers(t, session)
	require.Empty(t, containers, "containers left behind")
	require.Empty(t, networks, "networks left behind")
}

// docker runs the docker CLI, returning the lines it printed.
func docker(t *testing.T, args ...string) []string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	require.NoError(t, err, "docker %s: %s", strings.Join(args, " "), out)
	return strings.Fields(string(out))
}

// timeout is a context for the test with a deadline, so a hung container fails the test rather than the run.
func timeout(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx
}
