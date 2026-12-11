package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LogSink is called with every request a session's plugin made, once its response's headers are known. It may be
// called concurrently.
type LogSink func(LogEntry)

// Trace logs entry with logger, at debug when it was allowed & warn otherwise.
func Trace(logger *slog.Logger, plugin string, entry LogEntry) {
	status := ""
	if entry.Status != nil {
		status = strconv.Itoa(*entry.Status)
	}
	reason := ""
	if entry.Reason != nil {
		reason = *entry.Reason
	}
	attrs := []any{
		slog.String("plugin", plugin),
		slog.String("method", entry.Method),
		slog.String("url", entry.URL),
		slog.String("status", status),
		slog.String("cache", string(entry.Cache)),
		slog.Float64("duration_ms", entry.DurationMS),
		slog.String("secrets_used", strings.Join(entry.SecretsUsed, ",")),
		slog.String("reason", reason),
	}
	switch entry.Decision {
	case DecisionAllowed:
		logger.Debug("request", attrs...)
	case DecisionDenied:
		logger.Warn("request denied", attrs...)
	default:
		logger.Warn("request failed", attrs...)
	}
}

// NoHostsError is a secret without hosts, which would never be sent anywhere.
type NoHostsError struct {
	Name string
}

func (e *NoHostsError) Error() string {
	return "secret " + e.Name + " has no hosts, it would never be sent anywhere"
}

// PlaceholderError is a secret whose placeholder is too short or holds characters it can't.
type PlaceholderError struct {
	Name string
}

func (e *PlaceholderError) Error() string {
	return "the placeholder of secret " + e.Name + " must be at least 16 of `A-Z a-z 0-9 _ -`"
}

// SendError is why Session.Send sent nothing on. Reason never holds a secret.
type SendError struct {
	// Denied is whether the request isn't allowed, rather than sending it failed.
	Denied bool
	// Status is what the plugin should get, 502 when sending the request failed.
	Status int
	Reason string
	// Err is why sending the request failed, eg: ErrConnectTimeout or a *net.OpError.
	Err error
}

func (e *SendError) Error() string {
	return e.Reason
}

func (e *SendError) Unwrap() error {
	return e.Err
}

// Response is what the plugin gets instead of a response, a text/plain explanation. Like ErrorResponse it has no
// Request, set it before writing it with http.Response.Write so a response to a HEAD is written without a body.
func (e *SendError) Response() *http.Response {
	return ErrorResponse(e.Status, e.Reason)
}

func denied(status int, reason string) *SendError {
	return &SendError{Denied: true, Status: status, Reason: reason}
}

func failed(reason string, err error) *SendError {
	return &SendError{Status: http.StatusBadGateway, Reason: reason, Err: err}
}

