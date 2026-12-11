package src

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type logs struct {
	mu      sync.Mutex
	entries []LogEntry
}

func (l *logs) sink(entry LogEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

func (l *logs) last() LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.entries[len(l.entries)-1]
}

func newTestSession(t *testing.T, spec SessionSpec, ips ...string) (*Session, *logs) {
	t.Helper()
	logged := &logs{}
	session, err := NewSession(spec, SessionOptions{Resolver: fixedResolver(ips...), Log: logged.sink})
	require.NoError(t, err)
	return session, logged
}

func tokenSecret() SessionSecret {
	return SessionSecret{
		Name: "token", Placeholder: testPlaceholder, Hosts: []string{"api.github.com"},
		Source: SecretSource{Value: "ghp_real"},
	}
}

func TestSessionsRejectInvalidSecretsAndRules(t *testing.T) {
	_, err := NewSession(SessionSpec{Secrets: []SessionSecret{{Name: "a", Placeholder: testPlaceholder}}},
		SessionOptions{})
	var noHosts *NoHostsError
	require.ErrorAs(t, err, &noHosts)
	assert.Equal(t, "a", noHosts.Name)

	for _, placeholder := range []string{"short", "doup_0123456789abcdef!"} {
		_, err = NewSession(SessionSpec{Secrets: []SessionSecret{{
			Name: "b", Placeholder: placeholder,
			Hosts: []string{"x.com"},
		}}}, SessionOptions{})
		var invalid *PlaceholderError
		require.ErrorAs(t, err, &invalid, placeholder)
	}

	_, err = NewSession(SessionSpec{Allow: []string{"not a rule"}}, SessionOptions{})
	var ruleErr *RuleError
	require.ErrorAs(t, err, &ruleErr)

	session, err := NewSession(SessionSpec{ID: "s", Secrets: []SessionSecret{tokenSecret()}}, SessionOptions{})
	require.NoError(t, err)
	assert.NotContains(t, session.String(), "ghp_real")
	assert.Contains(t, session.String(), "token")
}

func TestRequestsTheSessionRefusesAreLoggedAndNeverSent(t *testing.T) {
	session, logged := newTestSession(t, SessionSpec{
		ID: "s", Deny: []string{"evil.com"}, Secrets: []SessionSecret{tokenSecret()},
	}, "93.184.216.34")
	target := NewTarget(SchemeHTTPS, "api.github.com", 443)

	send := func(target Target, header ...string) *SendError {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target.URL("/a?b=c"), nil)
		req.Header = headers(header...)
		_, err := session.Send(target, req, DefaultTimeouts())
		var sendErr *SendError
		require.ErrorAs(t, err, &sendErr)
		return sendErr
	}

	err := send(target, "Upgrade", "websocket")
	assert.Equal(t, http.StatusNotImplemented, err.Status)
	assert.True(t, err.Denied)

	err = send(target, "Host", "a", "Host", "b")
	assert.Equal(t, http.StatusBadRequest, err.Status)

	err = send(NewTarget(SchemeHTTPS, "evil.com", 443))
	assert.Equal(t, http.StatusForbidden, err.Status)
	assert.Equal(t, `evil.com:443 (93.184.216.34) is denied by "evil.com"`, err.Reason)
	entry := logged.last()
	assert.Equal(t, DecisionDenied, entry.Decision)
	assert.Equal(t, "https://evil.com/a?b=c", entry.URL)
	assert.Equal(t, http.StatusForbidden, *entry.Status)
	assert.Equal(t, err.Reason, *entry.Reason)
	assert.Equal(t, "s", entry.SessionID)

	err = send(NewTarget(SchemeHTTPS, "other.com", 443), "Authorization", "Bearer "+testPlaceholder)
	assert.Equal(t, "secret token may not be sent to other.com:443", err.Reason)

	plain := NewTarget(SchemeHTTP, "api.github.com", 80)
	err = send(plain, "Authorization", "Bearer "+testPlaceholder)
	assert.Equal(t, "secrets are only sent to api.github.com over https", err.Reason)

	assert.Equal(t, http.StatusForbidden, err.Response().StatusCode)
	assert.Equal(t, err.Reason, err.Response().Header.Get("X-Doup-Reason"))
	for _, entry := range logged.entries {
		assert.NotContains(t, entry.URL+strings.Join(entry.SecretsUsed, ""), "ghp_real")
	}
}

func TestPrechecksAreLoggedAsConnects(t *testing.T) {
	session, logged := newTestSession(t, SessionSpec{ID: "s", Allow: []string{"example.com"}})
	assert.Empty(t, session.Precheck(NewTarget(SchemeHTTPS, "example.com", 443)))
	assert.Empty(t, logged.entries)
	reason := session.Precheck(NewTarget(SchemeHTTPS, "other.com", 8443))
	assert.Equal(t, "other.com:8443 is not in the allow list", reason)
	entry := logged.last()
	assert.Equal(t, http.MethodConnect, entry.Method)
	assert.Equal(t, "https://other.com:8443", entry.URL)
	assert.Equal(t, DecisionDenied, entry.Decision)
}

func TestErrorResponsesExplainThemselves(t *testing.T) {
	resp := ErrorResponse(http.StatusForbidden, "nope")
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "doup proxy: nope\n", string(body))
	assert.Equal(t, int64(len(body)), resp.ContentLength)
	assert.Equal(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, "nope", resp.Header.Get("X-Doup-Reason"))
	assert.Empty(t, ErrorResponse(http.StatusBadGateway, "a\nb").Header.Get("X-Doup-Reason"))
}

func TestHopByHopHeadersAreDropped(t *testing.T) {
	header := endToEnd(headers("Connection", "keep-alive, X-Custom", "X-Custom", "1", "Keep-Alive", "5",
		"Transfer-Encoding", "chunked", "Proxy-Authorization", "x", "Accept", "*/*"))
	assert.Equal(t, headers("Accept", "*/*"), header)
}

func TestTraceLogsAtDebugUnlessDenied(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	Trace(logger, "p", LogEntry{Method: "GET", URL: "https://a.com/", Decision: DecisionAllowed, Status: ptr(200)})
	Trace(logger, "p", LogEntry{Method: "GET", URL: "https://b.com/", Decision: DecisionDenied, Reason: ptr("no")})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], "level=DEBUG msg=request plugin=p")
	assert.Contains(t, lines[0], "status=200")
	assert.Contains(t, lines[1], `level=WARN msg="request denied"`)
	assert.Contains(t, lines[1], "reason=no")
}
