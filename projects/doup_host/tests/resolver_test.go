package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// TestLockedPackagesAreDownloadedAndRun publishes a probe to a local registry, locks it as `doup lock` would & loads
// it by its package reference.
func TestLockedPackagesAreDownloadedAndRun(t *testing.T) {
	registry := t.TempDir()
	wasm, err := os.ReadFile(fixture(t, "ecosystem-p3"))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(registry, "test", "probe"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(registry, "test", "probe", "0.1.0.wasm"), wasm, 0o644))

	config, err := doupwkg.ParseConfig(fmt.Appendf(nil, `
		[namespace_registries]
		test = "local.test"

		[registry."local.test"]
		default = "local"

		[registry."local.test".local]
		root = %q
	`, registry))
	require.NoError(t, err)
	packages := doupwkg.NewClient(doupwkg.Options{Config: config, CacheDir: t.TempDir()})

	plugin := doupconfig.DoupRepoPlugin{Use: "test:probe@^0.1"}
	reference, err := plugin.Reference()
	require.NoError(t, err)
	spec := *reference.Package
	release, err := packages.Lock(t.Context(), doupwkg.Package{Name: spec.Name, Requirement: spec.Requirement})
	require.NoError(t, err)
	assert.True(t, release.Version.Equal(semver.MustParse("0.1.0")))

	h := newHarness(t, nil)
	resolver := douphost.NewModuleResolver(packages)
	_, err = h.host.LoadEcosystemPlugin(t.Context(), plugin, resolver, nil)
	var notLocked *douphost.NotLockedError
	require.ErrorAs(t, err, &notLocked)

	lock, err := doupconfig.ParseLock([]byte("version = 1\n"))
	require.NoError(t, err)
	lock.Insert(spec, doupconfig.LockedVersion{
		Requirement: spec.Requirement, Version: release.Version, Digest: release.Digest, Size: release.Size,
	})
	probe, err := h.host.LoadEcosystemPlugin(t.Context(), plugin, resolver.WithLock(lock, "doup.lock"), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, probe.Close(t.Context())) })
	assert.Equal(t, release.Digest, probe.Digest())

	deps, err := probe.DiscoverDeps(t.Context(), workspace(t, "a=1"))
	require.NoError(t, err)
	assert.Equal(t, "a", deps[0].Name)

	// What's locked is what runs: a digest that doesn't match is refused.
	lock.Insert(spec, doupconfig.LockedVersion{
		Requirement: spec.Requirement,
		Version:     release.Version,
		Digest:      "sha256:" + fmt.Sprintf("%064d", 0),
		Size:        release.Size,
	})
	_, err = h.host.LoadEcosystemPlugin(t.Context(), plugin, resolver.WithLock(lock, "doup.lock"), nil)
	var packageErr *douphost.PackageError
	require.ErrorAs(t, err, &packageErr)
}
