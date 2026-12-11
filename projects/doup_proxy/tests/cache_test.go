package tests

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cacheURL = "https://example.com/a"

func openCache(t *testing.T, dir string, maxSize uint64) *doupproxy.ResponseCache {
	t.Helper()
	cache, err := doupproxy.OpenResponseCache(dir, doupproxy.CacheOptions{MaxSize: maxSize, MaxEntrySize: 100})
	require.NoError(t, err)
	return cache
}

func cacheRequest(target string, header ...string) *http.Request {
	req := &http.Request{Method: http.MethodGet, URL: must(url.Parse(target)), Header: http.Header{}}
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	return req
}

func responseHeader(pairs ...string) http.Header {
	header := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		header.Add(pairs[i], pairs[i+1])
	}
	return header
}

func store(cache *doupproxy.ResponseCache, target string, body string, header ...string) bool {
	writer := cache.Store(cacheRequest(target), http.StatusOK, responseHeader(header...))
	if writer == nil {
		return false
	}
	_, _ = writer.Write([]byte(body))
	writer.Finish()
	return true
}

func freshBody(t *testing.T, cache *doupproxy.ResponseCache, target string) (string, bool) {
	t.Helper()
	fresh, _ := cache.Lookup(cacheRequest(target))
	if fresh == nil {
		return "", false
	}
	defer func() { _ = fresh.Body.Close() }()
	body, err := io.ReadAll(fresh.Body)
	require.NoError(t, err)
	return string(body), true
}

func files(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	return len(entries)
}

func TestFreshResponsesAreServedByAnotherInstance(t *testing.T) {
	dir := t.TempDir()
	require.True(t, store(openCache(t, dir, 1000), cacheURL, "hello", "Cache-Control", "max-age=60"))
	other := openCache(t, dir, 1000)
	body, ok := freshBody(t, other, cacheURL)
	require.True(t, ok)
	assert.Equal(t, "hello", body)
	assert.Equal(t, doupproxy.CacheStats{Entries: 1, Size: 5}, other.Stats())
	_, ok = freshBody(t, other, "https://example.com/b")
	assert.False(t, ok)
}

func TestOnlyStorableResponsesAreStored(t *testing.T) {
	cache := openCache(t, t.TempDir(), 1000)
	assert.False(t, store(cache, cacheURL, "x", "Cache-Control", "no-store"))
	assert.False(t, store(cache, cacheURL, "x", "Cache-Control", "private, max-age=60"))
	assert.False(t, store(cache, cacheURL, "x"), "no freshness & nothing to revalidate with")
	assert.False(t, store(cache, cacheURL, "x", "Cache-Control", "max-age=60", "Content-Length", "101"))
	assert.Nil(t, cache.Store(cacheRequest(cacheURL), http.StatusNotFound, responseHeader("Cache-Control", "max-age=60")))
	post := cacheRequest(cacheURL)
	post.Method = http.MethodPost
	assert.Nil(t, cache.Store(post, http.StatusOK, responseHeader("Cache-Control", "max-age=60")))
}

func TestCookiesNeedExplicitCaching(t *testing.T) {
	cache := openCache(t, t.TempDir(), 1000)
	assert.False(t, store(cache, cacheURL, "x", "Set-Cookie", "a=b", "ETag", `"1"`))
	assert.True(t, store(cache, cacheURL, "x", "Set-Cookie", "a=b", "Cache-Control", "public, max-age=60"))
	fresh, _ := cache.Lookup(cacheRequest(cacheURL))
	require.NotNil(t, fresh)
	defer func() { _ = fresh.Body.Close() }()
	assert.Empty(t, fresh.Header.Get("Set-Cookie"))
}

func TestOversizedBodiesAreAbandoned(t *testing.T) {
	dir := t.TempDir()
	cache := openCache(t, dir, 1000)
	writer := cache.Store(cacheRequest(cacheURL), http.StatusOK, responseHeader("Cache-Control", "max-age=60"))
	require.NotNil(t, writer)
	_, _ = writer.Write(make([]byte, 60))
	_, _ = writer.Write(make([]byte, 60))
	writer.Finish()
	_, ok := freshBody(t, cache, cacheURL)
	assert.False(t, ok)
	assert.Equal(t, 0, files(t, filepath.Join(dir, "bodies")))

	// As are those the plugin went away from.
	writer = cache.Store(cacheRequest(cacheURL), http.StatusOK, responseHeader("Cache-Control", "max-age=60"))
	_, _ = writer.Write([]byte("part"))
	writer.Abort()
	writer.Finish()
	assert.Equal(t, 0, files(t, filepath.Join(dir, "bodies")))
}

