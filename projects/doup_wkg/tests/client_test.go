package tests

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

func TestLockPicksTheHighestMatchingVersionAndCachesIt(t *testing.T) {
	registry := newRegistry(t, nil)
	registry.publish(t, "acme/test/plugin", "0.1.0", []byte("old"))
	registry.publish(t, "acme/test/plugin", "0.1.1", []byte("newer"))
	registry.publish(t, "acme/test/plugin", "0.2.0", []byte("breaking"))
	registry.tag(t, "acme/test/plugin", "latest")
	registry.tag(t, "acme/test/plugin", "sha256-0123.sig")

	var progress []doupwkg.Progress
	cache := t.TempDir()
	client := doupwkg.NewClient(doupwkg.Options{
		Config:   registry.config(t),
		CacheDir: cache,
		Progress: func(p doupwkg.Progress) { progress = append(progress, p) },
	})
	pkg := doupwkg.Package{Name: "test:plugin", Requirement: requirement(t, "^0.1"), Registry: registry.host + "/acme"}
	release, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, "0.1.1", release.Version.String())
	assert.Equal(t, digestOf([]byte("newer")), release.Digest)
	assert.Equal(t, uint64(5), release.Size)

	cached := filepath.Join(cache, "sha256", strings.TrimPrefix(release.Digest, "sha256:")+".wasm")
	content, err := os.ReadFile(cached)
	require.NoError(t, err)
	assert.Equal(t, "newer", string(content))

	require.NotEmpty(t, progress)
	last := progress[len(progress)-1]
	assert.Equal(t, doupwkg.Progress{
		Package: pkg.String(), Version: "0.1.1", Done: 5, Total: 5, Finished: true,
	}, last)

	// Locking again uses the cache, so no download is reported.
	progress = nil
	again, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, release, again)
	assert.Empty(t, progress)
}

func TestNamespaceMappingsResolveToTheirRegistry(t *testing.T) {
	registry := newRegistry(t, nil)
	registry.publish(t, "acme/test/plugin", "1.0.0", []byte("mapped"))

	// The registry's settings are found by the mapping's name, not the OCI registry's.
	config, err := doupwkg.ParseConfig([]byte(`
		[namespace_registries]
		test = { registry = "test-registry", metadata = { preferredProtocol = "oci", oci = { registry = "` +
		registry.host + `", namespacePrefix = "acme/" } } }
		[registry."test-registry".oci]
		protocol = "http"
	`))
	require.NoError(t, err)
	client := doupwkg.NewClient(doupwkg.Options{Config: config, CacheDir: t.TempDir()})
	release, err := client.Lock(t.Context(), doupwkg.Package{Name: "test:plugin"})
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", release.Version.String())

	_, err = client.Lock(t.Context(), doupwkg.Package{Name: "other:plugin"})
	var configErr *doupwkg.RegistryConfigError
	require.ErrorAs(t, err, &configErr)
}

func TestFetchUsesTheCacheWithoutTheRegistry(t *testing.T) {
	registry := newRegistry(t, nil)
	registry.publish(t, "acme/test/plugin", "1.0.0", []byte("cached"))
	cache := t.TempDir()
	pkg := doupwkg.Package{Name: "test:plugin", Registry: registry.host + "/acme"}
	client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: cache})
	release, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)

	registry.server.Close()
	path, err := client.Fetch(t.Context(), pkg, release)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(path, cache))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "cached", string(content))

	// As does a fresh client, with nothing in memory & a config that couldn't even be loaded.
	t.Setenv(doupwkg.ConfigFileEnv, filepath.Join(t.TempDir(), "missing.toml"))
	fresh := doupwkg.NewClient(doupwkg.Options{CacheDir: cache})
	freshPath, err := fresh.Fetch(t.Context(), pkg, release)
	require.NoError(t, err)
	assert.Equal(t, path, freshPath)

	// But a release that isn't cached needs the registry.
	_, err = fresh.Fetch(t.Context(), pkg, doupwkg.Release{
		Version: release.Version, Digest: digestOf([]byte("other")), Size: 5,
	})
	var configErr *doupwkg.RegistryConfigError
	require.ErrorAs(t, err, &configErr)
}

// tamper serves content for every blob, as a compromised registry (or mirror) could.
func tamper(content []byte) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/blobs/") {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			_, _ = w.Write(content)
		})
	}
}

