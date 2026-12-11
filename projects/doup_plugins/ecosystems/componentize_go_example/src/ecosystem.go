package src

import (
	"maps"
	"slices"

	witTypes "go.bytecodealliance.org/pkg/wit/types"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/wit_world"
)

// mockDeps are what discover-deps finds when the config doesn't say otherwise, name to version.
var mockDeps = map[string]string{"left-pad": "1.0.0", "is-even": "0.1.0"}

// Mirror looks a dependency up in one mirror of the registry: its versions, & whether the mirror knows it at all.
//
// The mirrors are mocked. A real plugin would make each lookup an HTTP request (through wasi:http@0.3), & as
// LookupVersions asks every mirror in a goroutine of its own, those requests would be in flight at once: under WASI
// 0.3 a goroutine blocked on an async import lets the others run.
type Mirror func(name string) (wit_world.Versions, bool)

// mockMirror is a Mirror of the mocked registry, name to versions.
func mockMirror(registry map[string]wit_world.Versions) Mirror {
	return func(name string) (wit_world.Versions, bool) {
		versions, ok := registry[name]
		return versions, ok
	}
}

// mockMirrors are the mirrors lookup-versions asks, each knowing part of the mocked registry. A dependency none of
// them know is up to date.
var mockMirrors = []Mirror{
	mockMirror(map[string]wit_world.Versions{"left-pad": {Next: "1.3.0"}}),
	mockMirror(map[string]wit_world.Versions{"is-even": {Next: "0.1.2", Latest: witTypes.Some("1.0.0")}}),
}

// Ecosystem is the plugin's state, kept by an instance between its exports. It mocks an ecosystem rather than reading
// the workspace or a registry.
type Ecosystem struct {
	config  Config
	mirrors []Mirror
}

// NewEcosystem is an Ecosystem of the mocked registry's mirrors.
func NewEcosystem() *Ecosystem {
	return &Ecosystem{mirrors: mockMirrors}
}

// Configure keeps the plugin's config, see ParseConfig.
func (e *Ecosystem) Configure(raw string) error {
	config, err := ParseConfig(raw)
	if err != nil {
		return err
	}
	e.config = config
	return nil
}

// DiscoverDeps returns the mocked dependencies, sorted by name, each declared once in package.json.
func (e *Ecosystem) DiscoverDeps() ([]wit_world.Dependency, error) {
	deps := mockDeps
	if e.config.MockDeps != nil {
		deps = e.config.MockDeps
	}
	result := make([]wit_world.Dependency, 0, len(deps))
	for _, name := range slices.Sorted(maps.Keys(deps)) {
		version := deps[name]
		result = append(result, wit_world.Dependency{
			Name: name,
			Occurrences: []wit_world.Occurrence{{
				ManifestPath:   "package.json",
				CurrentVersion: "^" + version,
			}},
			CurrentVersion: version,
		})
	}
	return result, nil
}

// LookupVersions asks every mirror at once, each in a goroutine of its own, & returns the versions of the first that
// knows dependency, or nil when it's up to date (no mirror knows it, or it's already at the next version).
func (e *Ecosystem) LookupVersions(dependency wit_world.Dependency) (*wit_world.Versions, error) {
	// Buffered, so the mirrors still being asked once an answer's found don't leak.
	answers := make(chan *wit_world.Versions, len(e.mirrors))
	for _, mirror := range e.mirrors {
		go func() {
			if versions, ok := mirror(dependency.Name); ok {
				answers <- &versions
				return
			}
			answers <- nil
		}()
	}
	for range e.mirrors {
		versions := <-answers
		if versions == nil {
			continue
		}
		if versions.Next == dependency.CurrentVersion {
			return nil, nil
		}
		return versions, nil
	}
	return nil, nil
}

// FetchReleaseNotes is optional & not implemented.
func (e *Ecosystem) FetchReleaseNotes(wit_world.Dependency, string) ([]wit_world.ReleaseNote, error) {
	return nil, Unsupported("fetch-release-notes")
}

// ApplyUpdates is not implemented.
func (e *Ecosystem) ApplyUpdates(wit_world.Dependency, string) error {
	return Unsupported("apply-updates")
}