func TestStaleResponsesAreRevalidatedInTheCache(t *testing.T) {
	cache := openCache(t, t.TempDir(), 1000)
	require.True(t, store(cache, cacheURL, "cached", "Cache-Control", "no-cache", "ETag", `"v1"`))
	req := cacheRequest(cacheURL)
	fresh, stale := cache.Lookup(req)
	require.Nil(t, fresh)
	require.NotNil(t, stale)
	assert.Equal(t, `"v1"`, stale.Conditional.Get("If-None-Match"))

	cached := cache.Revalidated(stale, req, http.StatusNotModified, responseHeader("ETag", `"v1"`))
	require.NotNil(t, cached)
	defer func() { _ = cached.Body.Close() }()
	assert.Equal(t, http.StatusOK, cached.Status)
	body, err := io.ReadAll(cached.Body)
	require.NoError(t, err)
	assert.Equal(t, "cached", string(body))

	_, stale = cache.Lookup(req)
	require.NotNil(t, stale)
	assert.Nil(t, cache.Revalidated(stale, req, http.StatusOK, responseHeader("ETag", `"v2"`)))
	fresh, stale = cache.Lookup(req)
	assert.True(t, fresh == nil && stale == nil, "a response that can't be revalidated is forgotten")
}

func TestLeastRecentlyUsedEntriesAreEvicted(t *testing.T) {
	dir := t.TempDir()
	cache := openCache(t, dir, 1000)
	for _, name := range []string{"a", "b", "c"} {
		require.True(t, store(cache, "https://example.com/"+name, string(make([]byte, 100)), "Cache-Control",
			"max-age=60"))
		time.Sleep(20 * time.Millisecond)
	}
	// Using a makes b the least recently used.
	_, ok := freshBody(t, cache, "https://example.com/a")
	require.True(t, ok)
	small := openCache(t, dir, 250)
	_, ok = freshBody(t, small, "https://example.com/b")
	assert.False(t, ok)
	_, ok = freshBody(t, small, "https://example.com/a")
	assert.True(t, ok)
	_, ok = freshBody(t, small, "https://example.com/c")
	assert.True(t, ok)
	assert.Equal(t, 2, files(t, filepath.Join(dir, "bodies")))
}

func TestReplacingAnEntryRemovesItsOldBodyAndClearRemovesEverything(t *testing.T) {
	dir := t.TempDir()
	cache := openCache(t, dir, 1000)
	require.True(t, store(cache, cacheURL, "one", "Cache-Control", "max-age=60"))
	require.True(t, store(cache, cacheURL, "two", "Cache-Control", "max-age=60"))
	body, ok := freshBody(t, cache, cacheURL)
	require.True(t, ok)
	assert.Equal(t, "two", body)
	assert.Equal(t, 1, files(t, filepath.Join(dir, "bodies")))

	require.NoError(t, cache.Clear())
	assert.Equal(t, doupproxy.CacheStats{}, cache.Stats())
	_, ok = freshBody(t, cache, cacheURL)
	assert.False(t, ok)
}

func TestEntriesWhoseBodyHasGoneAreForgotten(t *testing.T) {
	dir := t.TempDir()
	cache := openCache(t, dir, 1000)
	require.True(t, store(cache, cacheURL, "x", "Cache-Control", "max-age=60"))
	bodies, err := os.ReadDir(filepath.Join(dir, "bodies"))
	require.NoError(t, err)
	for _, body := range bodies {
		require.NoError(t, os.Remove(filepath.Join(dir, "bodies", body.Name())))
	}
	fresh, stale := cache.Lookup(cacheRequest(cacheURL))
	assert.True(t, fresh == nil && stale == nil)
	assert.Equal(t, uint64(0), cache.Stats().Entries)
}

func TestLeftoversAreSweptWhenOpened(t *testing.T) {
	dir := t.TempDir()
	cache := openCache(t, dir, 1000)
	require.True(t, store(cache, cacheURL, "kept", "Cache-Control", "max-age=60"))
	old := time.Now().Add(-2 * time.Hour)
	for _, leftover := range []string{"bodies/orphan", "bodies/young", "entries/.abc.123.tmp"} {
		path := filepath.Join(dir, leftover)
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
		if leftover != "bodies/young" {
			require.NoError(t, os.Chtimes(path, old, old))
		}
	}
	openCache(t, dir, 1000)
	assert.NoFileExists(t, filepath.Join(dir, "bodies/orphan"))
	assert.NoFileExists(t, filepath.Join(dir, "entries/.abc.123.tmp"))
	assert.FileExists(t, filepath.Join(dir, "bodies/young"), "it may still be being written")
	body, ok := freshBody(t, cache, cacheURL)
	assert.True(t, ok)
	assert.Equal(t, "kept", body)
}

func TestTheDefaultCacheDirFollowsTheEnv(t *testing.T) {
	t.Setenv(doupproxy.CacheDirEnv, "/somewhere")
	dir, err := doupproxy.DefaultCacheDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("/somewhere", "proxy"), dir)

	t.Setenv(doupproxy.CacheDirEnv, "")
	dir, err = doupproxy.DefaultCacheDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("doup", "proxy"), filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir)))
}
