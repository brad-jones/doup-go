package src

import (
	"bufio"
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apiVersion strips the API version the client prefixes paths with.
var apiVersion = regexp.MustCompile(`^/v[0-9.]+`)

// fakeDaemon is an Engine talking to a fake Docker API, served by handle (given the path without its version). Pings
// are answered for it, & anything handle doesn't write is a 404.
func fakeDaemon(
	t *testing.T,
	options Options,
	handle func(w http.ResponseWriter, r *http.Request, path string),
) *Engine {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := apiVersion.ReplaceAllString(r.URL.Path, "")
		if path == "/_ping" {
			w.Header().Set("Api-Version", "1.57")
			_, _ = w.Write([]byte("OK"))
			return
		}
		handle(w, r, path)
	}))
	t.Cleanup(server.Close)
	cli, err := client.New(client.WithHost("tcp://" + server.Listener.Addr().String()))
	require.NoError(t, err)
	engine, err := newEngine(t.Context(), cli, options)
	require.NoError(t, err)
	t.Cleanup(func() {
		engine.cancel()
		engine.reaper.stop()
		_ = cli.Close()
	})
	return engine
}

func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"message":"not found"}`))
}

// syncBuffer is a bytes.Buffer safe to write from many goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestReaperFilterIsALabelQuery(t *testing.T) {
	filter := reaperFilter("abc123")
	require.True(t, strings.HasSuffix(filter, "\n"))
	query, err := url.ParseQuery(strings.TrimSuffix(filter, "\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{SessionLabel + "=abc123"}, query["label"])
}

func TestReaperHandshake(t *testing.T) {
	for name, answer := range map[string]string{"acked": "ACK\n", "refused": "NOPE\n", "hung up": ""} {
		t.Run(name, func(t *testing.T) {
			client, server := net.Pipe()
			defer func() { _ = client.Close() }()
			received := make(chan string, 1)
			go func() {
				defer func() { _ = server.Close() }()
				line, _ := bufio.NewReader(server).ReadString('\n')
				received <- line
				if answer != "" {
					_, _ = server.Write([]byte(answer))
				}
			}()
			err := reaperHandshake(t.Context(), client, "label=x\n")
			assert.Equal(t, "label=x\n", <-received)
			if answer == "ACK\n" {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestReaperSocket(t *testing.T) {
	assert.Equal(t, "/var/run/docker.sock", reaperSocket("unix:///Users/me/.docker/run/docker.sock", "Docker Desktop"))
	assert.Equal(t, "/run/user/1000/docker.sock", reaperSocket("unix:///run/user/1000/docker.sock", "Ubuntu 24.04"))
	assert.Equal(t, "/var/run/docker.sock", reaperSocket("tcp://remote:2375", "Ubuntu 24.04"))
}

func TestReaperAddress(t *testing.T) {
	local, err := reaperAddress("unix:///var/run/docker.sock")
	require.NoError(t, err)
	assert.Equal(t, address{bind: netip.MustParseAddr("127.0.0.1"), dial: "127.0.0.1"}, local)

	remote, err := reaperAddress("tcp://build-box:2376")
	require.NoError(t, err)
	assert.Equal(t, address{dial: "build-box"}, remote)

	_, err = reaperAddress("ssh://me@build-box")
	assert.Error(t, err)
}

func TestAReaperThatCantStartOnlyWarns(t *testing.T) {
	var logs syncBuffer
	engine := fakeDaemon(t, Options{Logger: slog.New(slog.NewTextHandler(&logs, nil))},
		func(w http.ResponseWriter, r *http.Request, path string) {
			switch {
			case strings.HasPrefix(path, "/images/"):
				_, _ = w.Write([]byte(`{}`))
			case path == "/info":
				_, _ = w.Write([]byte(`{"OperatingSystem":"Ubuntu"}`))
			case path == "/containers/create":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"no reapers here"}`))
			default:
				notFound(w)
			}
		})

	err := engine.WaitReaper(t.Context())
	require.ErrorContains(t, err, "no reapers here")
	assert.Contains(t, logs.String(), "level=WARN")
	assert.Contains(t, logs.String(), "no reapers here")
}

func TestADisabledReaperIsNeverStarted(t *testing.T) {
	engine := fakeDaemon(t, Options{Reaper: ReaperOptions{Disabled: true}},
		func(w http.ResponseWriter, _ *http.Request, path string) {
			t.Errorf("unexpected request for %s", path)
			notFound(w)
		})
	engine.startReaper()
	assert.NoError(t, engine.WaitReaper(context.Background()))
}