func TestContentThatDoesNotMatchTheLockIsRejected(t *testing.T) {
	registry := newRegistry(t, nil)
	registry.publish(t, "acme/test/plugin", "1.0.0", []byte("original"))
	pkg := doupwkg.Package{Name: "test:plugin", Registry: registry.host + "/acme"}
	release, err := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()}).
		Lock(t.Context(), pkg)
	require.NoError(t, err)

	for name, content := range map[string][]byte{
		"different content": []byte("tampered"),
		"larger content":    []byte("original, but larger"),
		"smaller content":   []byte("orig"),
	} {
		t.Run(name, func(t *testing.T) {
			tampered := newRegistry(t, tamper(content))
			tampered.publish(t, "acme/test/plugin", "1.0.0", []byte("original"))
			cache := t.TempDir()
			client := doupwkg.NewClient(doupwkg.Options{Config: tampered.config(t), CacheDir: cache})
			_, err := client.Fetch(t.Context(), doupwkg.Package{Name: "test:plugin", Registry: tampered.host + "/acme"},
				release)
			var downloadErr *doupwkg.DownloadError
			require.ErrorAs(t, err, &downloadErr)
			entries, err := os.ReadDir(filepath.Join(cache, "sha256"))
			if err == nil {
				assert.Empty(t, entries, "nothing is cached")
			}
		})
	}

	t.Run("a size that doesn't match the lock", func(t *testing.T) {
		client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
		wrong := release
		wrong.Size++
		_, err := client.Fetch(t.Context(), pkg, wrong)
		var downloadErr *doupwkg.DownloadError
		require.ErrorAs(t, err, &downloadErr)
	})

	t.Run("an invalid digest", func(t *testing.T) {
		client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
		invalid := release
		invalid.Digest = "not-a-digest"
		_, err := client.Fetch(t.Context(), pkg, invalid)
		var digestErr *doupwkg.InvalidDigestError
		require.ErrorAs(t, err, &digestErr)
		assert.Equal(t, "not-a-digest", digestErr.Digest)
	})
}

func TestNoMatchingVersionListsTheAvailableVersions(t *testing.T) {
	registry := newRegistry(t, nil)
	registry.publish(t, "acme/test/plugin", "0.2.0", []byte("b"))
	registry.publish(t, "acme/test/plugin", "0.1.0", []byte("a"))
	registry.publish(t, "acme/test/plugin", "0.10.0", []byte("c"))
	registry.tag(t, "acme/test/plugin", "latest")
	client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})

	_, err := client.Lock(t.Context(), doupwkg.Package{
		Name: "test:plugin", Requirement: requirement(t, "^1"), Registry: registry.host + "/acme",
	})
	var noMatch *doupwkg.NoMatchingVersionError
	require.ErrorAs(t, err, &noMatch)
	assert.Equal(t, []string{"0.1.0", "0.2.0", "0.10.0"}, noMatch.Available)

	_, err = client.Lock(t.Context(), doupwkg.Package{Name: "test:missing", Registry: registry.host + "/acme"})
	var resolveErr *doupwkg.ResolveError
	require.ErrorAs(t, err, &resolveErr)
	require.ErrorIs(t, err, doupwkg.ErrPackageNotFound)

	for _, pkg := range []doupwkg.Package{
		{Name: "Test:plugin", Registry: registry.host + "/acme"},
		{Name: "test:plugin", Registry: "not a host"},
	} {
		_, err = client.Lock(t.Context(), pkg)
		var invalid *doupwkg.InvalidReferenceError
		require.ErrorAs(t, err, &invalid, pkg.String())
	}
}

