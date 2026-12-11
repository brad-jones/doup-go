package tests

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
)

// gatewayScript reads a line from stdin & echoes it with the host's address on the default network, proves it can
// reach the host there, then serves /etc over HTTP on port 3128.
const gatewayScript = `
host=$(route -n | awk '$1 == "0.0.0.0" { print $2; exit }')
read greeting
echo "$greeting $host"
wget -q -T 5 -O- "http://$host:$HOST_PORT/egress" || echo "no egress"
echo
exec httpd -f -p 3128 -h /etc
`

// startHostServer serves "reached" on every interface of the host, returning its port.
func startHostServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("reached"))
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

func newSandbox(t *testing.T, engine *doupcontainer.Engine, hostPort string) *doupcontainer.Sandbox {
	t.Helper()
	sandbox, err := engine.NewSandbox(timeout(t, 5*time.Minute), doupcontainer.SandboxSpec{
		Gateway: doupcontainer.Spec{
			Image:    image,
			Command:  []string{"sh", "-c", gatewayScript},
			Env:      []string{"HOST_PORT=" + hostPort},
			User:     "65534:65534",
			Hardened: true,
		},
		GatewayAlias: "doup-gateway",
	})
	var tooOld *doupcontainer.EngineTooOldError
	if errors.As(err, &tooOld) {
		t.Skip(err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close(context.Background()) })
	return sandbox
}

func TestASandboxsJobsOnlyReachItsGateway(t *testing.T) {
	engine := connect(t, noReaper)
	hostPort := startHostServer(t)
	sandbox := newSandbox(t, engine, hostPort)
	require.True(t, sandbox.GatewayAddress().IsValid())

	// The gateway is configured through its stdin & answers on its stdout.
	_, err := io.WriteString(sandbox.Stdin(), "hello\n")
	require.NoError(t, err)
	stdout := bufio.NewReader(sandbox.Stdout())
	greeting, err := stdout.ReadString('\n')
	require.NoError(t, err)
	fields := strings.Fields(greeting)
	require.Len(t, fields, 2, greeting)
	assert.Equal(t, "hello", fields[0])
	host := fields[1]
	egress, err := stdout.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, "reached", strings.TrimSpace(egress), "the gateway can reach the network")
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	// The sandbox's network has no gateway of its own (it's isolated), so the host has no address on it. Without
	// isolation the host would be at .1 of the sandbox's subnet.
	sandboxHost := sandbox.GatewayAddress().As4()
	sandboxHost[3] = 1
	script := `
wget -q -T 5 -O- http://doup-gateway:3128/hostname >/dev/null && echo gateway-reached
wget -q -T 3 -O- "http://$HOST:$HOST_PORT/" || echo host-unreachable
wget -q -T 3 -O- "http://$SANDBOX_HOST:$HOST_PORT/" || echo sandbox-host-unreachable
route -n | awk '$1 == "0.0.0.0" { print "has a default route" }'
`
	result, err := sandbox.Run(timeout(t, 5*time.Minute), doupcontainer.Spec{
		Image:   image,
		Command: []string{"sh", "-c", script},
		Env: []string{
			"HOST=" + host,
			"HOST_PORT=" + hostPort,
			"SANDBOX_HOST=" + net.IP(sandboxHost[:]).String(),
		},
		Network: doupcontainer.NetworkDirect, // ignored in a sandbox
	})
	require.NoError(t, err, "%+v", result)
	assert.Equal(t, "gateway-reached\nhost-unreachable\nsandbox-host-unreachable\n", string(result.Stdout))

	require.NoError(t, sandbox.Close(t.Context()))
	select {
	case <-sandbox.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("the gateway didn't stop")
	}
	assertNothingLeft(t, engine.Session())
	_, err = sandbox.Run(t.Context(), doupcontainer.Spec{Image: image})
	assert.ErrorIs(t, err, doupcontainer.ErrClosed)
}

func TestClosingASandboxKillsItsJobs(t *testing.T) {
	engine := connect(t, noReaper)
	sandbox := newSandbox(t, engine, "1")
	// Nobody reads the gateway's stdout, closing mustn't hang on it.

	ran := make(chan error, 1)
	go func() {
		_, err := sandbox.Run(
			timeout(t, 5*time.Minute),
			doupcontainer.Spec{Image: image, Command: []string{"sleep", "300"}},
		)
		ran <- err
	}()
	require.Eventually(t, func() bool {
		containers, _ := leftovers(t, engine.Session())
		return len(containers) == 2
	}, time.Minute, 100*time.Millisecond, "the job didn't start")

	started := time.Now()
	require.NoError(t, sandbox.Close(t.Context()))
	assert.Less(t, time.Since(started), 30*time.Second)
	select {
	case err := <-ran:
		assert.Error(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("the job is still running")
	}
	assertNothingLeft(t, engine.Session())
}

func TestClosingAnEngineRemovesItsSandboxes(t *testing.T) {
	engine := connect(t, noReaper)
	newSandbox(t, engine, "1")
	containers, networks := leftovers(t, engine.Session())
	require.Len(t, containers, 1)
	require.Len(t, networks, 1)

	require.NoError(t, engine.Close(t.Context()))
	assertNothingLeft(t, engine.Session())
}

func TestASandboxNeedsAGatewayAlias(t *testing.T) {
	engine := connect(t, noReaper)
	_, err := engine.NewSandbox(t.Context(), doupcontainer.SandboxSpec{Gateway: doupcontainer.Spec{Image: image}})
	var invalid *doupcontainer.InvalidSpecError
	assert.ErrorAs(t, err, &invalid)
}
