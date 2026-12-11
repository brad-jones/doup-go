package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
)

// Options configures a Client, its zero value is ready to use.
type Options struct {
	// Config is the wkg config packages without a Registry of their own are resolved with, as is. nil means
	// DefaultConfig, loaded on first use.
	Config *Config

	// CacheDir is where packages are cached, empty means DefaultCacheDir.
	CacheDir string

	// Logger receives what the client does, nil discards it.
	Logger *slog.Logger

	// Progress is called as downloads advance, eg: to draw a progress bar. It's called from the goroutine downloading,
	// so concurrent downloads call it concurrently.
	Progress func(Progress)

	// HTTPClient makes every request to registries, nil means a client like http.DefaultClient's.
	HTTPClient *http.Client
}

// Client resolves & downloads wasm packages, caching what it downloads. Safe for concurrent use: concurrent requests
// for the same content share one download, so a package needed by many repos at once is only downloaded once.
type Client struct {
	options  Options
	logger   *slog.Logger
	resolver resolver

	configMu sync.Mutex
	config   *Config

	mu        sync.Mutex
	sources   map[sourceKey]source
	downloads map[string]*sharedDownload
}

// sourceKey identifies where a package comes from: its explicit registry (if any) & its name.
type sourceKey struct {
	registry string
	name     string
}

// NewClient is a client configured by options.
func NewClient(options Options) *Client {
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	httpClient := options.HTTPClient
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = time.Minute
		httpClient = &http.Client{Transport: transport}
	}
	return &Client{
		options:   options,
		logger:    logger,
		resolver:  resolver{httpClient: httpClient, logger: logger},
		config:    options.Config,
		sources:   map[sourceKey]source{},
		downloads: map[string]*sharedDownload{},
	}
}

// Lock resolves pkg to the highest version matching its requirement that isn't yanked (pre-releases only when the
// requirement names one), & downloads it, so it's cached & its size is known. This is what `doup lock` records.
//
// Fails with a NoMatchingVersionError when nothing matches, or an InvalidReferenceError, RegistryConfigError,
// ResolveError, DownloadError or CacheError.
func (c *Client) Lock(ctx context.Context, pkg Package) (Release, error) {
	name, err := parsePackageName(pkg.Name)
	if err != nil {
		return Release{}, &InvalidReferenceError{Package: pkg.String(), Err: err}
	}
	src, err := c.source(ctx, pkg, name)
	if err != nil {
		return Release{}, err
	}
	versions, err := src.versions(ctx, name)
	if err != nil {
		return Release{}, &ResolveError{Package: pkg.String(), Err: err}
	}
	version := selectVersion(versions, pkg.Requirement)
	if version == nil {
		return Release{}, &NoMatchingVersionError{Package: pkg.String(), Available: availableVersions(versions)}
	}
	c.logger.Debug("resolved", "package", pkg.String(), "version", version.String())
	d, size, err := src.release(ctx, name, version)
	if err != nil {
		return Release{}, &ResolveError{Package: pkg.String(), Err: err}
	}
	_, downloaded, err := c.cachedOrDownload(ctx, pkg, name, version, d, size,
		func(context.Context) (source, error) { return src, nil })
	if err != nil {
		return Release{}, err
	}
	return Release{Version: version, Digest: d.String(), Size: downloaded}, nil
}

// Fetch is the path of the cached content of release, which pkg was locked to, downloading it unless it's already
// cached. A cached package never touches the network (or the config). Downloads are checked against the release's
// digest & size, & never cached when they don't match. The content must not be changed.
//
// Fails with an InvalidDigestError when the release's digest isn't valid, a DownloadError when the content doesn't
// match it, or an InvalidReferenceError, RegistryConfigError, DownloadError or CacheError.
func (c *Client) Fetch(ctx context.Context, pkg Package, release Release) (string, error) {
	name, err := parsePackageName(pkg.Name)
	if err != nil {
		return "", &InvalidReferenceError{Package: pkg.String(), Err: err}
	}
	if release.Version == nil {
		return "", &InvalidReferenceError{Package: pkg.String(), Err: errors.New("its release has no version")}
	}
	d, err := parseDigest(release.Digest)
	if err != nil {
		return "", &InvalidDigestError{Package: pkg.String(), Digest: release.Digest}
	}
	size := int64(release.Size) //nolint:gosec // larger than int64 can't be downloaded anyway.
	path, _, err := c.cachedOrDownload(ctx, pkg, name, release.Version, d, size,
		func(ctx context.Context) (source, error) { return c.source(ctx, pkg, name) })
	return path, err
}

// cachedOrDownload is the path & size of the content with digest d, from the cache, else downloaded into it from the
// source returned by src. size is what it must be, -1 when unknown. Concurrent calls for the same content share one.
func (c *Client) cachedOrDownload(
	ctx context.Context,
	pkg Package,
	name packageName,
	version *semver.Version,
	d digest,
	size int64,
	src func(context.Context) (source, error),
) (string, uint64, error) {
	cache, err := c.cache()
	if err != nil {
		return "", 0, err
	}
	path, got, err := c.shared(ctx, d.hex, func(ctx context.Context) (string, uint64, error) {
		path, got, ok, err := cache.get(d)
		if err != nil {
			return "", 0, &CacheError{Path: cache.root, Err: err}
		}
		if ok {
			c.logger.Debug("using cached package", "package", pkg.String(), "version", version.String(), "path", path)
			return path, got, nil
		}
		source, err := src(ctx)
		if err != nil {
			return "", 0, err
		}
		return c.download(ctx, cache, source, pkg, name, version, d, size)
	})
	if err != nil {
		return "", 0, err
	}
	if size >= 0 && got != uint64(size) {
		return "", 0, &DownloadError{
			Package: pkg.String(),
			Err:     fmt.Errorf("its content is %d bytes, not the %d it was locked with", got, size),
		}
	}
	return path, got, nil
}

