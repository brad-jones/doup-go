package src

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/doup_go_plugin_types"
	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/wit_world"
)

func names(deps []wit_world.Dependency) []string {
	result := make([]string, len(deps))
	for i, dep := range deps {
		result[i] = dep.Name + "@" + dep.CurrentVersion
	}
	return result
}

func TestDiscoverDepsReturnsTheMockedDeps(t *testing.T) {
	e := NewEcosystem()
	require.NoError(t, e.Configure(`{}`))
	deps, err := e.DiscoverDeps()
	require.NoError(t, err)
	assert.Equal(t, []string{"is-even@0.1.0", "left-pad@1.0.0"}, names(deps))
	assert.Equal(t, "^0.1.0", deps[0].Occurrences[0].CurrentVersion)
}

func TestTheConfigReplacesTheMockedDeps(t *testing.T) {
	e := NewEcosystem()
	require.NoError(t, e.Configure(`{"componentize_go_example_mock_deps": {"left-pad": "1.3.0"}}`))
	deps, err := e.DiscoverDeps()
	require.NoError(t, err)
	assert.Equal(t, []string{"left-pad@1.3.0"}, names(deps))
}

func TestLookupVersions(t *testing.T) {
	e := NewEcosystem()
	lookup := func(name, current string) *wit_world.Versions {
		versions, err := e.LookupVersions(wit_world.Dependency{Name: name, CurrentVersion: current})
		require.NoError(t, err)
		return versions
	}

	isEven := lookup("is-even", "0.1.0")
	require.NotNil(t, isEven)
	assert.Equal(t, "0.1.2", isEven.Next)
	assert.Equal(t, "1.0.0", isEven.Latest.Some())

	leftPad := lookup("left-pad", "1.0.0")
	require.NotNil(t, leftPad, "from the other mirror")
	assert.Equal(t, "1.3.0", leftPad.Next)
	assert.True(t, leftPad.Latest.IsNone())

	assert.Nil(t, lookup("left-pad", "1.3.0"), "already up to date")
	assert.Nil(t, lookup("unknown", "1.0.0"), "missing from every mirror")
}

func TestTheMirrorsAreAskedAtOnce(t *testing.T) {
	var asked sync.WaitGroup
	asked.Add(3)
	mirror := func(versions *wit_world.Versions) Mirror {
		return func(string) (wit_world.Versions, bool) {
			// Only answers once every mirror has been asked, so asking them one at a time would never return.
			asked.Done()
			asked.Wait()
			if versions == nil {
				return wit_world.Versions{}, false
			}
			return *versions, true
		}
	}
	e := &Ecosystem{mirrors: []Mirror{mirror(nil), mirror(&wit_world.Versions{Next: "2.0.0"}), mirror(nil)}}

	found := make(chan *wit_world.Versions, 1)
	go func() {
		versions, err := e.LookupVersions(wit_world.Dependency{Name: "left-pad", CurrentVersion: "1.0.0"})
		assert.NoError(t, err)
		found <- versions
	}()
	select {
	case versions := <-found:
		require.NotNil(t, versions)
		assert.Equal(t, "2.0.0", versions.Next)
	case <-time.After(10 * time.Second):
		t.Fatal("the mirrors weren't asked at once")
	}
}

func TestTheRestIsUnsupported(t *testing.T) {
	e := NewEcosystem()
	_, err := e.FetchReleaseNotes(wit_world.Dependency{}, "1.0.0")
	assert.Equal(t, doup_go_plugin_types.ErrorKind_Unsupported, ToGuestError(err).Kind)
	assert.Equal(
		t,
		doup_go_plugin_types.ErrorKind_Unsupported,
		ToGuestError(e.ApplyUpdates(wit_world.Dependency{}, "1.0.0")).Kind,
	)
}
