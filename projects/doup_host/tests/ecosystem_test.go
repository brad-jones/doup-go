package tests

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
)

func TestPluginsThatRejectTheirConfigFailToLoad(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		plugin := doupconfig.DoupRepoPlugin{Use: fixture(t, f.ecosystem), With: map[string]any{"reject": true}}
		_, err := h.host.LoadEcosystemPlugin(t.Context(), plugin, douphost.NewModuleResolver(nil), nil)

		var configure *douphost.ConfigureError
		require.ErrorAs(t, err, &configure)
		assert.Equal(t, douphost.ErrorKindInvalidConfig, configure.Err.Kind)
		assert.Equal(t, "rejected by the probe", configure.Err.Message)
		assert.Equal(t, []string{"first cause", "second cause"}, configure.Err.Causes)
	})
}

func TestConfigureHasNoIO(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		probe := h.ecosystem(t, f, map[string]any{"probe_io": true}, nil)
		// A call specific session, so /workspace is mounted while configure runs.
		deps, err := probe.DiscoverDeps(t.Context(), workspace(t, "a=1"))
		require.NoError(t, err)
		assert.Equal(t, "a", deps[0].Name)
		assert.NotContains(t, h.stdout.String(), "configure")
	})
}

func TestDiscoverDepsSeesAReadOnlyWorkspace(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		ws := workspace(t, "a=1", "b=2")
		deps, err := h.ecosystem(t, f, nil, nil).DiscoverDeps(t.Context(), ws)
		require.NoError(t, err)

		versions := map[string]string{}
		for _, dep := range deps {
			versions[dep.Name] = dep.CurrentVersion
		}
		assert.Equal(t, map[string]string{"a": "1", "b": "2", "write-probe": "denied"}, versions)
		assert.NoFileExists(t, filepath.Join(ws, ".write-probe"))
	})
}

func TestLookupVersionsGoesThroughThePluginsNetwork(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	t.Cleanup(server.Close)
	lookup := func(t *testing.T, probe *douphost.EcosystemPlugin, url string) (*douphost.Versions, error) {
		return probe.LookupVersions(
			t.Context(),
			douphost.Dependency{Name: "a", Registry: &url, CurrentVersion: placeholder},
		)
	}

	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)

		t.Run("none", func(t *testing.T) {
			_, err := lookup(t, h.ecosystem(t, f, nil, douphost.NoNetwork()), server.URL)
			var guest *douphost.GuestCallError
			require.ErrorAs(t, err, &guest)
			assert.Equal(t, douphost.ErrorKindHTTP, guest.Err.Kind)
		})

		t.Run("direct", func(t *testing.T) {
			versions, err := lookup(t, h.ecosystem(t, f, nil, network(t, doupconfig.NetworkDirect)), server.URL)
			require.NoError(t, err)
			assert.Equal(t, "200", versions.Next)
			assert.Equal(t, "Bearer "+placeholder, *versions.Latest)
		})

		t.Run("proxied", func(t *testing.T) {
			probe := h.ecosystem(t, f, nil, network(t, doupconfig.NetworkProxied, "127.0.0.1"))
			versions, err := lookup(t, probe, server.URL)
			require.NoError(t, err)
			assert.Equal(t, "200", versions.Next)
			assert.Equal(t, "Bearer real", *versions.Latest)

			// Not 127.0.0.1, which the secret's hosts make trusted.
			versions, err = lookup(t, probe, "http://127.0.0.2:1/")
			require.NoError(t, err)
			assert.Equal(t, "403", versions.Next)
			assert.Contains(t, *versions.Latest, "doup proxy: ")
		})
	})
}

func TestPluginsReachTheHostsStdio(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		notes, err := h.ecosystem(t, f, nil, nil).FetchReleaseNotes(t.Context(), douphost.Dependency{Name: "a"}, "stdio")
		require.NoError(t, err)
		require.Len(t, notes, 1)
		assert.Equal(t, "host-"+douphost.Version(), notes[0].Body)
		assert.Equal(t, "probe stdout\n", h.stdout.String())
		assert.Equal(t, "probe stderr\n", h.stderr.String())
	})
}