// ErrorResponse is a text/plain response from the proxy itself, with the reason in its body & `X-Doup-Reason`.
func ErrorResponse(status int, reason string) *http.Response {
	body := "doup proxy: " + reason + "\n"
	header := http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	if !strings.ContainsAny(reason, "\r\n") {
		header.Set("X-Doup-Reason", reason)
	}
	return &http.Response{
		Status:        strconv.Itoa(status) + " " + http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

// SessionOptions is what a Session needs besides its SessionSpec. Every field is optional.
type SessionOptions struct {
	// Cache is the shared response cache, nil turns it off.
	Cache *ResponseCache
	// Resolver defaults to CachingResolver(SystemResolver(), DNSCacheTTL).
	Resolver Resolver
	// Upstream defaults to NewUpstream(nil). Share one between sessions to share their connections.
	Upstream *Upstream
	// IDTokens is where ID tokens for OIDC secrets come from, nil when there's nowhere.
	IDTokens IDTokenSource
	// Client sends the proxy's own requests, eg: to exchange OIDC tokens. Defaults to DefaultFetchClient().
	Client *http.Client
	// Log defaults to Trace with slog.Default().
	Log LogSink
}

// Session is one plugin's view of the network: where it may go, its secrets & whether it may use the cache. Every
// request it makes goes through Send, whether it came from a WASM plugin or a container through the sidecar proxy.
// Safe for concurrent use.
type Session struct {
	id       string
	policy   *Policy
	secrets  []*secret
	cache    *ResponseCache
	resolver Resolver
	upstream *Upstream
	log      LogSink

	mu sync.Mutex
	// reals are the real values resolved so far, swapped for their placeholders in responses.
	reals []replacement
}

// NewSession fails with a *RuleError, *NoHostsError or *PlaceholderError when a rule or secret is invalid.
func NewSession(spec SessionSpec, options SessionOptions) (*Session, error) {
	if options.Client == nil {
		options.Client = DefaultFetchClient()
	}
	secrets := make([]*secret, 0, len(spec.Secrets))
	var trusted []Rule
	for _, s := range spec.Secrets {
		if len(s.Hosts) == 0 {
			return nil, &NoHostsError{Name: s.Name}
		}
		if !validPlaceholder(s.Placeholder) {
			return nil, &PlaceholderError{Name: s.Name}
		}
		hosts, err := ParseRules(s.Hosts)
		if err != nil {
			return nil, fmt.Errorf("invalid hosts for secret %s: %w", s.Name, err)
		}
		secret := &secret{name: s.Name, placeholder: s.Placeholder, hosts: hosts, value: s.Source.Value}
		if s.Source.OIDC != nil {
			secret.oidc = NewOIDCToken(*s.Source.OIDC, options.IDTokens, options.Client)
		}
		secrets = append(secrets, secret)
		trusted = append(trusted, hosts...)
	}
	policy, err := NewPolicy(spec.Allow, spec.Deny)
	if err != nil {
		return nil, fmt.Errorf("invalid network rule: %w", err)
	}
	if policy, err = policy.WithBotAllow(spec.BotAllow); err != nil {
		return nil, fmt.Errorf("invalid network rule: %w", err)
	}
	// The bot config gives a secret's hosts, so they may be reached even on a private network, eg: GitHub Enterprise.
	policy.Trusting(trusted...)

	session := &Session{
		id:       spec.ID,
		policy:   policy,
		secrets:  secrets,
		resolver: options.Resolver,
		upstream: options.Upstream,
		log:      options.Log,
	}
	if spec.Cache {
		session.cache = options.Cache
	}
	if session.resolver == nil {
		session.resolver = CachingResolver(SystemResolver(), DNSCacheTTL)
	}
	if session.upstream == nil {
		session.upstream = NewUpstream(nil)
	}
	if session.log == nil {
		session.log = func(entry LogEntry) { Trace(slog.Default(), "", entry) }
	}
	return session, nil
}

// ID identifies the session in logs.
func (s *Session) ID() string {
	return s.id
}

// String names the session & its secrets, never their values.
func (s *Session) String() string {
	names := make([]string, len(s.secrets))
	for i, secret := range s.secrets {
		names[i] = secret.name
	}
	return fmt.Sprintf("Session{ID: %q, Secrets: %q}", s.id, names)
}

// Precheck checks what can be checked before resolving target's host, see Policy.Precheck, returning why it's denied.
// A denial is logged, as a CONNECT.
func (s *Session) Precheck(target Target) string {
	reason := s.policy.Precheck(target.Host, target.Port)
	if reason == "" {
		return ""
	}
	entry := s.entry(http.MethodConnect, target.URL(""))
	entry.Decision = DecisionDenied
	entry.Status = ptr(http.StatusForbidden)
	entry.Reason = &reason
	s.log(entry)
	return reason
}

// Send sends req to target, if the session allows it, & logs it. Only the path & query of req's URL are used, so it
// may be in origin or absolute form. Placeholders in its headers are swapped for their secrets & secrets in the
// response's headers back for their placeholders. req's context bounds the whole exchange, body included.
//
// The error is a *SendError when the request is denied or there's no response, see SendError.Response.
func (s *Session) Send(target Target, req *http.Request, timeouts Timeouts) (*http.Response, error) {
	started := time.Now()
	path := req.URL.RequestURI()
	entry := s.entry(req.Method, target.URL(path))
	resp, err := s.forward(target, path, req, timeouts, &entry)
	entry.DurationMS = math.Round(float64(time.Since(started).Microseconds())) / 1000
	var sendErr *SendError
	switch {
	case err == nil:
		entry.Status = ptr(resp.StatusCode)
	case errors.As(err, &sendErr) && sendErr.Denied:
		entry.Decision = DecisionDenied
		entry.Status = ptr(sendErr.Status)
		entry.Reason = &sendErr.Reason
	default:
		entry.Decision = DecisionError
		entry.Reason = ptr(err.Error())
	}
	s.log(entry)
	return resp, err
}

func (s *Session) forward(target Target, path string, req *http.Request, timeouts Timeouts, entry *LogEntry) (
	*http.Response, error,
) {
	ctx := req.Context()
	if req.Header.Get("Upgrade") != "" {
		return nil, denied(http.StatusNotImplemented, "upgrading connections is not supported")
	}
	// Only one Host may reach the upstream & it must be the one the request was checked against.
	if len(req.Header.Values("Host")) > 1 {
		return nil, denied(http.StatusBadRequest, "more than one Host header")
	}

	dest, err := s.policy.Resolve(ctx, target.Host, target.Port, s.resolver)
	if err != nil {
		return nil, denied(http.StatusForbidden, err.Error())
	}

	header := endToEnd(req.Header)
	header.Del("Host")
	used := usedSecrets(header, s.secrets)
	if reason := checkHosts(used, dest); reason != "" {
		return nil, denied(http.StatusForbidden, reason)
	}
	// Over plain HTTP anyone on the way could read the secret, which only stays within a private network.
	if len(used) > 0 && target.Scheme == SchemeHTTP && !IsNonPublicIP(dest.IP) {
		return nil, denied(http.StatusForbidden, "secrets are only sent to "+target.Authority()+" over https")
	}
	entry.SecretsUsed = make([]string, len(used))
	replacements := make([]replacement, len(used))
	for i, secret := range used {
		entry.SecretsUsed[i] = secret.name
		value := secret.value
		if secret.oidc != nil {
			if value, err = secret.oidc.Get(ctx); err != nil {
				return nil, failed(fmt.Sprintf("could not resolve secret %s: %v", secret.name, err), err)
			}
		}
		s.remember(value, secret.placeholder)
		replacements[i] = replacement{from: secret.placeholder, to: value}
	}
	upstreamHeader := header.Clone()
	if err := injectSecrets(upstreamHeader, replacements); err != nil {
		return nil, failed(err.Error(), err)
	}

	// What the plugin asked for, for when a revalidation's answer can't be used, see below.
	pluginHeader := upstreamHeader.Clone()

	// The cache only ever sees the placeholders. Secrets may be in any header, so a request carrying one is treated as
	// authorized by the shared cache rules.
	var cacheReq *http.Request
	var stale *StaleResponse
	if s.cache != nil && req.Method == http.MethodGet {
		u, err := url.Parse(target.URL(path))
		if err != nil {
			return nil, failed("invalid URL: "+err.Error(), err)
		}
		cacheHeader := header.Clone()
		if len(used) > 0 && cacheHeader.Get("Authorization") == "" {
			cacheHeader.Set("Authorization", "doup-secret")
		}
		cacheReq = &http.Request{Method: http.MethodGet, URL: u, Header: cacheHeader}
		entry.Cache = CacheMiss
		fresh, found := s.cache.Lookup(cacheReq)
		if fresh != nil {
			entry.Cache = CacheHit
			return cachedResponse(fresh, req), nil
		}
		if found != nil {
			upstreamHeader.Del("If-None-Match")
			upstreamHeader.Del("If-Modified-Since")
			for name, values := range found.Conditional {
				upstreamHeader[name] = values
			}
			stale = found
		}
	}

	resp, err := s.send(ctx, target, dest.IP, req.Method, path, upstreamHeader, req.Body, req.ContentLength, timeouts)
	if err != nil {
		return nil, err
	}
	if stale != nil && resp.StatusCode == http.StatusNotModified {
		_ = resp.Body.Close()
		if cached := s.cache.Revalidated(stale, cacheReq, resp.StatusCode, resp.Header); cached != nil {
			entry.Cache = CacheRevalidated
			return cachedResponse(cached, req), nil
		}
		// The 304 answers the cache's validators, not the plugin's request, & the cached response is gone or can't be
		// used (the cache forgot it), so ask again as the plugin did. Only GETs are cached, so there's no body to resend.
		resp, err = s.send(ctx, target, dest.IP, req.Method, path, pluginHeader, http.NoBody, 0, timeouts)
		if err != nil {
			return nil, err
		}
	}

	if cacheReq != nil {
		if writer := s.cache.Store(cacheReq, resp.StatusCode, resp.Header); writer != nil {
			resp.Body = &teeBody{body: resp.Body, writer: writer, length: resp.ContentLength}
		}
	}
	return resp, nil
}

// send sends a request upstream, returning a response with only end to end headers & real secrets swapped back for
// their placeholders.
func (s *Session) send(
	ctx context.Context, target Target, ip netip.Addr, method, path string, header http.Header, body io.ReadCloser,
	contentLength int64, timeouts Timeouts,
) (*http.Response, error) {
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, target.URL(path), body)
	if err != nil {
		return nil, failed("invalid request: "+err.Error(), err)
	}
	req.Header = header
	req.Host = target.Authority()
	req.ContentLength = contentLength
	if body == http.NoBody {
		req.ContentLength = 0
	}
	resp, err := s.upstream.Send(req, ip, timeouts)
	if err != nil {
		return nil, failed(err.Error(), err)
	}
	resp.Header = endToEnd(resp.Header)
	s.mu.Lock()
	reals := s.reals
	s.mu.Unlock()
	scrubSecrets(resp.Header, reals)
	return resp, nil
}

func (s *Session) remember(real, placeholder string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, known := range s.reals {
		if known.from == real {
			return
		}
	}
	// Copied on write, so a response being scrubbed never sees it change.
	s.reals = append(s.reals[:len(s.reals):len(s.reals)], replacement{from: real, to: placeholder})
}

func (s *Session) entry(method, url string) LogEntry {
	return LogEntry{
		SessionID:   s.id,
		RequestID:   randomHex(8),
		Time:        rfc3339(time.Now()),
		Method:      method,
		URL:         url,
		Decision:    DecisionAllowed,
		Cache:       CacheBypass,
		SecretsUsed: []string{},
	}
}

var hopByHop = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authorization", "Proxy-Authenticate", "Te", "Trailer",
	"Transfer-Encoding", "Upgrade", "Expect",
}

