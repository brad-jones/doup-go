package src

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
)

// SidecarOptions changes how RunSidecar runs, every field is optional.
type SidecarOptions struct {
	// CacheDir is where the response cache is kept, CacheDir by default.
	CacheDir string
}

// RunSidecar runs the sidecar proxy beside a container a plugin runs.
//
// It reads its ProxyConfig from stdin as one line of JSON (it holds secrets, so it's never in the env or args), then
// writes ProxyEvents to stdout as lines of JSON: a ReadyEvent once it's listening, then a LogEntry for every request.
// It runs until stdin is closed (so it never outlives the host) or ctx is done. An error, eg: failing to start, is
// returned & written as an ErrorEvent.
func RunSidecar(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, options SidecarOptions) (err error) {
	events := &eventWriter{w: stdout}
	defer func() {
		if err != nil {
			events.emit(ProxyEvent{Error: &ErrorEvent{Message: err.Error()}})
		}
	}()
	cacheDir := options.CacheDir
	if cacheDir == "" {
		cacheDir = CacheDir
	}

	reader := bufio.NewReader(stdin)
	line, err := reader.ReadBytes('\n')
	if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
		return fmt.Errorf("reading the config failed: %w", err)
	}
	var config ProxyConfig
	if err := json.Unmarshal(line, &config); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	if !config.ListenAddress.IsValid() {
		return errors.New("invalid config: listen_address is required")
	}

	ca, err := NewCertAuthority()
	if err != nil {
		return fmt.Errorf("creating the CA failed: %w", err)
	}
	var cache *ResponseCache
	if config.Cache != nil {
		if cache, err = OpenResponseCache(cacheDir, *config.Cache); err != nil {
			_, _ = fmt.Fprintf(stderr, "doup_proxy: the response cache is off, %s can't be used: %v\n", cacheDir, err)
		}
	}
	client := DefaultFetchClient()
	sessionOptions := SessionOptions{
		Cache:  cache,
		Client: client,
		Log:    func(entry LogEntry) { events.emit(ProxyEvent{Log: &entry}) },
	}
	if config.IDToken != nil {
		sessionOptions.IDTokens = NewGitHubActions(*config.IDToken, client)
	}
	session, err := NewSession(config.Session, sessionOptions)
	if err != nil {
		return err
	}

	address := net.JoinHostPort(config.ListenAddress.String(), strconv.Itoa(int(config.Port)))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	events.emit(ProxyEvent{Ready: &ReadyEvent{Version: Version, CACertPEM: ca.CertPEM()}})

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		cancel()
	}()
	return NewServer(session, ca).Serve(ctx, listener)
}

// eventWriter writes events to w, one line of JSON each.
type eventWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (e *eventWriter) emit(event ProxyEvent) {
	line, err := json.Marshal(event)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	_, _ = e.w.Write(append(line, '\n'))
}
