package src

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// CacheDirEnv names doup's cache dir, the proxy's cache is its `proxy` subdir.
const CacheDirEnv = "DOUP_CACHE_DIR"

// sweepAge is the age at which bodies no entry refers to are removed, younger ones may still be being written.
const sweepAge = time.Hour

// DefaultCacheDir is `$DOUP_CACHE_DIR/proxy`, else `<the OS's cache dir>/doup/proxy`, eg: `~/.cache/doup/proxy`.
func DefaultCacheDir() (string, error) {
	if dir := os.Getenv(CacheDirEnv); dir != "" {
		return filepath.Join(dir, "proxy"), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "doup", "proxy"), nil
}

// ResponseCache is a shared HTTP cache (RFC 9111) of GET responses, kept on disk & shared by every proxy, in & out of
// process, & every run of doup. The least recently used responses are evicted once it holds more than its MaxSize.
//
// Several processes may use one cache dir at once (the host & any number of sidecar proxies, through a bind mount),
// so there's no database, only files that are each replaced atomically:
//
//   - `entries/<sha256 of the URL>.json`: the response's cache policy (headers included), status & body file. Its
//     mtime is when it was last used.
//   - `bodies/<random>`: a response body. A new one is written for every response stored, so replacing an entry never
//     changes a body someone may be reading.
//
// Races between processes are benign: the worst case is a response that's stored twice, or a body that's orphaned
// until the next sweep. Safe for concurrent use.
type ResponseCache struct {
	entries string
	bodies  string
	options CacheOptions
	// size is what this process thinks the cache holds, re-counted from disk whenever it's over MaxSize.
	size atomic.Uint64
}

// cacheEntry is what's in an entry file.
type cacheEntry struct {
	URL    string       `json:"url"`
	Status int          `json:"status"`
	Policy *cachePolicy `json:"policy"`
	Body   string       `json:"body"`
	Size   uint64       `json:"size"`
}

// CachedResponse is a response from the cache, its body already open so it can't vanish. The body must be closed.
type CachedResponse struct {
	Status int
	Header http.Header
	Body   *os.File
}

// StaleResponse is a cached response that must be revalidated, by sending the request upstream with its Conditional
// headers, see ResponseCache.Revalidated.
type StaleResponse struct {
	key   string
	entry cacheEntry
	// Conditional are the headers to revalidate it with, eg: `If-None-Match`.
	Conditional http.Header
}

// OpenResponseCache opens the cache in dir, creating it if need be, then removes leftovers & evicts what's over
// MaxSize.
func OpenResponseCache(dir string, options CacheOptions) (*ResponseCache, error) {
	cache := &ResponseCache{
		entries: filepath.Join(dir, "entries"),
		bodies:  filepath.Join(dir, "bodies"),
		options: options,
	}
	for _, sub := range []string{cache.entries, cache.bodies} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return nil, err
		}
	}
	cache.sweep()
	cache.evict(true)
	return cache, nil
}

// Lookup finds the cached response to req, which must be a GET with an absolute URL & the headers the plugin sent (ie:
// with placeholders rather than secrets). Returns the response when it may be used as is, or what's needed to
// revalidate it when it's stale, or neither.
func (c *ResponseCache) Lookup(req *http.Request) (*CachedResponse, *StaleResponse) {
	if req.Method != http.MethodGet {
		return nil, nil
	}
	url := req.URL.String()
	key := cacheKey(url)
	entry, ok := c.read(key)
	if !ok || entry.URL != url || !entry.Policy.matches(req) {
		return nil, nil
	}
	now := time.Now()
	if entry.Policy.fresh(req, now) {
		body := c.openBody(key, entry)
		if body == nil {
			return nil, nil
		}
		c.touch(key)
		return &CachedResponse{Status: entry.Status, Header: entry.Policy.responseHeader(now), Body: body}, nil
	}
	conditional := entry.Policy.conditional()
	if len(conditional) == 0 {
		return nil, nil
	}
	return nil, &StaleResponse{key: key, entry: entry, Conditional: conditional}
}

