// Package tests loads the built plugin (bin/plugin.wasm) in doup_host, to check that what componentize-go builds is a
// doup ecosystem plugin & that its exports reach the host. The mocked behaviour itself is unit tested in ../src.
package tests

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	douphost "github.com/brad-jones/doup-go/projects/doup_host"
)

// load loads the built plugin, configured with with, closed (with its Host) once the test is done.
func load(t *testing.T, with map[string]any) (*douphost.EcosystemPlugin, error) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("..", "bin", "plugin.wasm"))
	require.NoError(t, err)
	require.FileExists(t, path, "build the plugin with `task build:plugins`")

	host := douphost.New(t.Context(), douphost.Options{})
	t.Cleanup(func() { require.NoError(t, host.Close(context.Background())) })
	plugin := doupconfig.DoupRepoPlugin{Use: path, With: with}
	loaded, err := host.LoadEcosystemPlugin(t.Context(), plugin, douphost.NewModuleResolver(nil), douphost.NoNetwork())
	if err == nil {
		t.Cleanup(func() { require.NoError(t, loaded.Close(context.Background())) })
	}
	return loaded, err
}

func TestAnInvalidConfigFailsToLoad(t *testing.T) {
	_, err := load(t, map[string]any{"componentize_go_example_mock_deps": []string{"not", "a", "map"}})
	var configureErr *douphost.ConfigureError
	require.ErrorAs(t, err, &configureErr)
	var guestErr *douphost.GuestError
	require.ErrorAs(t, err, &guestErr)
	assert.Equal(t, douphost.ErrorKindInvalidConfig, guestErr.Kind)
}

func TestTheExportsReachTheHost(t *testing.T) {
	plugin, err := load(t, map[string]any{
		"componentize_go_example_mock_deps": map[string]string{"is-even": "0.1.0", "left-pad": "1.0.0"},
	})
	require.NoError(t, err)

	// With the workspace mounted, as Go's runtime checks it before configure, see doup_host's gate.
	deps, err := plugin.DiscoverDeps(t.Context(), t.TempDir())
	require.NoError(t, err)
	require.Len(t, deps, 2)
	assert.Equal(t, "is-even", deps[0].Name)
	assert.Equal(t, "0.1.0", deps[0].CurrentVersion)

	// Each from a different mirror, both asked at once.
	versions, err := plugin.LookupVersions(t.Context(), deps[0])
	require.NoError(t, err)
	require.NotNil(t, versions)
	assert.Equal(t, "0.1.2", versions.Next)
	leftPad, err := plugin.LookupVersions(t.Context(), deps[1])
	require.NoError(t, err)
	require.NotNil(t, leftPad)
	assert.Equal(t, "1.3.0", leftPad.Next)

	_, err = plugin.FetchReleaseNotes(t.Context(), deps[0], versions.Next)
	assert.True(t, douphost.IsUnsupported(err), "%v", err)

	err = plugin.ApplyUpdates(t.Context(), t.TempDir(), deps[0], versions.Next)
	assert.True(t, douphost.IsUnsupported(err), "%v", err)
	var callErr *douphost.GuestCallError
	assert.True(t, errors.As(err, &callErr), "%v", err)
}