// endToEnd is header without hop-by-hop headers, which are only meant for the connection they arrived on.
func endToEnd(header http.Header) http.Header {
	out := header.Clone()
	if out == nil {
		out = http.Header{}
	}
	for _, value := range header.Values("Connection") {
		for name := range strings.SplitSeq(value, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out.Del(name)
			}
		}
	}
	for _, name := range hopByHop {
		out.Del(name)
	}
	return out
}

func validPlaceholder(placeholder string) bool {
	if len(placeholder) < 16 {
		return false
	}
	for _, b := range []byte(placeholder) {
		if (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && (b < '0' || b > '9') && b != '_' && b != '-' {
			return false
		}
	}
	return true
}

func cachedResponse(cached *CachedResponse, req *http.Request) *http.Response {
	length := int64(-1)
	if info, err := cached.Body.Stat(); err == nil {
		length = info.Size()
	}
	return &http.Response{
		Status:        strconv.Itoa(cached.Status) + " " + http.StatusText(cached.Status),
		StatusCode:    cached.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        cached.Header,
		Body:          cached.Body,
		ContentLength: length,
		Request:       req,
	}
}

// teeBody passes a body through, writing it to the cache on the way. It's stored once it's been read to its end, or
// to its Content-Length (as a reader may stop there), & abandoned if it's closed before that or fails.
type teeBody struct {
	body   io.ReadCloser
	length int64
	mu     sync.Mutex
	writer *CacheWriter
	read   int64
}

func (b *teeBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.writer == nil {
		return n, err
	}
	_, _ = b.writer.Write(p[:n])
	b.read += int64(n)
	switch {
	case err == io.EOF || (err == nil && b.length >= 0 && b.read == b.length):
		b.writer.Finish()
		b.writer = nil
	case err != nil:
		b.writer.Abort()
		b.writer = nil
	}
	return n, err
}

func (b *teeBody) Close() error {
	b.mu.Lock()
	if b.writer != nil {
		b.writer.Abort()
		b.writer = nil
	}
	b.mu.Unlock()
	return b.body.Close()
}

func ptr[T any](value T) *T {
	return &value
}
