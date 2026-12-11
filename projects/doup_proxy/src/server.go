package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/elazarl/goproxy"
)

// Server is the proxy server that the containers a plugin runs talk to, through `HTTP(S)_PROXY`. Built on goproxy.
//
// Plain HTTP requests arrive in absolute-form. HTTPS is intercepted: every `CONNECT` is answered with a certificate
// minted by the proxy's CertAuthority, so the requests within (HTTP/1 or HTTP/2) can be checked & have secrets
// injected exactly like plain HTTP. Every request goes through the one Session the server was made with.
type Server struct {
	proxy *goproxy.ProxyHttpServer
}

// NewServer serves session's requests, intercepting HTTPS with ca.
func NewServer(session *Session, ca *CertAuthority) *Server {
	proxy := goproxy.NewProxyHttpServer()
	proxy.AllowHTTP2 = true
	proxy.CertStore = ca.leaves
	// Requests are logged by the session, goproxy would only add noise about clients going away.
	proxy.Logger = log.New(io.Discard, "", 0)
	proxy.NonproxyHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeResponse(w, ErrorResponse(http.StatusBadRequest,
			"expected a request in absolute-form, ie: through HTTP_PROXY"))
	})

	tlsConfig := goproxy.TLSConfigFromCA(&ca.cert)
	proxy.OnRequest().HandleConnectFunc(func(host string, ctx *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
		reject := func(status int, reason string) (*goproxy.ConnectAction, string) {
			ctx.Resp = ErrorResponse(status, reason)
			return goproxy.RejectConnect, host
		}
		hostname, portText, err := net.SplitHostPort(host)
		port, portErr := strconv.ParseUint(portText, 10, 16)
		if err != nil || portErr != nil || hostname == "" || port == 0 {
			return reject(http.StatusBadRequest, "expected host:port")
		}
		target := NewTarget(SchemeHTTPS, hostname, uint16(port))
		if reason := session.Precheck(target); reason != "" {
			return reject(http.StatusForbidden, reason)
		}
		// Carried over to every request within the tunnel.
		ctx.UserData = target
		return &goproxy.ConnectAction{Action: goproxy.ConnectMitm, TLSConfig: tlsConfig}, host
	})

	proxy.OnRequest().DoFunc(func(req *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		var resp *http.Response
		if tunnel, ok := ctx.UserData.(Target); ok {
			resp = inner(session, tunnel, req)
		} else {
			resp = outer(session, req)
		}
		// goproxy writes responses within a tunnel with resp.Write, which only knows to leave out the body of a
		// response to a HEAD from its Request. The proxy's own responses have none.
		if resp.Request == nil {
			resp.Request = req
		}
		return req, resp
	})
	return &Server{proxy: proxy}
}

// ServeHTTP handles a request to the proxy itself: a `CONNECT`, or a plain HTTP request in absolute-form.
func (s *Server) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	s.proxy.ServeHTTP(w, req)
}

// Serve serves every connection accepted by listener, until ctx is done.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: time.Minute,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return err
}

// outer handles a plain HTTP request to the proxy, in absolute-form.
func outer(session *Session, req *http.Request) *http.Response {
	target, ok := TargetFromURL(req.URL)
	if !ok {
		return ErrorResponse(http.StatusBadRequest, "expected a request in absolute-form, ie: through HTTP_PROXY")
	}
	if target.Scheme != SchemeHTTP {
		return ErrorResponse(http.StatusBadRequest, "https must be tunnelled with CONNECT, ie: through HTTPS_PROXY")
	}
	return send(session, target, req)
}

// inner handles a request within an intercepted `CONNECT` tunnel to target.
func inner(session *Session, target Target, req *http.Request) *http.Response {
	// goproxy also accepts plain HTTP within a tunnel.
	if req.URL.Scheme == string(SchemeHTTP) {
		target.Scheme = SchemeHTTP
	}
	if !strings.HasPrefix(req.RequestURI, "/") {
		return ErrorResponse(http.StatusBadRequest, "expected a request in origin-form")
	}
	// The Host header (HTTP/1) or `:authority` (HTTP/2) must be the host the tunnel was checked against.
	if host := req.Host; host != "" {
		if hostname, _, err := net.SplitHostPort(host); err == nil {
			host = hostname
		}
		if NormalizeHost(host) != target.Host {
			return ErrorResponse(http.StatusMisdirectedRequest, fmt.Sprintf("%s is not %s", host, target.Host))
		}
	}
	return send(session, target, req)
}

func send(session *Session, target Target, req *http.Request) *http.Response {
	resp, err := session.Send(target, req, DefaultTimeouts())
	if err != nil {
		var sendErr *SendError
		if errors.As(err, &sendErr) {
			return sendErr.Response()
		}
		return ErrorResponse(http.StatusBadGateway, err.Error())
	}
	return resp
}

func writeResponse(w http.ResponseWriter, resp *http.Response) {
	defer func() { _ = resp.Body.Close() }()
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