func TestGuestErrorsAndTraps(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		probe := h.ecosystem(t, f, nil, nil)

		_, err := probe.FetchReleaseNotes(t.Context(), douphost.Dependency{Name: "a"}, "unsupported")
		assert.True(t, douphost.IsUnsupported(err), "%v", err)

		_, err = probe.FetchReleaseNotes(t.Context(), douphost.Dependency{Name: "a"}, "trap")
		var trap *douphost.TrapError
		require.ErrorAs(t, err, &trap)
		assert.Equal(t, "fetch-release-notes", trap.Export)

		// Every call gets an instance of its own, so a trap doesn't affect the next.
		_, err = probe.FetchReleaseNotes(t.Context(), douphost.Dependency{Name: "a"}, "1.0.0")
		require.NoError(t, err)
	})
}

func TestApplyUpdatesWritesTheWorkspace(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		ws := workspace(t)
		require.NoError(t, h.ecosystem(t, f, nil, nil).ApplyUpdates(t.Context(), ws, douphost.Dependency{Name: "a"}, "2"))
		content, err := os.ReadFile(filepath.Join(ws, "a"))
		require.NoError(t, err)
		assert.Equal(t, "2", string(content))
	})
}

func TestRunsNeedAContainerEngine(t *testing.T) {
	eachFlavour(t, func(t *testing.T, f flavour) {
		h := newHarness(t, nil)
		registry := image
		err := h.ecosystem(t, f, nil, nil).ApplyUpdates(t.Context(), workspace(t),
			douphost.Dependency{Name: "a", Registry: &registry, CurrentVersion: "true"}, "2")
		var guest *douphost.GuestCallError
		require.ErrorAs(t, err, &guest)
		assert.Equal(t, douphost.ErrorKindContainer, guest.Err.Kind)
		require.Len(t, guest.Err.Causes, 1)
		assert.Contains(t, guest.Err.Causes[0], "runtime: no container engine")
	})
}

func TestOnlyPluginsOfTheRightWorldLoad(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.host.NewEcosystemPlugin(doupconfig.DoupRepoPlugin{Use: "platform"},
		douphost.ResolvedModule{Path: fixture(t, "platform-p3")}, nil)
	var load *douphost.LoadError
	require.ErrorAs(t, err, &load)
	assert.Contains(t, load.Error(), "not a doup ecosystem plugin")

	notWasm := filepath.Join(t.TempDir(), "not.wasm")
	require.NoError(t, os.WriteFile(notWasm, []byte("hello"), 0o644))
	_, err = h.host.NewPlatformPlugin(doupconfig.DoupRepoPlugin{Use: "not"}, douphost.ResolvedModule{Path: notWasm}, nil)
	require.ErrorAs(t, err, &load)
}

func TestAClosedHostRunsNothing(t *testing.T) {
	h := newHarness(t, nil)
	probe := h.ecosystem(t, flavours[0], nil, nil)
	require.NoError(t, h.host.Close(t.Context()))
	_, err := probe.DiscoverDeps(t.Context(), workspace(t))
	require.ErrorIs(t, err, douphost.ErrClosed)
}

func TestAClosedPluginRunsNothing(t *testing.T) {
	h := newHarness(t, nil)
	plugin := doupconfig.DoupRepoPlugin{Use: fixture(t, flavours[0].ecosystem)}
	probe, err := h.host.LoadEcosystemPlugin(t.Context(), plugin, douphost.NewModuleResolver(nil), nil)
	require.NoError(t, err)
	require.NoError(t, probe.Close(t.Context()))

	_, err = probe.DiscoverDeps(t.Context(), workspace(t))
	require.ErrorIs(t, err, douphost.ErrClosed)
	err = probe.ApplyUpdates(t.Context(), workspace(t), douphost.Dependency{Name: "a"}, "2")
	require.ErrorIs(t, err, douphost.ErrClosed)
}