// basicAuth requires every request to log in as username & password.
func basicAuth(username, password string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, pass, ok := r.BasicAuth(); !ok || user != username || pass != password {
				w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func TestBasicAuthFromTheWkgConfig(t *testing.T) {
	registry := newRegistry(t, basicAuth("me", "secret"))
	registry.username, registry.password = "me", "secret"
	registry.publish(t, "acme/test/plugin", "1.0.0", []byte("private"))
	pkg := doupwkg.Package{Name: "test:plugin", Registry: registry.host + "/acme"}

	client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
	release, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", release.Version.String())

	registry.password = "wrong"
	client = doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
	_, err = client.Lock(t.Context(), pkg)
	var resolveErr *doupwkg.ResolveError
	require.ErrorAs(t, err, &resolveErr)

	registry.username, registry.password = "", ""
	client = doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
	_, err = client.Lock(t.Context(), pkg)
	require.ErrorAs(t, err, &resolveErr)
}

func TestTheLocalBackend(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	publishLocal(t, root, "plugin", "0.1.0", []byte("old"))
	publishLocal(t, root, "plugin", "0.1.1", []byte("newer"))
	publishLocal(t, root, "plugin", "0.2.0", []byte("breaking"))
	publishLocal(t, root, "plugin", "not-a-version", []byte("ignored"))
	client := doupwkg.NewClient(doupwkg.Options{Config: localConfig(t, root), CacheDir: cache})
	pkg := doupwkg.Package{Name: "test:plugin", Requirement: requirement(t, "~0.1")}

	release, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, "0.1.1", release.Version.String())
	assert.Equal(t, digestOf([]byte("newer")), release.Digest)
	assert.Equal(t, uint64(5), release.Size)

	// Republished with different content, which the lock catches.
	publishLocal(t, root, "plugin", "0.1.1", []byte("tampered"))
	other := doupwkg.NewClient(doupwkg.Options{Config: localConfig(t, root), CacheDir: t.TempDir()})
	_, err = other.Fetch(t.Context(), pkg, release)
	var downloadErr *doupwkg.DownloadError
	require.ErrorAs(t, err, &downloadErr)

	// The cache still has the original.
	path, err := client.Fetch(t.Context(), pkg, release)
	require.NoError(t, err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "newer", string(content))

	_, err = client.Lock(t.Context(), doupwkg.Package{Name: "test:missing"})
	require.ErrorIs(t, err, doupwkg.ErrPackageNotFound)
}

// wellKnown serves metadata at `/.well-known/wasm-pkg/registry.json`, & the registry behind it otherwise.
func wellKnown(metadata *string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/.well-known/wasm-pkg/registry.json" {
				next.ServeHTTP(w, r)
				return
			}
			if *metadata == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, *metadata)
		})
	}
}

func TestBareHostRegistriesAreDiscoveredFromTheirMetadata(t *testing.T) {
	var metadata string
	registry := newTLSRegistry(t, wellKnown(&metadata))
	metadata = `{"preferredProtocol": "oci", "oci": {"registry": "` + registry.host + `", "namespacePrefix": "acme/"}}`
	registry.publish(t, "acme/test/plugin", "1.0.0", []byte("discovered"))
	registry.publish(t, "test/plugin", "2.0.0", []byte("fallback"))
	pkg := doupwkg.Package{Name: "test:plugin", Registry: registry.host}

	client := doupwkg.NewClient(doupwkg.Options{
		Config: registry.config(t), CacheDir: t.TempDir(), HTTPClient: registry.client,
	})
	release, err := client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", release.Version.String())

	// Without metadata, packages are at the OCI registry of the same name, with no prefix.
	metadata = ""
	client = doupwkg.NewClient(doupwkg.Options{
		Config: registry.config(t), CacheDir: t.TempDir(), HTTPClient: registry.client,
	})
	release, err = client.Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, "2.0.0", release.Version.String())

	// Only registries using a supported protocol work.
	metadata = `{"warg": {"url": "https://warg.example.com"}}`
	client = doupwkg.NewClient(doupwkg.Options{
		Config: registry.config(t), CacheDir: t.TempDir(), HTTPClient: registry.client,
	})
	_, err = client.Lock(t.Context(), pkg)
	var configErr *doupwkg.RegistryConfigError
	require.ErrorAs(t, err, &configErr)
}

// countBlobs counts the GETs of blobs.
func countBlobs(count *atomic.Int32) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/blobs/") {
				count.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func TestConcurrentFetchesOfOnePackageDownloadOnce(t *testing.T) {
	var downloads atomic.Int32
	registry := newRegistry(t, countBlobs(&downloads))
	content := bytes.Repeat([]byte("wasm"), 256*1024)
	registry.publish(t, "acme/test/plugin", "1.0.0", content)
	pkg := doupwkg.Package{Name: "test:plugin", Registry: registry.host + "/acme"}
	release, err := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()}).
		Lock(t.Context(), pkg)
	require.NoError(t, err)
	downloads.Store(0)

	client := doupwkg.NewClient(doupwkg.Options{Config: registry.config(t), CacheDir: t.TempDir()})
	var wg sync.WaitGroup
	paths := make([]string, 16)
	for i := range paths {
		wg.Go(func() {
			path, err := client.Fetch(t.Context(), pkg, release)
			assert.NoError(t, err)
			paths[i] = path
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), downloads.Load())
	for _, path := range paths {
		assert.Equal(t, paths[0], path)
	}
}
