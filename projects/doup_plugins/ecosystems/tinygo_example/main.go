// The plugin's entry point: it only wires the exports of its world (gen/) to src, where everything else lives, see
// ../README.md.
package main

import (
	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/gen/doup-plugins/tinygo-example/plugin"
	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/tinygo_example/src"
)

type (
	unitResult     = cm.Result[plugin.GuestError, struct{}, plugin.GuestError]
	depsResult     = cm.Result[plugin.GuestErrorShape, cm.List[plugin.Dependency], plugin.GuestError]
	versionsResult = cm.Result[plugin.OptionVersionsShape, cm.Option[plugin.Versions], plugin.GuestError]
	notesResult    = cm.Result[plugin.GuestErrorShape, cm.List[plugin.ReleaseNote], plugin.GuestError]
)

// ecosystem is the instance's state, an instance only ever runs one export at a time.
var ecosystem src.Ecosystem

func init() {
	plugin.Exports.Configure = configure
	plugin.Exports.DiscoverDeps = discoverDeps
	plugin.Exports.LookupVersions = lookupVersions
	plugin.Exports.FetchReleaseNotes = fetchReleaseNotes
	plugin.Exports.ApplyUpdates = applyUpdates
}

func configure(config string) unitResult {
	if err := ecosystem.Configure(config); err != nil {
		return cm.Err[unitResult](src.ToGuestError(err))
	}
	return cm.OK[unitResult](struct{}{})
}

func discoverDeps() depsResult {
	deps, err := ecosystem.DiscoverDeps()
	if err != nil {
		return cm.Err[depsResult](src.ToGuestError(err))
	}
	return cm.OK[depsResult](cm.ToList(deps))
}

func lookupVersions(dependency plugin.Dependency) versionsResult {
	versions, err := ecosystem.LookupVersions(dependency)
	if err != nil {
		return cm.Err[versionsResult](src.ToGuestError(err))
	}
	if versions == nil {
		return cm.OK[versionsResult](cm.None[plugin.Versions]())
	}
	return cm.OK[versionsResult](cm.Some(*versions))
}

func fetchReleaseNotes(dependency plugin.Dependency, to string) notesResult {
	notes, err := ecosystem.FetchReleaseNotes(dependency, to)
	if err != nil {
		return cm.Err[notesResult](src.ToGuestError(err))
	}
	return cm.OK[notesResult](cm.ToList(notes))
}

func applyUpdates(dependency plugin.Dependency, to string) unitResult {
	if err := ecosystem.ApplyUpdates(dependency, to); err != nil {
		return cm.Err[unitResult](src.ToGuestError(err))
	}
	return cm.OK[unitResult](struct{}{})
}

// main is never called, the host calls the exports.
func main() {}
