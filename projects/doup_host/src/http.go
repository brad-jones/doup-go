package src

import (
	"errors"
	"fmt"
	"net/http"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// errHTTPNotPermitted is what a guest's request gets when its session may make none. wazy hands a transport's error
// to a WASI 0.3 guest as `internal-error` (& to a WASI 0.2 one as `connection-refused`), not `HTTP-request-denied`.
var errHTTPNotPermitted = errors.New("doup: HTTP requests are not permitted here")

// httpMode is how a session's guest's outbound wasi:http requests are sent.
type httpMode int

const (
	// httpDenied rejects every request, the zero value.
	httpDenied httpMode = iota

	// httpProxied sends requests through doup's proxy: its rules decide where they may go, it swaps the placeholders
	// of secrets for the real values & answers from the shared response cache.
	httpProxied

	// httpDirect sends requests straight to their destination: no rules, no secret swapping, no cache. Only for when
	// the bot config has disabled the proxy.
	httpDirect
)

// httpPolicy is how a session's guest's requests are sent, session is set when proxied.
type httpPolicy struct {
	mode    httpMode
	session *doupproxy.Session
}

// directTransport sends the requests of every httpDirect session, sharing their connections.
var directTransport = func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Straight out, the environment's proxy is none of the plugin's business.
	transport.Proxy = nil
	return transport
}()

// guestTransport sends a session's guest's requests, as its policy says once the gate is open.
type guestTransport struct {
	gate   *gate
	policy httpPolicy
}

// configuringKey marks the context of a guest's `configure`: what it starts there (eg: a request it doesn't await,
// which wazy sends on a goroutine of its own) is refused, even once the gate's open.
type configuringKey struct{}

func (t *guestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.gate.open() || req.Context().Value(configuringKey{}) != nil {
		closeBody(req)
		return nil, errNotGranted
	}
	switch t.policy.mode {
	case httpDirect:
		return directTransport.RoundTrip(req)
	case httpProxied:
		return t.proxied(req)
	default:
		closeBody(req)
		return nil, errHTTPNotPermitted
	}
}

func (t *guestTransport) proxied(req *http.Request) (*http.Response, error) {
	target, ok := doupproxy.TargetFromURL(req.URL)
	if !ok {
		closeBody(req)
		return nil, fmt.Errorf("doup: not an http(s) URL: %s", req.URL.Redacted())
	}
	resp, err := t.policy.session.Send(target, req, doupproxy.DefaultTimeouts())
	var sendErr *doupproxy.SendError
	if errors.As(err, &sendErr) && sendErr.Denied {
		// The guest gets the proxy's explanation, as it would through the sidecar.
		resp = sendErr.Response()
		resp.Request = req
		return resp, nil
	}
	return resp, err
}

// guestClient is the http.Client a session's guest's requests are sent with. A wasi:http request is exactly one
// request, so redirects are the guest's to follow.
func guestClient(gate *gate, policy httpPolicy) *http.Client {
	return &http.Client{
		Transport:     &guestTransport{gate: gate, policy: policy},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// closeBody closes a request's body, as a RoundTripper must even when it fails.
func closeBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}
