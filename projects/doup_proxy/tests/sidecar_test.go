package tests

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json/v2"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// freePort finds a port nothing is listening on, for a proxy that picks its own.
func freePort(t *testing.T) uint16 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	return uint16(listener.Addr().(*net.TCPAddr).Port)
}

type sidecar struct {
	stdin  *io.PipeWriter
	events chan []byte
	done   chan error
}

// runSidecar runs the sidecar with pipes for stdin & stdout, its events read as they're written like a real pipe's.
func runSidecar(t *testing.T, cacheDir string) *sidecar {
	t.Helper()
	stdinReader, stdin := io.Pipe()
	stdoutReader, stdout := io.Pipe()
	s := &sidecar{stdin: stdin, events: make(chan []byte, 100), done: make(chan error, 1)}
	go func() {
		lines := bufio.NewScanner(stdoutReader)
		lines.Buffer(nil, 1024*1024)
		for lines.Scan() {
			s.events <- append([]byte(nil), lines.Bytes()...)
		}
		close(s.events)
	}()
	go func() {
		err := doupproxy.RunSidecar(context.Background(), stdinReader, stdout, io.Discard,
			doupproxy.SidecarOptions{CacheDir: cacheDir})
		_ = stdout.Close()
		s.done <- err
	}()
	t.Cleanup(func() { _ = stdin.Close() })
	return s
}

func (s *sidecar) next(t *testing.T) doupproxy.ProxyEvent {
	t.Helper()
	select {
	case line, ok := <-s.events:
		require.True(t, ok, "expected another event")
		var event doupproxy.ProxyEvent
		require.NoError(t, json.Unmarshal(line, &event), string(line))
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
		return doupproxy.ProxyEvent{}
	}
}

func TestTheSidecarServesUntilStdinCloses(t *testing.T) {
	upstream := startEcho(t, false)
	port := freePort(t)
	cacheDir := t.TempDir()
	s := runSidecar(t, cacheDir)

	config := doupproxy.ProxyConfig{
		ListenAddress: netip.MustParseAddr("127.0.0.1"),
		Port:          port,
		Session: doupproxy.SessionSpec{
			ID:    "sidecar",
			Allow: []string{"127.0.0.1"},
			Cache: true,
			Secrets: []doupproxy.SessionSecret{{
				Name: "token", Placeholder: placeholder, Hosts: []string{"127.0.0.1"},
				Source: doupproxy.SecretSource{Value: secretValue},
			}},
		},
		Cache: &doupproxy.CacheOptions{MaxSize: 1 << 20, MaxEntrySize: 1 << 10},
	}
	line, err := json.Marshal(config)
	require.NoError(t, err)
	_, err = s.stdin.Write(append(line, '\n'))
	require.NoError(t, err)

	ready := s.next(t)
	require.NotNil(t, ready.Ready, "expected the ready event")
	assert.Equal(t, doupproxy.Version(), ready.Ready.Version)
	assert.True(t, x509.NewCertPool().AppendCertsFromPEM([]byte(ready.Ready.CACertPEM)))

	proxyURL := must(url.Parse("http://127.0.0.1:" + strconv.Itoa(int(port))))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	target := "http://127.0.0.1:" + upstream.port() + "/cached"
	for range 2 {
		resp := get(t, client, target, bearer(placeholder)...)
		assert.Equal(t, http.StatusOK, resp.status)
		assert.Equal(t, "auth=Bearer "+secretValue+";host=127.0.0.1:"+upstream.port(), resp.body)
		assert.Equal(t, "Bearer "+placeholder, resp.header.Get("X-Echo"))
	}
	for _, cache := range []doupproxy.CacheStatus{doupproxy.CacheMiss, doupproxy.CacheHit} {
		log := s.next(t)
		require.NotNil(t, log.Log, "expected a log event")
		assert.Equal(t, "sidecar", log.Log.SessionID)
		assert.Equal(t, target, log.Log.URL)
		assert.Equal(t, cache, log.Log.Cache)
		assert.Equal(t, []string{"token"}, log.Log.SecretsUsed)
	}
	entries, err := os.ReadDir(filepath.Join(cacheDir, "entries"))
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	require.NoError(t, s.stdin.Close())
	select {
	case err := <-s.done:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the sidecar didn't stop once stdin closed")
	}
}

func TestTheSidecarReportsWhyItCantStart(t *testing.T) {
	for config, message := range map[string]string{
		`{"listen_address":"127.0.0.1"`:                                "invalid config",
		`{"session":{"id":"s"}}`:                                       "invalid config: listen_address is required",
		`{"listen_address":"127.0.0.1","session":{"allow":["a b"]}}`:   "invalid network rule",
		`{"listen_address":"192.0.2.1","port":1,"session":{"id":"s"}}`: "listen tcp 192.0.2.1:1",
	} {
		t.Run(message, func(t *testing.T) {
			s := runSidecar(t, t.TempDir())
			_, err := s.stdin.Write([]byte(config + "\n"))
			require.NoError(t, err)
			event := s.next(t)
			require.NotNil(t, event.Error, "expected an error event")
			assert.Contains(t, event.Error.Message, message)
			assert.ErrorContains(t, <-s.done, message)
		})
	}
}
