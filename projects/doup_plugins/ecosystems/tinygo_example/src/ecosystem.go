package src

import (
	"maps"
	"slices"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-plugins/tinygo-example/plugin"
)

// mockDeps are what discover-deps finds when the config doesn't say otherwise, name to version.
var mockDeps = map[string]string{"left-pad": "1.0.0", "is-even": "0.1.0"}

// mockRegistry is what lookup-versions finds, name to versions. A dependency missing from it is up to date.
var mockRegistry = map[string]plugin.Versions{
	"left-pad": {Next: "1.3.0"},
	"is-even":  {Next: "0.1.2", Latest: cm.Some("1.0.0")},
}

// Ecosystem is the plugin's state, kept by an instance between its exports. It mocks an ecosystem rather than reading
// the workspace or a registry.
type Ecosystem struct {
	config Config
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
func (e *Ecosystem) DiscoverDeps() ([]plugin.Dependency, error) {
	deps := mockDeps
	if e.config.MockDeps != nil {
		deps = e.config.MockDeps
	}
	result := make([]plugin.Dependency, 0, len(deps))
	for _, name := range slices.Sorted(maps.Keys(deps)) {
		version := deps[name]
		result = append(result, plugin.Dependency{
			Name: name,
			Occurrences: cm.ToList([]plugin.Occurrence{{
				ManifestPath:   "package.json",
				CurrentVersion: "^" + version,
			}}),
			CurrentVersion: version,
		})
	}
	return result, nil
}

// LookupVersions returns the mocked registry's versions of dependency, or nil when it's up to date.
func (e *Ecosystem) LookupVersions(dependency plugin.Dependency) (*plugin.Versions, error) {
	versions, ok := mockRegistry[dependency.Name]
	if !ok || versions.Next == dependency.CurrentVersion {
		return nil, nil
	}
	return &versions, nil
}

// FetchReleaseNotes is optional & not implemented.
func (e *Ecosystem) FetchReleaseNotes(plugin.Dependency, string) ([]plugin.ReleaseNote, error) {
	return nil, Unsupported("fetch-release-notes")
}

// ApplyUpdates is not implemented.
func (e *Ecosystem) ApplyUpdates(plugin.Dependency, string) error {
	return Unsupported("apply-updates")
}