// download streams the content with digest d from src into the cache, checking its digest & size (-1 when unknown).
func (c *Client) download(
	ctx context.Context,
	cache *packageCache,
	src source,
	pkg Package,
	name packageName,
	version *semver.Version,
	d digest,
	size int64,
) (path string, done uint64, err error) {
	progress := startProgress(c.logger, c.options.Progress, pkg.String(), version.String(), uint64(max(size, 0)))
	defer func() { progress.finish(err) }()
	downloadErr := func(err error) error { return &DownloadError{Package: pkg.String(), Err: err} }
	cacheErr := func(err error) error { return &CacheError{Path: cache.root, Err: err} }

	content, err := src.open(ctx, name, version, d, size)
	if err != nil {
		return "", 0, downloadErr(err)
	}
	defer func() { _ = content.Close() }()
	writer, err := cache.writer(d)
	if err != nil {
		return "", 0, cacheErr(err)
	}
	defer writer.abort()

	buffer := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", 0, downloadErr(err)
		}
		n, readErr := content.Read(buffer)
		if n > 0 {
			done += uint64(n)
			if size >= 0 && done > uint64(size) {
				return "", 0, downloadErr(fmt.Errorf("its content is larger than the %d bytes expected", size))
			}
			if _, err := writer.Write(buffer[:n]); err != nil {
				return "", 0, cacheErr(err)
			}
			progress.advance(uint64(n))
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", 0, downloadErr(readErr)
		}
	}
	if size >= 0 && done != uint64(size) {
		return "", 0, downloadErr(fmt.Errorf("its content is %d bytes, not the %d expected", done, size))
	}
	if actual := writer.digest(); actual != d {
		return "", 0, downloadErr(fmt.Errorf("its content's digest is %s, not %s", actual, d))
	}
	path, err = writer.finish()
	if err != nil {
		return "", 0, cacheErr(err)
	}
	return path, done, nil
}

func (c *Client) cache() (*packageCache, error) {
	root := c.options.CacheDir
	if root == "" {
		dir, err := DefaultCacheDir()
		if err != nil {
			return nil, err
		}
		root = dir
	}
	return &packageCache{root: root, logger: c.logger}, nil
}

// source is where pkg comes from, worked out on first use.
func (c *Client) source(ctx context.Context, pkg Package, name packageName) (source, error) {
	key := sourceKey{registry: pkg.Registry, name: name.String()}
	c.mu.Lock()
	src, ok := c.sources[key]
	c.mu.Unlock()
	if ok {
		return src, nil
	}

	config, err := c.loadConfig()
	if err != nil {
		return nil, &RegistryConfigError{Package: pkg.String(), Err: err}
	}
	if pkg.Registry != "" {
		config, err = explicitConfig(config, name, pkg.Registry)
		if err != nil {
			return nil, &InvalidReferenceError{Package: pkg.String(), Err: err}
		}
	}
	src, err = c.resolver.resolve(ctx, config, name)
	if err != nil {
		return nil, &RegistryConfigError{Package: pkg.String(), Err: err}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.sources[key]; ok {
		return existing, nil
	}
	c.sources[key] = src
	return src, nil
}

// loadConfig is Options.Config, else DefaultConfig, loaded on first use (& again after a failure).
func (c *Client) loadConfig() (*Config, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if c.config == nil {
		config, err := DefaultConfig()
		if err != nil {
			return nil, err
		}
		c.config = config
	}
	return c.config, nil
}

// sharedDownload is a download that concurrent callers share, see Client.shared.
type sharedDownload struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int

	path string
	size uint64
	err  error
}

// shared runs fn once for every concurrent call with the same key, each caller getting its result. fn's context is
// cancelled only once every caller's ctx is done, so one giving up doesn't fail the others.
//
// golang.org/x/sync/singleflight isn't used as it can't cancel a call nobody waits for any more.
func (c *Client) shared(
	ctx context.Context, key string, fn func(context.Context) (string, uint64, error),
) (string, uint64, error) {
	c.mu.Lock()
	call, ok := c.downloads[key]
	if !ok {
		callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &sharedDownload{done: make(chan struct{}), cancel: cancel}
		c.downloads[key] = call
		go func() {
			call.path, call.size, call.err = fn(callCtx)
			c.mu.Lock()
			if c.downloads[key] == call {
				delete(c.downloads, key)
			}
			c.mu.Unlock()
			cancel()
			close(call.done)
		}()
	}
	call.waiters++
	c.mu.Unlock()

	select {
	case <-call.done:
		return call.path, call.size, call.err
	case <-ctx.Done():
		c.mu.Lock()
		call.waiters--
		if call.waiters == 0 {
			call.cancel()
			if c.downloads[key] == call {
				delete(c.downloads, key)
			}
		}
		c.mu.Unlock()
		return "", 0, ctx.Err()
	}
}