// Revalidated updates a stale entry with the answer to its revalidation, returning what to send the plugin when the
// stored response is still valid (a 304), nil when the answer must be used instead.
func (c *ResponseCache) Revalidated(
	stale *StaleResponse,
	req *http.Request,
	status int,
	header http.Header,
) *CachedResponse {
	header = header.Clone()
	header.Del("Set-Cookie")
	now := time.Now()
	entry := stale.entry
	policy, ok := entry.Policy.revalidated(req, status, header, now)
	if !ok {
		// The stored response can't be used anymore, forget it rather than revalidate it in vain every time.
		if current, ok := c.read(stale.key); ok && current.Body == entry.Body {
			_ = os.Remove(c.entryPath(stale.key))
			_ = os.Remove(filepath.Join(c.bodies, entry.Body))
		}
		return nil
	}
	body := c.openBody(stale.key, entry)
	if body == nil {
		return nil
	}
	entry.Policy = policy
	_ = c.writeEntry(stale.key, entry)
	return &CachedResponse{Status: entry.Status, Header: policy.responseHeader(now), Body: body}
}

// Store starts storing the response to req (see Lookup), nil when it may not be stored. The writer must be given the
// whole body & then finished, or aborted.
func (c *ResponseCache) Store(req *http.Request, status int, header http.Header) *CacheWriter {
	if req.Method != http.MethodGet || status != http.StatusOK {
		return nil
	}
	// Cookies are never replayed to another client. A response that sets one is only stored when it explicitly allows
	// caching, as it may be personalised otherwise. Some CDNs, eg: Cloudflare, add one to every response.
	header = header.Clone()
	cookie := header.Get("Set-Cookie") != ""
	header.Del("Set-Cookie")
	if cookie && !explicitlyCacheable(header) {
		return nil
	}
	now := time.Now()
	policy, ok := newCachePolicy(req, status, header, now)
	if !ok || (policy.timeToLive(now) == 0 && !policy.revalidatable()) {
		return nil
	}
	if length, err := strconv.ParseUint(header.Get("Content-Length"), 10, 64); err == nil &&
		length > c.options.MaxEntrySize {
		return nil
	}
	body := randomHex(16)
	file, err := os.Create(filepath.Join(c.bodies, body))
	if err != nil {
		return nil
	}
	url := req.URL.String()
	return &CacheWriter{
		cache: c,
		file:  file,
		key:   cacheKey(url),
		entry: &cacheEntry{URL: url, Status: status, Policy: policy, Body: body},
	}
}

// Stats is how many responses the cache holds & their total size.
func (c *ResponseCache) Stats() CacheStats {
	var stats CacheStats
	for _, entry := range c.scan() {
		stats.Entries++
		stats.Size += entry.size
	}
	return stats
}

