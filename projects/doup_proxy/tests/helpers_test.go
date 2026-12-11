package tests

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/require"
)

const (
	placeholder = "doup_0123456789abcdef0123456789abcdef01234567"
	secretValue = "s3cr3t-value"
	// host is a name in the certificate of httptest's TLS servers, resolved to 127.0.0.1 by the proxy under test.
	host = "example.com"
)

// echo is an upstream that echoes the Authorization it got in a header & its body, & counts its requests & connections.
// Over TLS it speaks HTTP/2 when the client offers it.
type echo struct {
	server      *httptest.Server
	hits        atomic.Int32
	connections atomic.Int32
}

func (e *echo) handle(w http.ResponseWriter, r *http.Request) {
	e.hits.Add(1)
	auth := r.Header.Get("Authorization")
	w.Header().Set("X-Echo", auth)
	w.Header().Set("X-Proto", r.Proto)
	switch r.URL.Path {
	case "/cached":
		w.Header().Set("Cache-Control", "public, max-age=60")
	case "/revalidate":
		// Always stale, & a revalidation's 304 doesn't repeat Last-Modified, so the cached response can't be reused.
		if r.Header.Get("If-Modified-Since") != "" {
			for name := range w.Header() {
				w.Header().Del(name)
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Cache-Control", "public, no-cache")
		w.Header().Set("Last-Modified", "Mon, 01 Jan 2024 00:00:00 GMT")
	case "/etag":
		w.Header().Set("Cache-Control", "public, no-cache")
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	_, _ = fmt.Fprintf(w, "auth=%s;host=%s", auth, r.Host)
}

func startEcho(t *testing.T, tls bool) *echo {
	t.Helper()
	e := &echo{}
	e.server = httptest.NewUnstartedServer(http.HandlerFunc(e.handle))
	e.server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			e.connections.Add(1)
		}
	}
	if tls {
		e.server.EnableHTTP2 = true
		e.server.StartTLS()
	} else {
		e.server.Start()
	}
	t.Cleanup(e.server.Close)
	return e
}

func (e *echo) port() string {
	return must(url.Parse(e.server.URL)).Port()
}

// authority is `example.com:<port>`, which the proxy resolves to the echo server.
func (e *echo) authority() string {
	return host + ":" + e.port()
}

func (e *echo) roots() *x509.CertPool {
	roots := x509.NewCertPool()
	roots.AddCert(e.server.Certificate())
	return roots
}

type logs struct {
	mu      sync.Mutex
	entries []doupproxy.LogEntry
}

func (l *logs) sink(entry doupproxy.LogEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

func (l *logs) all() []doupproxy.LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]doupproxy.LogEntry(nil), l.entries...)
}

// proxy is the MITM server, serving one session, counting its connections (ie: tunnels).
type proxy struct {
	url     *url.URL
	ca      *x509.CertPool
	logs    *logs
	tunnels atomic.Int32
}

type countingListener struct {
	net.Listener
	accepted *atomic.Int32
}

func (l countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.accepted.Add(1)
	}
	return conn, err
}

// loopback resolves every host to 127.0.0.1.
func loopback(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

func startProxy(t *testing.T, spec doupproxy.SessionSpec, roots *x509.CertPool, cache *doupproxy.ResponseCache) *proxy {
	t.Helper()
	p := &proxy{logs: &logs{}}
	session, err := doupproxy.NewSession(spec, doupproxy.SessionOptions{
		Cache:    cache,
		Resolver: loopback,
		Upstream: doupproxy.NewUpstream(roots),
		Log:      p.logs.sink,
	})
	require.NoError(t, err)
	ca, err := doupproxy.NewCertAuthority()
	require.NoError(t, err)
	p.ca = x509.NewCertPool()
	require.True(t, p.ca.AppendCertsFromPEM([]byte(ca.CertPEM())))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	p.url = must(url.Parse("http://" + listener.Addr().String()))
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- doupproxy.NewServer(session, ca).Serve(ctx, countingListener{listener, &p.tunnels}) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-served)
	})
	return p
}

// client sends requests through the proxy, trusting its CA.
func (p *proxy) client(t *testing.T) *http.Client {
	t.Helper()
	transport := &http.Transport{
		Proxy:             http.ProxyURL(p.url),
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{RootCAs: p.ca, MinVersion: tls.VersionTLS12},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

type response struct {
	status int
	header http.Header
	body   string
	proto  int
}

func get(t *testing.T, client *http.Client, url string, header ...string) response {
	t.Helper()
	return getAs(t, client, url, "", header...)
}

// getAs sends a GET, with its Host header (or HTTP/2 `:authority`) as hostHeader when it isn't empty.
func getAs(t *testing.T, client *http.Client, url, hostHeader string, header ...string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	if hostHeader != "" {
		req.Host = hostHeader
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return response{status: resp.StatusCode, header: resp.Header, body: string(body), proto: resp.ProtoMajor}
}

// spec allows allow & denies deny, with the one secret, sent only to example.com.
func spec(allow, deny []string, cache bool) doupproxy.SessionSpec {
	return doupproxy.SessionSpec{
		ID:    "test",
		Allow: allow,
		Deny:  deny,
		Cache: cache,
		Secrets: []doupproxy.SessionSecret{{
			Name:        "token",
			Placeholder: placeholder,
			Hosts:       []string{host},
			Source:      doupproxy.SecretSource{Value: secretValue},
		}},
	}
}

func bearer(token string) []string {
	return []string{"Authorization", "Bearer " + token}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
