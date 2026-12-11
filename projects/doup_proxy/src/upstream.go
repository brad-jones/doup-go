package src

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	// Trusts Mozilla's roots when the system has none, eg: in the proxy's `FROM scratch` image.
	_ "golang.org/x/crypto/x509roots/fallback"
)

const (
	// upstreamIdleTimeout is how long a connection may sit idle before it's no longer reused. Servers close idle
	// connections too, usually after a minute or more.
	upstreamIdleTimeout = 30 * time.Second

	// upstreamMaxIdle is the most idle HTTP/1 connections kept per destination.
	upstreamMaxIdle = 32

	// upstreamDialTimeout bounds the TCP connect & the TLS handshake of every connection. net/http dials apart from the
	// request that asked for the connection, so a request's Timeouts.Connect expiring doesn't stop the dial, this does.
	upstreamDialTimeout = 30 * time.Second
)

var (
	// ErrConnectTimeout is returned when no connection could be made in Timeouts.Connect.
	ErrConnectTimeout = errors.New("timed out connecting")

	// ErrResponseTimeout is returned when the response's headers didn't arrive in Timeouts.FirstByte.
	ErrResponseTimeout = errors.New("timed out waiting for the response")

	// ErrBodyTimeout is returned by a response's body when nothing more arrived in Timeouts.BetweenBytes.
	ErrBodyTimeout = errors.New("timed out waiting for more of the response")
)

// Timeouts is how long each part of a request may take.
type Timeouts struct {
	// Connect is up to a usable connection: the TCP connect & the TLS handshake.
	Connect time.Duration
	// FirstByte is from then until the response's headers.
	FirstByte time.Duration
	// BetweenBytes is while waiting for each part of the response's body.
	BetweenBytes time.Duration
}

// DefaultTimeouts are 30s to connect, then 5 minutes for the headers & between each part of the body.
func DefaultTimeouts() Timeouts {
	return Timeouts{Connect: 30 * time.Second, FirstByte: 5 * time.Minute, BetweenBytes: 5 * time.Minute}
}

// Upstream sends requests on, connecting to exactly the IP address the policy allowed.
//
// Connections are kept & reused per destination: the IP address, scheme, host & port. Each IP address has an
// http.Transport of its own that only ever dials it, so a connection is never reused for a request the policy sent
// to another address. HTTP/2 is used where the server offers it, so requests made at once share one connection.
//
// Safe for concurrent use. The zero value is not usable, see NewUpstream.
type Upstream struct {
	tls        *tls.Config
	mu         sync.Mutex
	transports map[netip.Addr]*http.Transport
	dials      map[dialKey]*firstDial
}

// dialKey is where a connection goes.
type dialKey struct {
	ip     netip.Addr
	scheme string
	host   string
}

// firstDial has requests to a destination that may speak HTTP/2 wait for its first connection, so requests made at
// once share it rather than each dialing their own. Once one has been made they don't wait: HTTP/2 requests share the
// pooled connection & HTTP/1 ones dial in parallel.
type firstDial struct {
	lock chan struct{}
	done atomic.Bool
}

// NewUpstream trusts roots, or the system's roots (Mozilla's when it has none) when nil.
func NewUpstream(roots *x509.CertPool) *Upstream {
	return &Upstream{
		tls:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		transports: map[netip.Addr]*http.Transport{},
		dials:      map[dialKey]*firstDial{},
	}
}

