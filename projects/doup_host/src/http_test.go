package src

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

const placeholder = "doup_0123456789abcdef0123456789abcdef01234567"

// echo answers every request with its Authorization header, & redirects /redirect to /.
func echo(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	t.Cleanup(server.Close)
	return server
}

func proxied(t *testing.T, allow ...string) httpPolicy {
	session, err := doupproxy.NewSession(doupproxy.SessionSpec{
		ID:    "test",
		Allow: allow,
		Secrets: []doupproxy.SessionSecret{{
			Name:        "token",
			Placeholder: placeholder,
			Hosts:       []string{"127.0.0.1"},
			Source:      doupproxy.SecretSource{Value: "real"},
		}},
	}, doupproxy.SessionOptions{})
	require.NoError(t, err)
	return httpPolicy{mode: httpProxied, session: session}
}

func get(t *testing.T, policy httpPolicy, url string, granted bool) (*http.Response, string, error) {
	gate := &gate{}
	if granted {
		gate.grant()
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+placeholder)
	resp, err := guestClient(gate, policy).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(body), nil
}

func TestRequestsAreDeniedUntilGranted(t *testing.T) {
	server := echo(t)
	_, _, err := get(t, httpPolicy{mode: httpDirect}, server.URL, false)
	require.ErrorIs(t, err, errNotGranted)
}

func TestRequestsStartedInConfigureAreRefused(t *testing.T) {
	server := echo(t)
	gate := &gate{}
	gate.grant()
	ctx := context.WithValue(t.Context(), configuringKey{}, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	_, err = guestClient(gate, httpPolicy{mode: httpDirect}).Do(req)
	require.ErrorIs(t, err, errNotGranted)
}

func TestRequestsAreDeniedWithoutANetwork(t *testing.T) {
	server := echo(t)
	_, _, err := get(t, httpPolicy{}, server.URL, true)
	require.ErrorIs(t, err, errHTTPNotPermitted)
}

func TestDirectRequestsGetNoRulesAndNoSecrets(t *testing.T) {
	server := echo(t)
	// A loopback address, which the proxy would refuse.
	resp, body, err := get(t, httpPolicy{mode: httpDirect}, server.URL, true)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "Bearer "+placeholder, body)
}

func TestTheProxyExplainsWhatItDenies(t *testing.T) {
	// Not 127.0.0.1, which the secret's hosts make trusted.
	resp, body, err := get(t, proxied(t), "http://127.0.0.2:1/", true)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("X-Doup-Reason"), "not a public address")
	assert.Contains(t, body, "doup proxy: ")
}

func TestAllowedRequestsGetTheirSecrets(t *testing.T) {
	server := echo(t)
	resp, body, err := get(t, proxied(t, "127.0.0.1"), server.URL, true)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "Bearer real", body)
}

func TestRedirectsAreTheGuests(t *testing.T) {
	server := echo(t)
	resp, _, err := get(t, httpPolicy{mode: httpDirect}, server.URL+"/redirect", true)
	require.NoError(t, err)
	assert.Equal(t, http.StatusFound, resp.StatusCode)
}

func TestProxiedFailuresAreErrors(t *testing.T) {
	server := echo(t)
	url := server.URL
	server.Close()
	_, _, err := get(t, proxied(t, "127.0.0.1"), url, true)
	var sendErr *doupproxy.SendError
	require.ErrorAs(t, err, &sendErr)
	assert.False(t, sendErr.Denied)
}