// Clear removes every response.
func (c *ResponseCache) Clear() error {
	for _, dir := range []string{c.entries, c.bodies} {
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if err := os.Remove(filepath.Join(dir, file.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	c.size.Store(0)
	return nil
}

func (c *ResponseCache) entryPath(key string) string {
	return filepath.Join(c.entries, key+".json")
}

func (c *ResponseCache) read(key string) (cacheEntry, bool) {
	path := c.entryPath(key)
	data, err := os.ReadFile(path)
	if err != nil {
		return cacheEntry{}, false
	}
	var entry cacheEntry
	if err := json.Unmarshal(data, &entry); err != nil || entry.Policy == nil {
		// Written by an incompatible doup, or corrupt.
		_ = os.Remove(path)
		return cacheEntry{}, false
	}
	return entry, true
}

// writeEntry writes entry atomically, so a reader sees either the old or the new one.
func (c *ResponseCache) writeEntry(key string, entry cacheEntry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.entries, "."+key+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), c.entryPath(key))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// openBody opens an entry's body, forgetting the entry when its body has gone.
func (c *ResponseCache) openBody(key string, entry cacheEntry) *os.File {
	file, err := os.Open(filepath.Join(c.bodies, entry.Body))
	if err != nil {
		// Only if it still refers to that body, another process may have replaced it since.
		if current, ok := c.read(key); ok && current.Body == entry.Body {
			_ = os.Remove(c.entryPath(key))
		}
		return nil
	}
	return file
}

// touch marks an entry as just used.
func (c *ResponseCache) touch(key string) {
	now := time.Now()
	_ = os.Chtimes(c.entryPath(key), now, now)
}

func (c *ResponseCache) commit(key string, entry cacheEntry) error {
	old, hadOld := c.read(key)
	if err := c.writeEntry(key, entry); err != nil {
		return err
	}
	if hadOld && old.Body != entry.Body {
		_ = os.Remove(filepath.Join(c.bodies, old.Body))
	}
	c.size.Add(entry.Size)
	c.evict(false)
	return nil
}

type scannedEntry struct {
	key  string
	used time.Time
	size uint64
	body string
}

// scan finds every entry, with when it was last used.
func (c *ResponseCache) scan() []scannedEntry {
	files, err := os.ReadDir(c.entries)
	if err != nil {
		return nil
	}
	var entries []scannedEntry
	for _, file := range files {
		key, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || strings.HasPrefix(key, ".") {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		entry, ok := c.read(key)
		if !ok {
			continue
		}
		entries = append(entries, scannedEntry{key: key, used: info.ModTime(), size: entry.Size, body: entry.Body})
	}
	return entries
}

// evict removes the least recently used entries until the cache fits in MaxSize. Only counts what's on disk when this
// process thinks it's over, or when forced.
func (c *ResponseCache) evict(force bool) {
	limit := c.options.MaxSize
	if !force && c.size.Load() <= limit {
		return
	}
	entries := c.scan()
	var total uint64
	for _, entry := range entries {
		total += entry.size
	}
	slices.SortFunc(entries, func(a, b scannedEntry) int { return a.used.Compare(b.used) })
	for _, entry := range entries {
		if total <= limit {
			break
		}
		_ = os.Remove(c.entryPath(entry.key))
		_ = os.Remove(filepath.Join(c.bodies, entry.body))
		total -= entry.size
	}
	c.size.Store(total)
}

// sweep removes old bodies that no entry refers to (eg: from a proxy that stopped while storing a response) & the
// leftover temp files of entries that were being written.
func (c *ResponseCache) sweep() {
	referenced := map[string]bool{}
	for _, entry := range c.scan() {
		referenced[entry.body] = true
	}
	before := time.Now().Add(-sweepAge)
	old := func(file fs.DirEntry) bool {
		info, err := file.Info()
		return err == nil && info.ModTime().Before(before)
	}
	if files, err := os.ReadDir(c.bodies); err == nil {
		for _, file := range files {
			if !referenced[file.Name()] && old(file) {
				_ = os.Remove(filepath.Join(c.bodies, file.Name()))
			}
		}
	}
	if files, err := os.ReadDir(c.entries); err == nil {
		for _, file := range files {
			if strings.HasPrefix(file.Name(), ".") && old(file) {
				_ = os.Remove(filepath.Join(c.entries, file.Name()))
			}
		}
	}
}

// CacheWriter writes a response body to the cache as it's streamed to the plugin, abandoning it if it gets too large.
// Not safe for concurrent use.
type CacheWriter struct {
	cache *ResponseCache
	file  *os.File
	size  uint64
	key   string
	entry *cacheEntry
}

// Write appends a chunk of the body. It never fails, a write that does abandons the response instead.
func (w *CacheWriter) Write(chunk []byte) (int, error) {
	if w.file == nil {
		return len(chunk), nil
	}
	w.size += uint64(len(chunk))
	if w.size > w.cache.options.MaxEntrySize {
		w.Abort()
		return len(chunk), nil
	}
	if _, err := w.file.Write(chunk); err != nil {
		w.Abort()
	}
	return len(chunk), nil
}

// Finish adds the response to the cache, once the whole body has been written.
func (w *CacheWriter) Finish() {
	if w.file == nil {
		return
	}
	file, entry := w.file, *w.entry
	w.file, w.entry = nil, nil
	entry.Size = w.size
	err := errors.Join(file.Sync(), file.Close())
	if err == nil {
		err = w.cache.commit(w.key, entry)
	}
	if err != nil {
		_ = os.Remove(filepath.Join(w.cache.bodies, entry.Body))
	}
}

// Abort gives up on the response, eg: the plugin went away before it was all sent.
func (w *CacheWriter) Abort() {
	if w.file == nil {
		return
	}
	_ = w.file.Close()
	_ = os.Remove(filepath.Join(w.cache.bodies, w.entry.Body))
	w.file, w.entry = nil, nil
}

func cacheKey(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:])
}

func explicitlyCacheable(header http.Header) bool {
	for _, value := range header.Values("Cache-Control") {
		for directive := range strings.SplitSeq(value, ",") {
			name, _, _ := strings.Cut(strings.TrimSpace(directive), "=")
			switch strings.ToLower(name) {
			case "public", "s-maxage", "max-age":
				return true
			}
		}
	}
	return false
}
