// Package tests loads the built plugin (bin/plugin.wasm) in doup_host, to check that what MoonBit & wit-bindgen build
// is a doup ecosystem plugin & that its exports reach the host. The mocked behaviour itself is unit tested in ../src.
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
	_, err := load(t, map[string]any{"moonbit_example_mock_deps": []string{"not", "a", "map"}})
	var configureErr *douphost.ConfigureError
	require.ErrorAs(t, err, &configureErr)
	var guestErr *douphost.GuestError
	require.ErrorAs(t, err, &guestErr)
	assert.Equal(t, douphost.ErrorKindInvalidConfig, guestErr.Kind)
	assert.Contains(t, guestErr.Message, "moonbit_example_mock_deps")
}

func TestTheExportsReachTheHost(t *testing.T) {
	// Non-ASCII, as MoonBit's strings are UTF-16 (the component's string-encoding) where the host's are UTF-8.
	plugin, err := load(t, map[string]any{
		"moonbit_example_mock_deps": map[string]string{"is-even": "0.1.0", "left-pad": "1.0.0", "émoji-🦀": "2.0.0"},
	})
	require.NoError(t, err)

	deps, err := plugin.DiscoverDeps(t.Context(), t.TempDir())
	require.NoError(t, err)
	require.Len(t, deps, 3)
	assert.Equal(t, "is-even", deps[0].Name)
	assert.Equal(t, "0.1.0", deps[0].CurrentVersion)
	assert.Equal(t, "émoji-🦀", deps[2].Name)
	require.Len(t, deps[2].Occurrences, 1)
	assert.Equal(t, "package.json", deps[2].Occurrences[0].ManifestPath)
	assert.Equal(t, "^2.0.0", deps[2].Occurrences[0].CurrentVersion)

	// Each from a different mirror, all asked at once.
	versions, err := plugin.LookupVersions(t.Context(), deps[0])
	require.NoError(t, err)
	require.NotNil(t, versions)
	assert.Equal(t, "0.1.2", versions.Next)
	require.NotNil(t, versions.Latest)
	assert.Equal(t, "1.0.0", *versions.Latest)
	leftPad, err := plugin.LookupVersions(t.Context(), deps[1])
	require.NoError(t, err)
	require.NotNil(t, leftPad)
	assert.Equal(t, "1.3.0", leftPad.Next)
	assert.Nil(t, leftPad.Latest)
	unknown, err := plugin.LookupVersions(t.Context(), deps[2])
	require.NoError(t, err)
	assert.Nil(t, unknown, "no mirror knows it")

	_, err = plugin.FetchReleaseNotes(t.Context(), deps[0], versions.Next)
	assert.True(t, douphost.IsUnsupported(err), "%v", err)

	err = plugin.ApplyUpdates(t.Context(), t.TempDir(), deps[0], versions.Next)
	assert.True(t, douphost.IsUnsupported(err), "%v", err)
	var callErr *douphost.GuestCallError
	assert.True(t, errors.As(err, &callErr), "%v", err)
}
