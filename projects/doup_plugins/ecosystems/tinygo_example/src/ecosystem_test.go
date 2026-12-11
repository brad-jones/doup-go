package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-go/plugin-sync/types"
	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-plugins/tinygo-example/plugin"
)

func names(deps []plugin.Dependency) []string {
	result := make([]string, len(deps))
	for i, dep := range deps {
		result[i] = dep.Name + "@" + dep.CurrentVersion
	}
	return result
}

func TestDiscoverDepsReturnsTheMockedDeps(t *testing.T) {
	var e Ecosystem
	require.NoError(t, e.Configure(`{}`))
	deps, err := e.DiscoverDeps()
	require.NoError(t, err)
	assert.Equal(t, []string{"is-even@0.1.0", "left-pad@1.0.0"}, names(deps))
	assert.Equal(t, "^0.1.0", deps[0].Occurrences.Slice()[0].CurrentVersion)
}

func TestTheConfigReplacesTheMockedDeps(t *testing.T) {
	var e Ecosystem
	require.NoError(t, e.Configure(`{"tinygo_example_mock_deps": {"left-pad": "1.3.0"}}`))
	deps, err := e.DiscoverDeps()
	require.NoError(t, err)
	assert.Equal(t, []string{"left-pad@1.3.0"}, names(deps))
}

func TestLookupVersions(t *testing.T) {
	var e Ecosystem
	lookup := func(name, current string) *plugin.Versions {
		versions, err := e.LookupVersions(plugin.Dependency{Name: name, CurrentVersion: current})
		require.NoError(t, err)
		return versions
	}

	isEven := lookup("is-even", "0.1.0")
	require.NotNil(t, isEven)
	assert.Equal(t, "0.1.2", isEven.Next)
	assert.Equal(t, "1.0.0", *isEven.Latest.Some())

	assert.Nil(t, lookup("left-pad", "1.3.0"), "already up to date")
	assert.Nil(t, lookup("unknown", "1.0.0"), "missing from the registry")
}

func TestTheRestIsUnsupported(t *testing.T) {
	var e Ecosystem
	_, err := e.FetchReleaseNotes(plugin.Dependency{}, "1.0.0")
	assert.Equal(t, types.ErrorKindUnsupported, ToGuestError(err).Kind)
	assert.Equal(t, types.ErrorKindUnsupported, ToGuestError(e.ApplyUpdates(plugin.Dependency{}, "1.0.0")).Kind)
}