// Send sends req to ip, on a connection that's reused when there's one. req.URL must be absolute, its scheme, host &
// port being where it's going, & req.Host its Host header. Its context bounds the whole exchange, body included.
//
// The response's body fails with ErrBodyTimeout once nothing arrives for timeouts.BetweenBytes, it must be closed.
func (u *Upstream) Send(req *http.Request, ip netip.Addr, timeouts Timeouts) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	connect := time.AfterFunc(nonZero(timeouts.Connect), func() { cancel(ErrConnectTimeout) })
	release, err := u.waitForFirstDial(ctx, dialKey{ip: ip, scheme: req.URL.Scheme, host: req.URL.Host})
	if err != nil {
		connect.Stop()
		if cause := context.Cause(ctx); errors.Is(cause, ErrConnectTimeout) {
			err = cause
		}
		cancel(err)
		return nil, err
	}
	var firstByte *time.Timer
	var mu sync.Mutex
	trace := &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) {
			release(true)
			connect.Stop()
			mu.Lock()
			defer mu.Unlock()
			if firstByte == nil {
				firstByte = time.AfterFunc(nonZero(timeouts.FirstByte), func() { cancel(ErrResponseTimeout) })
			}
		},
	}
	resp, err := u.transport(ip).RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	release(false)
	connect.Stop()
	mu.Lock()
	if firstByte != nil {
		firstByte.Stop()
	}
	mu.Unlock()
	if err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, ErrConnectTimeout) || errors.Is(cause, ErrResponseTimeout) {
			err = cause
		}
		cancel(err)
		return nil, err
	}
	resp.Body = &idleBody{body: resp.Body, idle: nonZero(timeouts.BetweenBytes), ctx: ctx, cancel: cancel}
	return resp, nil
}

// waitForFirstDial waits for the first connection to key, when it may speak HTTP/2 & there's been none yet. The
// returned func must be called once the request has a connection (true) or failed to get one (false).
func (u *Upstream) waitForFirstDial(ctx context.Context, key dialKey) (func(connected bool), error) {
	if key.scheme != string(SchemeHTTPS) {
		return func(bool) {}, nil
	}
	u.mu.Lock()
	dial, ok := u.dials[key]
	if !ok {
		dial = &firstDial{lock: make(chan struct{}, 1)}
		u.dials[key] = dial
	}
	u.mu.Unlock()
	if dial.done.Load() {
		return func(bool) {}, nil
	}
	select {
	case dial.lock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if dial.done.Load() {
		<-dial.lock
		return func(bool) {}, nil
	}
	var once sync.Once
	return func(connected bool) {
		once.Do(func() {
			if connected {
				dial.done.Store(true)
			}
			<-dial.lock
		})
	}, nil
}

// CloseIdleConnections closes every connection that's not in use.
func (u *Upstream) CloseIdleConnections() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, transport := range u.transports {
		transport.CloseIdleConnections()
	}
}

func (u *Upstream) transport(ip netip.Addr) *http.Transport {
	u.mu.Lock()
	defer u.mu.Unlock()
	if transport, ok := u.transports[ip]; ok {
		return transport
	}
	dialer := &net.Dialer{Timeout: upstreamDialTimeout}
	transport := &http.Transport{
		// The policy already picked the address, so the host in addr is only used for its port.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		TLSClientConfig:     u.tls.Clone(),
		TLSHandshakeTimeout: upstreamDialTimeout,
		ForceAttemptHTTP2:   true,
		MaxIdleConnsPerHost: upstreamMaxIdle,
		IdleConnTimeout:     upstreamIdleTimeout,
		// Responses must reach the plugin as the server sent them.
		DisableCompression: true,
	}
	u.transports[ip] = transport
	return transport
}

// nonZero keeps a timer from firing at once, a zero timeout being the smallest one there is rather than none.
func nonZero(d time.Duration) time.Duration {
	return max(d, time.Nanosecond)
}

// idleBody fails once a Read waits for longer than idle. The timer only runs while a Read is waiting, so a slow
// reader is never penalised.
type idleBody struct {
	body   io.ReadCloser
	idle   time.Duration
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (b *idleBody) Read(p []byte) (int, error) {
	if b.timer == nil {
		b.timer = time.AfterFunc(b.idle, func() { b.cancel(ErrBodyTimeout) })
	} else {
		b.timer.Reset(b.idle)
	}
	n, err := b.body.Read(p)
	b.timer.Stop()
	if err != nil && err != io.EOF && errors.Is(context.Cause(b.ctx), ErrBodyTimeout) {
		err = fmt.Errorf("%w: %w", ErrBodyTimeout, err)
	}
	return n, err
}

func (b *idleBody) Close() error {
	if b.timer != nil {
		b.timer.Stop()
	}
	err := b.body.Close()
	b.cancel(context.Canceled)
	return err
}
