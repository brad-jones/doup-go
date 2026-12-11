package tests

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dockerSkipped = "set DOUP_TEST_PROXY_IMAGE to a doup_proxy image to run, `task test:integration` builds one & sets it"

// containerHost is how the proxy's container reaches the host, where the test's upstreams run.
const containerHost = "host.docker.internal"

// startHostEcho is an echo upstream on every interface, so the proxy's container can reach it.
func startHostEcho(t *testing.T, tls bool) *echo {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	e := &echo{}
	e.server = httptest.NewUnstartedServer(http.HandlerFunc(e.handle))
	_ = e.server.Listener.Close()
	e.server.Listener = listener
	// The proxy refusing the test server's certificate is expected.
	e.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	if tls {
		e.server.StartTLS()
	} else {
		e.server.Start()
	}
	t.Cleanup(e.server.Close)
	return e
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	require.NoError(t, err, "docker %s: %s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

func TestTheImageRunsTheSidecar(t *testing.T) {
	image := os.Getenv("DOUP_TEST_PROXY_IMAGE")
	if image == "" {
		if os.Getenv("CI") != "" {
			t.Fatal(dockerSkipped)
		}
		t.Skip(dockerSkipped)
	}
	plain := startHostEcho(t, false)
	secure := startHostEcho(t, true)
	cacheDir := t.TempDir()

	// Run as the host does: attached, its config on stdin, locked down & as the cache dir's owner.
	name := fmt.Sprintf("doup-proxy-test-%d", time.Now().UnixNano())
	args := []string{
		"run", "--rm", "-i", "--name", name, "--publish", "127.0.0.1::3128",
		"--add-host", containerHost + ":host-gateway",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only",
		"--volume", cacheDir + ":" + doupproxy.CacheDir,
	}
	if uid, gid := os.Getuid(), os.Getgid(); uid >= 0 {
		args = append(args, "--user", strconv.Itoa(uid)+":"+strconv.Itoa(gid))
	}
	cmd := exec.Command("docker", append(args, image)...)
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Start())
	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = stdin.Close()
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = exec.Command("docker", "rm", "--force", name).Run()
		}
	})

	events := make(chan doupproxy.ProxyEvent, 100)
	go func() {
		lines := bufio.NewScanner(stdout)
		lines.Buffer(nil, 1024*1024)
		for lines.Scan() {
			var event doupproxy.ProxyEvent
			if json.Unmarshal(lines.Bytes(), &event) == nil {
				events <- event
			}
		}
		close(events)
	}()
	next := func() doupproxy.ProxyEvent {
		t.Helper()
		select {
		case event, ok := <-events:
			require.True(t, ok, "the proxy stopped: %s", stderr.String())
			return event
		case <-time.After(30 * time.Second):
			t.Fatalf("timed out waiting for an event: %s", stderr.String())
			return doupproxy.ProxyEvent{}
		}
	}

	config := map[string]any{
		"listen_address": "0.0.0.0",
		"session": doupproxy.SessionSpec{
			ID: "docker",
			// The host is on a private network, so it must be allowed explicitly.
			BotAllow: []string{containerHost},
			Cache:    true,
			Secrets: []doupproxy.SessionSecret{{
				Name: "token", Placeholder: placeholder, Hosts: []string{containerHost},
				Source: doupproxy.SecretSource{Value: secretValue},
			}},
		},
		"cache": doupproxy.DefaultCacheOptions(),
	}
	line, err := json.Marshal(config)
	require.NoError(t, err)
	_, err = stdin.Write(append(line, '\n'))
	require.NoError(t, err)

	ready := next()
	require.NotNil(t, ready.Ready, "expected the ready event, got %+v", ready)
	ca := x509.NewCertPool()
	require.True(t, ca.AppendCertsFromPEM([]byte(ready.Ready.CACertPEM)))
	published := docker(t, "port", name, "3128/tcp")
	proxyURL := must(url.Parse("http://" + strings.Split(published, "\n")[0]))
	client := &http.Client{Transport: &http.Transport{
		Proxy:           http.ProxyURL(proxyURL),
		TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12},
	}, Timeout: 30 * time.Second}

	// Secrets are injected, scrubbed from what comes back & responses cached in the bind mounted cache dir.
	target := "http://" + containerHost + ":" + plain.port() + "/cached"
	for _, cache := range []doupproxy.CacheStatus{doupproxy.CacheMiss, doupproxy.CacheHit} {
		resp := get(t, client, target, bearer(placeholder)...)
		require.Equal(t, http.StatusOK, resp.status, resp.body)
		assert.Equal(t, "auth=Bearer "+secretValue+";host="+containerHost+":"+plain.port(), resp.body)
		assert.Equal(t, "Bearer "+placeholder, resp.header.Get("X-Echo"))
		log := next()
		require.NotNil(t, log.Log, "expected a log event, got %+v", log)
		assert.Equal(t, cache, log.Log.Cache)
		assert.Equal(t, []string{"token"}, log.Log.SecretsUsed)
	}
	assert.Equal(t, int32(1), plain.hits.Load())
	entries, err := os.ReadDir(filepath.Join(cacheDir, "entries"))
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	// Anything else on a private network is refused, eg: cloud metadata.
	resp := get(t, client, "http://169.254.169.254/latest/meta-data/")
	assert.Equal(t, http.StatusForbidden, resp.status)
	assert.Contains(t, resp.header.Get("X-Doup-Reason"), "is not in the bot's allow list")
	assert.Equal(t, doupproxy.DecisionDenied, next().Log.Decision)

	// HTTPS is intercepted with the proxy's CA, which a client trusts, & the upstream is verified with the image's
	// roots, which don't include the test server's.
	resp = get(t, client, "https://"+containerHost+":"+secure.port()+"/echo")
	assert.Equal(t, http.StatusBadGateway, resp.status)
	assert.Contains(t, resp.header.Get("X-Doup-Reason"), "certificate")
	assert.Equal(t, doupproxy.DecisionError, next().Log.Decision)
	assert.Equal(t, int32(0), secure.hits.Load())

	// It stops once its stdin is closed.
	require.NoError(t, stdin.Close())
	select {
	case <-exited:
		assert.NoError(t, exitErr, stderr.String())
	case <-time.After(10 * time.Second):
		t.Fatal("the proxy didn't stop once its stdin closed")
	}
}
