package tests

import (
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/require"
)

// benchCrates is every crate in the Rust doup's Cargo.lock, the same list as the Zig port's benchmark.
//
//go:embed support/bench_crates.txt
var benchCrates string

// indexURLs is the crates.io sparse index URL of every crate in benchCrates.
func indexURLs() []string {
	var urls []string
	for line := range strings.Lines(benchCrates) {
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		var path string
		switch len(name) {
		case 1:
			path = "1/" + name
		case 2:
			path = "2/" + name
		case 3:
			path = "3/" + name[:1] + "/" + name
		default:
			path = name[:2] + "/" + name[2:4] + "/" + name
		}
		urls = append(urls, "https://index.crates.io/"+path)
	}
	return urls
}

// benchLogs collects every request's duration & cache status.
type benchLogs struct {
	mu        sync.Mutex
	durations []float64
	statuses  []doupproxy.CacheStatus
	failures  []string
}

func (l *benchLogs) sink(entry doupproxy.LogEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry.Decision != doupproxy.DecisionAllowed {
		reason := ""
		if entry.Reason != nil {
			reason = *entry.Reason
		}
		l.failures = append(l.failures, entry.URL+": "+reason)
	}
	l.durations = append(l.durations, entry.DurationMS)
	l.statuses = append(l.statuses, entry.Cache)
}

func (l *benchLogs) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.durations, l.statuses = nil, nil
}

// benchRun fetches every URL through session, concurrency at a time, & prints a line in the same format as the Rust &
// Zig benchmarks.
func benchRun(t *testing.T, name string, session *doupproxy.Session, logs *benchLogs, urls []string, concurrency int) {
	t.Helper()
	logs.clear()
	var next atomic.Int64
	var wg sync.WaitGroup
	started := time.Now()
	for range concurrency {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(urls) {
					return
				}
				if err := benchFetch(t, session, urls[i]); err != nil {
					t.Errorf("%s: %v", urls[i], err)
				}
			}
		})
	}
	wg.Wait()
	wall := time.Since(started)

	logs.mu.Lock()
	defer logs.mu.Unlock()
	durations := slices.Sorted(slices.Values(logs.durations))
	pick := func(q float64) float64 {
		if len(durations) == 0 {
			return 0
		}
		return durations[int(float64(len(durations)-1)*q)]
	}
	counts := map[doupproxy.CacheStatus]int{}
	for _, status := range logs.statuses {
		counts[status]++
	}
	fmt.Printf("%-28s n=%-4d wall=%7.2fs p50=%6.1fms p90=%6.1fms max=%6.1fms hit=%d revalidated=%d miss=%d bypass=%d\n",
		name, len(durations), wall.Seconds(), pick(0.5), pick(0.9), pick(1),
		counts[doupproxy.CacheHit], counts[doupproxy.CacheRevalidated], counts[doupproxy.CacheMiss],
		counts[doupproxy.CacheBypass])
}

func benchFetch(t *testing.T, session *doupproxy.Session, target string) error {
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	dest, _ := doupproxy.TargetFromURL(u)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := session.Send(dest, req, doupproxy.DefaultTimeouts())
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	// 404s are fine, eg: crates from git. Reading to the end is what stores a response in the cache.
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func benchSession(t *testing.T, cache *doupproxy.ResponseCache, logs *benchLogs) *doupproxy.Session {
	t.Helper()
	session, err := doupproxy.NewSession(
		doupproxy.SessionSpec{ID: "bench", Cache: cache != nil},
		doupproxy.SessionOptions{Cache: cache, Log: logs.sink},
	)
	require.NoError(t, err)
	return session
}

// TestBenchInProcessSessionAgainstTheCratesIOIndex benchmarks the in process proxy (what WASM plugins' requests go
// through) against the real crates.io sparse index, with & without the response cache. A port of the Rust crate's
// `tests/bench.rs`, & like the Zig port's `tests/bench_test.zig`, so their results compare.
//
// Needs the network, so it's skipped unless DOUP_BENCH=1, see `task bench:proxy`. DOUP_BENCH_CONCURRENCY (default 8)
// sets how many requests are in flight at once.
func TestBenchInProcessSessionAgainstTheCratesIOIndex(t *testing.T) {
	if os.Getenv("DOUP_BENCH") != "1" {
		t.Skip("needs the network, set DOUP_BENCH=1 to run, see `task bench:proxy`")
	}
	concurrency, err := strconv.Atoi(os.Getenv("DOUP_BENCH_CONCURRENCY"))
	if err != nil || concurrency < 1 {
		concurrency = 8
	}
	urls := indexURLs()
	fmt.Printf("\n%d index files, %d at a time\n", len(urls), concurrency)
	logs := &benchLogs{}

	uncached := benchSession(t, nil, logs)
	benchRun(t, "no cache, 1st", uncached, logs, urls, concurrency)
	benchRun(t, "no cache, 2nd (same session)", uncached, logs, urls, concurrency)

	cache, err := doupproxy.OpenResponseCache(t.TempDir(), doupproxy.DefaultCacheOptions())
	require.NoError(t, err)
	cached := benchSession(t, cache, logs)
	benchRun(t, "cold cache", cached, logs, urls, concurrency)
	benchRun(t, "warm cache", cached, logs, urls, concurrency)
	// A new session, as every run of doup gets, on the same cache.
	fresh := benchSession(t, cache, logs)
	benchRun(t, "warm cache, new session", fresh, logs, urls, concurrency)

	require.Empty(t, logs.failures)
}
