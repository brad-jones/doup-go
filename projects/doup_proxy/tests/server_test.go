package tests

import (
	"crypto/tls"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlainHTTPGetsItsSecretsInjectedAndScrubbed(t *testing.T) {
	upstream := startEcho(t, false)
	p := startProxy(t, spec([]string{host}, nil, false), nil, nil)
	url := "http://" + upstream.authority() + "/echo"

	resp := get(t, p.client(t), url, bearer(placeholder)...)
	require.Equal(t, http.StatusOK, resp.status, resp.body)
	assert.Equal(t, "auth=Bearer "+secretValue+";host="+upstream.authority(), resp.body)
	// The echoed secret is swapped back before the plugin sees it.
	assert.Equal(t, "Bearer "+placeholder, resp.header.Get("X-Echo"))

	entries := p.logs.all()
	require.Len(t, entries, 1)
	assert.Equal(t, doupproxy.DecisionAllowed, entries[0].Decision)
	assert.Equal(t, []string{"token"}, entries[0].SecretsUsed)
	assert.Equal(t, url, entries[0].URL)
	assert.Equal(t, http.StatusOK, *entries[0].Status)
	assert.Equal(t, doupproxy.CacheBypass, entries[0].Cache)
}

func TestSecretsAreNeverSentToOtherHosts(t *testing.T) {
	upstream := startEcho(t, false)
	p := startProxy(t, spec([]string{"127.0.0.1"}, nil, false), nil, nil)
	url := "http://127.0.0.1:" + upstream.port() + "/echo"

	resp := get(t, p.client(t), url, bearer(placeholder)...)
	assert.Equal(t, http.StatusForbidden, resp.status)
	assert.Equal(t, "secret token may not be sent to 127.0.0.1:"+upstream.port(), resp.header.Get("X-Doup-Reason"))
	assert.Equal(t, int32(0), upstream.hits.Load())

	// Without the placeholder it's fine.
	resp = get(t, p.client(t), url, bearer("other")...)
	assert.Equal(t, http.StatusOK, resp.status)
	assert.Equal(t, "auth=Bearer other;host=127.0.0.1:"+upstream.port(), resp.body)
}

func TestNonPublicAndDeniedDestinationsAreRefused(t *testing.T) {
	upstream := startEcho(t, false)
	url := "http://" + upstream.authority() + "/"

	// Loopback isn't public, so an open allow list doesn't let a plugin reach it. (The hosts of a secret could.)
	open := spec(nil, nil, false)
	open.Secrets = nil
	resp := get(t, startProxy(t, open, nil, nil).client(t), url)
	assert.Equal(t, http.StatusForbidden, resp.status)
	assert.Contains(t, resp.header.Get("X-Doup-Reason"), "not a public address")
	assert.Equal(t, "doup proxy: "+resp.header.Get("X-Doup-Reason")+"\n", resp.body)

	denied := startProxy(t, spec([]string{host}, []string{host}, false), nil, nil)
	resp = get(t, denied.client(t), url)
	assert.Equal(t, http.StatusForbidden, resp.status)

	// A CONNECT is refused before any TLS, & logged.
	_, err := denied.client(t).Get("https://" + upstream.authority() + "/")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Forbidden")
	var connects int
	for _, entry := range denied.logs.all() {
		if entry.Method == http.MethodConnect && entry.Decision == doupproxy.DecisionDenied {
			connects++
		}
	}
	assert.Equal(t, 1, connects)
	assert.Equal(t, int32(0), upstream.hits.Load())
}

func TestTheBotsAllowListLimitsWhatAPluginsAllowListPermits(t *testing.T) {
	upstream := startEcho(t, false)
	url := "http://" + upstream.authority() + "/"

	limited := spec([]string{host}, nil, false)
	limited.BotAllow = []string{"other.example"}
	resp := get(t, startProxy(t, limited, nil, nil).client(t), url)
	assert.Equal(t, http.StatusForbidden, resp.status)
	assert.Contains(t, resp.header.Get("X-Doup-Reason"), "bot's allow list")
	assert.Equal(t, int32(0), upstream.hits.Load())

	allowed := spec([]string{host}, nil, false)
	allowed.BotAllow = []string{host}
	resp = get(t, startProxy(t, allowed, nil, nil).client(t), url)
	assert.Equal(t, http.StatusOK, resp.status)
	assert.Equal(t, int32(1), upstream.hits.Load())
}

func TestHTTPSIsIntercepted(t *testing.T) {
	upstream := startEcho(t, true)
	p := startProxy(t, spec([]string{host}, nil, false), upstream.roots(), nil)
	url := "https://" + upstream.authority() + "/echo"

	resp := get(t, p.client(t), url, bearer(placeholder)...)
	require.Equal(t, http.StatusOK, resp.status, resp.body)
	assert.Equal(t, "auth=Bearer "+secretValue+";host="+upstream.authority(), resp.body)
	assert.Equal(t, "Bearer "+placeholder, resp.header.Get("X-Echo"))
	assert.Equal(t, url, p.logs.all()[0].URL)

	// A request within the tunnel can't claim to be for another host.
	resp = getAs(t, p.client(t), url, "evil.com")
	assert.Equal(t, http.StatusMisdirectedRequest, resp.status)
	assert.Equal(t, "evil.com is not example.com", resp.header.Get("X-Doup-Reason"))
}

func TestHTTP2ClientsMultiplexTheirRequestsOnOneTunnel(t *testing.T) {
	upstream := startEcho(t, true)
	p := startProxy(t, spec([]string{host}, nil, false), upstream.roots(), nil)
	client := p.client(t)
	url := "https://" + upstream.authority() + "/echo"

	// The first request opens the tunnel, the rest share it.
	first := get(t, client, url, bearer(placeholder)...)
	require.Equal(t, http.StatusOK, first.status, first.body)
	assert.Equal(t, 2, first.proto, "the client speaks HTTP/2 to the proxy")
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			resp := get(t, client, url, bearer(placeholder)...)
			assert.Equal(t, http.StatusOK, resp.status)
			assert.Equal(t, "auth=Bearer "+secretValue+";host="+upstream.authority(), resp.body)
			assert.Equal(t, 2, resp.proto)
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), p.tunnels.Load())

	// `:authority` is checked like Host.
	resp := getAs(t, client, url, "evil.com:"+upstream.port())
	assert.Equal(t, http.StatusMisdirectedRequest, resp.status)
}

