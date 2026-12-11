package src

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readEvents(t *testing.T, stdout string) ([]proxyReady, string) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var ready []proxyReady
	readProxyEvents(strings.NewReader(stdout), "test", logger, func(r proxyReady) { ready = append(ready, r) })
	return ready, logs.String()
}

func TestTheProxysCAIsReadOnceItsReady(t *testing.T) {
	ready, logs := readEvents(t, strings.Join([]string{
		"not json",
		`{"ready":{"version":"1","ca_cert_pem":"PEM"}}`,
		`{"log":{"session_id":"s","request_id":"r","method":"GET","url":"https://example.com/","decision":"allowed"}}`,
		`{"error":{"message":"later"}}`,
	}, "\n"))

	require.Len(t, ready, 1)
	require.NoError(t, ready[0].err)
	assert.Equal(t, "PEM", ready[0].caPEM)
	assert.Contains(t, logs, "proxy: not json")
	assert.Contains(t, logs, "https://example.com/")
	assert.Contains(t, logs, "the proxy failed: later")
}

func TestAProxyThatFailsToStartSaysWhy(t *testing.T) {
	ready, _ := readEvents(t, `{"error":{"message":"invalid config"}}`+"\n")
	require.Len(t, ready, 1)
	require.EqualError(t, ready[0].err, "invalid config")
}

func TestAProxyThatExitsIsNeverReady(t *testing.T) {
	ready, _ := readEvents(t, "")
	require.Len(t, ready, 1)
	require.EqualError(t, ready[0].err, "it exited before it was ready")
}

func TestTheProxysOutputIsReadToTheEnd(t *testing.T) {
	// Longer than the scanner takes, what follows must still be read so the proxy never blocks.
	stdout := strings.NewReader(strings.Repeat("x", 17*1024*1024) + "\nrest")
	var ready []proxyReady
	readProxyEvents(stdout, "test", slog.New(slog.NewTextHandler(io.Discard, nil)), func(r proxyReady) {
		ready = append(ready, r)
	})
	assert.Zero(t, stdout.Len())
	require.Len(t, ready, 1)
	require.Error(t, ready[0].err)
}
