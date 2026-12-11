package tests

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
)

// benchImage has cargo, for the benchmark's `cargo update`.
const benchImage = "docker.io/library/rust:slim"

// cargoScript resolves the workspace against the crates.io sparse index, through the proxy when there is one.
const cargoScript = `set -eu
export CARGO_HOME=/container-cache/cargo-home
if [ -n "${SSL_CERT_FILE:-}" ]; then export CARGO_HTTP_CAINFO="$SSL_CERT_FILE"; fi
cargo update --workspace --dry-run
`

// TestBenchCargoThroughTheSidecar benchmarks the sidecar proxy against no proxy at all, with what a cargo plugin
// really does: resolving a workspace (the Rust probes' own) against the crates.io sparse index, with a cold & a warm
// CARGO_HOME & response cache. A port of the Rust host's bench_cargo_through_the_sidecar. It needs the network & the
// proxy's image, so it only runs with DOUP_BENCH=1, see `task bench:host`.
func TestBenchCargoThroughTheSidecar(t *testing.T) {
	if os.Getenv("DOUP_BENCH") == "" {
		t.Skip("DOUP_BENCH is unset, see `task bench:host`")
	}
	proxyImage := os.Getenv("DOUP_TEST_PROXY_IMAGE")
	require.NotEmpty(t, proxyImage, "DOUP_TEST_PROXY_IMAGE is unset, see `task bench:host`")
	engine := connect(t)
	h := newHarness(t, engine)
	proxyCache := t.TempDir()

	network := func(mode doupconfig.NetworkMode, cache bool) *douphost.PluginNetwork {
		options := douphost.ProxyOptions{Image: proxyImage, CacheDir: proxyCache}
		if cache {
			defaults := doupproxy.DefaultCacheOptions()
			options.Cache = &defaults
		}
		plugin := &doupconfig.ResolvedPlugin{
			Plugin:  doupconfig.DoupRepoPlugin{Use: "bench"},
			Network: doupconfig.NetworkAccess{Mode: mode, Proxy: &doupconfig.ResolvedNetwork{Cache: cache}},
		}
		result, err := douphost.NewPluginNetwork("bench", plugin, douphost.NewProxySettings(options))
		require.NoError(t, err)
		return result
	}
	// A plugin's /container-cache (so CARGO_HOME) lasts as long as the plugin, a new one is cold.
	plugin := func(network *douphost.PluginNetwork) *douphost.EcosystemPlugin {
		module := douphost.ResolvedModule{Path: fixture(t, "ecosystem-p3")}
		loaded, err := h.host.NewEcosystemPlugin(doupconfig.DoupRepoPlugin{Use: "bench"}, module, network)
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close(t.Context()) })
		return loaded
	}
	timed := func(name string, probe *douphost.EcosystemPlugin, script string) {
		registry := benchImage
		started := time.Now()
		err := probe.ApplyUpdates(t.Context(), cargoWorkspace(t), douphost.Dependency{
			Name: "bench", Registry: &registry, CurrentVersion: script,
		}, "0")
		status := ""
		if err != nil {
			status = "FAILED: " + err.Error()
		}
		fmt.Printf("%-44s %7.2fs %s\n", name, time.Since(started).Seconds(), status)
	}

	// Pulls the images, so they aren't part of any timing.
	timed("pull", plugin(network(doupconfig.NetworkProxied, false)), "true")

	timed("start & stop only, direct", plugin(network(doupconfig.NetworkDirect, false)), "true")
	timed("start & stop only, proxied", plugin(network(doupconfig.NetworkProxied, true)), "true")

	direct := plugin(network(doupconfig.NetworkDirect, false))
	timed("direct, cold cargo", direct, cargoScript)
	timed("direct, warm cargo", direct, cargoScript)

	noCache := plugin(network(doupconfig.NetworkProxied, false))
	timed("proxied, no cache, cold cargo", noCache, cargoScript)
	timed("proxied, no cache, warm cargo", noCache, cargoScript)

	cached := plugin(network(doupconfig.NetworkProxied, true))
	timed("proxied, cold cache, cold cargo", cached, cargoScript)
	timed("proxied, warm cache, warm cargo", cached, cargoScript)
	timed("proxied, warm cache, cold cargo", plugin(network(doupconfig.NetworkProxied, true)), cargoScript)
}

// cargoWorkspace is a copy of the Rust probes' cargo workspace, as the probe writes to its workspace.
func cargoWorkspace(t *testing.T) string {
	t.Helper()
	src, dst := filepath.Join("fixtures", "rust"), t.TempDir()
	require.NoError(t, filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || entry.IsDir() {
			return err
		}
		if !strings.HasSuffix(rel, ".toml") && !strings.HasSuffix(rel, ".lock") && !strings.HasSuffix(rel, ".rs") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		require.NoError(t, os.MkdirAll(filepath.Join(dst, filepath.Dir(rel)), 0o755))
		return os.WriteFile(filepath.Join(dst, rel), content, 0o644)
	}))
	return dst
}