func TestConnectionsToTheUpstreamAreReused(t *testing.T) {
	// HTTP/1: one request at a time, each on the connection the last one finished with.
	plain := startEcho(t, false)
	p := startProxy(t, spec([]string{host}, nil, false), nil, nil)
	for range 3 {
		assert.Equal(t, http.StatusOK, get(t, p.client(t), "http://"+plain.authority()+"/echo").status)
		// The connection goes back to the pool once the proxy has read the response.
		time.Sleep(20 * time.Millisecond)
	}
	assert.Equal(t, int32(3), plain.hits.Load())
	assert.Equal(t, int32(1), plain.connections.Load())

	// HTTP/2: requests made at once share one connection.
	tls := startEcho(t, true)
	p = startProxy(t, spec([]string{host}, nil, false), tls.roots(), nil)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			resp := get(t, p.client(t), "https://"+tls.authority()+"/echo")
			assert.Equal(t, http.StatusOK, resp.status)
			assert.Equal(t, "HTTP/2.0", resp.header.Get("X-Proto"))
		})
	}
	wg.Wait()
	assert.Equal(t, int32(5), tls.hits.Load())
	assert.Equal(t, int32(1), tls.connections.Load())
}

func TestResponsesAreCached(t *testing.T) {
	upstream := startEcho(t, false)
	dir := t.TempDir()
	cache, err := doupproxy.OpenResponseCache(dir, doupproxy.DefaultCacheOptions())
	require.NoError(t, err)
	p := startProxy(t, spec([]string{host}, nil, true), nil, cache)
	url := "http://" + upstream.authority() + "/cached"

	first := get(t, p.client(t), url, bearer(placeholder)...)
	second := get(t, p.client(t), url, bearer(placeholder)...)
	require.Equal(t, http.StatusOK, second.status)
	assert.Equal(t, first.body, second.body)
	assert.Equal(t, "Bearer "+placeholder, second.header.Get("X-Echo"))
	assert.NotEmpty(t, second.header.Get("Age"))
	assert.Equal(t, int32(1), upstream.hits.Load())
	var statuses []doupproxy.CacheStatus
	for _, entry := range p.logs.all() {
		statuses = append(statuses, entry.Cache)
	}
	assert.Equal(t, []doupproxy.CacheStatus{doupproxy.CacheMiss, doupproxy.CacheHit}, statuses)

	// The cache only ever holds placeholders.
	entries, err := os.ReadDir(filepath.Join(dir, "entries"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	for _, entry := range entries {
		text, err := os.ReadFile(filepath.Join(dir, "entries", entry.Name()))
		require.NoError(t, err)
		assert.NotContains(t, string(text), secretValue)
	}
}

func TestStaleResponsesAreRevalidated(t *testing.T) {
	upstream := startEcho(t, false)
	cache, err := doupproxy.OpenResponseCache(t.TempDir(), doupproxy.DefaultCacheOptions())
	require.NoError(t, err)
	p := startProxy(t, spec([]string{host}, nil, true), nil, cache)
	url := "http://" + upstream.authority() + "/etag"

	first := get(t, p.client(t), url)
	second := get(t, p.client(t), url)
	assert.Equal(t, http.StatusOK, second.status)
	assert.Equal(t, first.body, second.body)
	assert.Equal(t, int32(2), upstream.hits.Load())
	assert.Equal(t, doupproxy.CacheRevalidated, p.logs.all()[1].Cache)

	// A plugin's own conditional request is revalidated with the cache's validators & answered with the full response,
	// which RFC 9111 allows (it may, but needn't, answer with a 304).
	third := get(t, p.client(t), url, "If-None-Match", `"v1"`)
	assert.Equal(t, http.StatusOK, third.status)
	assert.Equal(t, first.body, third.body)
}

func TestARevalidationTheCacheCantUseIsRetriedAsThePluginAsked(t *testing.T) {
	upstream := startEcho(t, false)
	cache, err := doupproxy.OpenResponseCache(t.TempDir(), doupproxy.DefaultCacheOptions())
	require.NoError(t, err)
	p := startProxy(t, spec([]string{host}, nil, true), nil, cache)
	url := "http://" + upstream.authority() + "/revalidate"

	first := get(t, p.client(t), url)
	second := get(t, p.client(t), url)
	assert.Equal(t, http.StatusOK, first.status)
	assert.Equal(t, http.StatusOK, second.status)
	assert.Equal(t, first.body, second.body)
	// The first, then the revalidation & the retry of the second.
	assert.Equal(t, int32(3), upstream.hits.Load())
}

func TestRequestsThatArentForAProxyAreRefused(t *testing.T) {
	p := startProxy(t, spec(nil, nil, false), nil, nil)
	resp := get(t, http.DefaultClient, p.url.String()+"/")
	assert.Equal(t, http.StatusBadRequest, resp.status)
	assert.Equal(t, "expected a request in absolute-form, ie: through HTTP_PROXY", resp.header.Get("X-Doup-Reason"))
}

func TestRefusedHeadRequestsKeepAnHTTP1TunnelUsable(t *testing.T) {
	upstream := startEcho(t, true)
	p := startProxy(t, spec([]string{host}, nil, false), upstream.roots(), nil)
	client := &http.Client{Transport: &http.Transport{
		Proxy:           http.ProxyURL(p.url),
		TLSClientConfig: &tls.Config{RootCAs: p.ca, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12},
	}}
	t.Cleanup(client.CloseIdleConnections)
	url := "https://" + upstream.authority() + "/echo"

	req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, url, nil)
	require.NoError(t, err)
	req.Host = "evil.com"
	resp, err := client.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusMisdirectedRequest, resp.StatusCode)

	// The refusal had no body, so the next response on the tunnel is read as it should be.
	next := get(t, client, url)
	assert.Equal(t, http.StatusOK, next.status, next.body)
	assert.Equal(t, 1, next.proto)
	assert.Equal(t, int32(1), p.tunnels.Load())
}
