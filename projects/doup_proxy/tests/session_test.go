package tests

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSession(
	t *testing.T,
	spec doupproxy.SessionSpec,
	options doupproxy.SessionOptions,
) (*doupproxy.Session, *logs) {
	t.Helper()
	logged := &logs{}
	options.Resolver = loopback
	options.Log = logged.sink
	session, err := doupproxy.NewSession(spec, options)
	require.NoError(t, err)
	return session, logged
}

func upstream(t *testing.T, handler http.HandlerFunc) doupproxy.Target {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	return doupproxy.NewTarget(doupproxy.SchemeHTTP, host, uint16(must(net.LookupPort("tcp", port))))
}

func request(t *testing.T, target doupproxy.Target, header ...string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target.URL("/a"), nil)
	require.NoError(t, err)
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	return req
}

func waitForClient(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(5 * time.Second):
	}
}

func TestSlowResponsesTimeOut(t *testing.T) {
	session, logged := newSession(t, spec([]string{host}, nil, false), doupproxy.SessionOptions{})
	timeouts := doupproxy.Timeouts{Connect: time.Second, FirstByte: 50 * time.Millisecond, BetweenBytes: time.Second}

	slow := upstream(t, func(_ http.ResponseWriter, r *http.Request) { waitForClient(r) })
	_, err := session.Send(slow, request(t, slow), timeouts)
	var sendErr *doupproxy.SendError
	require.ErrorAs(t, err, &sendErr)
	assert.False(t, sendErr.Denied)
	assert.Equal(t, http.StatusBadGateway, sendErr.Status)
	assert.ErrorIs(t, err, doupproxy.ErrResponseTimeout)
	entry := logged.all()[0]
	assert.Equal(t, doupproxy.DecisionError, entry.Decision)
	assert.Nil(t, entry.Status)
	assert.Equal(t, "timed out waiting for the response", *entry.Reason)

	stalled := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("part"))
		w.(http.Flusher).Flush()
		waitForClient(r)
	})
	timeouts = doupproxy.Timeouts{Connect: time.Second, FirstByte: time.Second, BetweenBytes: 50 * time.Millisecond}
	resp, err := session.Send(stalled, request(t, stalled), timeouts)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	assert.Equal(t, "part", string(body))
	assert.ErrorIs(t, err, doupproxy.ErrBodyTimeout)
}

func TestSlowReadersAreNotTimedOut(t *testing.T) {
	session, _ := newSession(t, spec([]string{host}, nil, false), doupproxy.SessionOptions{})
	target := upstream(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("all of it")) })
	timeouts := doupproxy.Timeouts{Connect: time.Second, FirstByte: time.Second, BetweenBytes: 20 * time.Millisecond}
	resp, err := session.Send(target, request(t, target), timeouts)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	time.Sleep(100 * time.Millisecond)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "all of it", string(body))
}

func TestUnreachableUpstreamsFail(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	require.NoError(t, listener.Close())

	session, logged := newSession(t, spec([]string{host}, nil, false), doupproxy.SessionOptions{})
	target := doupproxy.NewTarget(doupproxy.SchemeHTTP, host, port)
	_, err = session.Send(target, request(t, target), doupproxy.DefaultTimeouts())
	var opErr *net.OpError
	require.ErrorAs(t, err, &opErr)
	assert.Equal(t, "dial", opErr.Op)
	assert.Equal(t, doupproxy.DecisionError, logged.all()[0].Decision)
}

// oidcEndpoints answers Azure AD's token endpoint, counting the exchanges.
type oidcEndpoints struct {
	exchanges atomic.Int32
}

func (o *oidcEndpoints) RoundTrip(req *http.Request) (*http.Response, error) {
	o.exchanges.Add(1)
	if req.URL.Host != "login.microsoftonline.com" {
		return nil, errors.New("unexpected request to " + req.URL.String())
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"access_token":"minted-token","expires_in":3600}`)),
		Request:    req,
	}, nil
}

type idTokens struct{}

func (idTokens) IDToken(context.Context, string) (string, error) {
	return "id-token", nil
}

func TestOIDCSecretsAreMintedOnFirstUseAndScrubbed(t *testing.T) {
	oidc := spec([]string{host}, nil, false)
	oidc.Secrets[0].Source = doupproxy.SecretSource{OIDC: &doupproxy.OIDCCredential{
		Azure: &doupproxy.OIDCAzure{TenantID: "t", ClientID: "c"},
	}}
	endpoints := &oidcEndpoints{}
	session, logged := newSession(t, oidc, doupproxy.SessionOptions{
		IDTokens: idTokens{},
		Client:   &http.Client{Transport: endpoints},
	})
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
	})

	for range 2 {
		resp, err := session.Send(target, request(t, target, bearer(placeholder)...), doupproxy.DefaultTimeouts())
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, "Bearer "+placeholder, resp.Header.Get("X-Echo"))
	}
	assert.Equal(t, int32(1), endpoints.exchanges.Load())
	assert.Equal(t, []string{"token"}, logged.all()[1].SecretsUsed)

	// Without anywhere to get an ID token from, the request fails without being sent.
	session, _ = newSession(t, oidc, doupproxy.SessionOptions{Client: &http.Client{Transport: endpoints}})
	_, err := session.Send(target, request(t, target, bearer(placeholder)...), doupproxy.DefaultTimeouts())
	assert.ErrorIs(t, err, doupproxy.ErrNoIDToken)
	assert.Contains(t, err.Error(), "could not resolve secret token: no OIDC ID token is available")
}
