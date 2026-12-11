// The plugin's entry point: it only wires the exports of its world (gen/) to src, where everything else lives, see
// ../README.md.
package main

import (
	witTypes "go.bytecodealliance.org/pkg/wit/types"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/exports/export_wit_world"
	_ "github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/exports/wit_exports"
	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/wit_world"
	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/src"
)

type (
	unitResult     = witTypes.Result[witTypes.Unit, wit_world.GuestError]
	depsResult     = witTypes.Result[[]wit_world.Dependency, wit_world.GuestError]
	versionsResult = witTypes.Result[witTypes.Option[wit_world.Versions], wit_world.GuestError]
	notesResult    = witTypes.Result[[]wit_world.ReleaseNote, wit_world.GuestError]
)

// ecosystem is the instance's state, an instance only ever runs one export at a time.
var ecosystem = src.NewEcosystem()

func init() {
	export_wit_world.Exports.Configure = configure
	export_wit_world.Exports.DiscoverDeps = discoverDeps
	export_wit_world.Exports.LookupVersions = lookupVersions
	export_wit_world.Exports.FetchReleaseNotes = fetchReleaseNotes
	export_wit_world.Exports.ApplyUpdates = applyUpdates
}

func configure(config string) unitResult {
	if err := ecosystem.Configure(config); err != nil {
		return witTypes.Err[witTypes.Unit](src.ToGuestError(err))
	}
	return witTypes.Ok[witTypes.Unit, wit_world.GuestError](witTypes.Unit{})
}

func discoverDeps() depsResult {
	deps, err := ecosystem.DiscoverDeps()
	if err != nil {
		return witTypes.Err[[]wit_world.Dependency](src.ToGuestError(err))
	}
	return witTypes.Ok[[]wit_world.Dependency, wit_world.GuestError](deps)
}

func lookupVersions(dependency wit_world.Dependency) versionsResult {
	versions, err := ecosystem.LookupVersions(dependency)
	if err != nil {
		return witTypes.Err[witTypes.Option[wit_world.Versions]](src.ToGuestError(err))
	}
	if versions == nil {
		return witTypes.Ok[witTypes.Option[wit_world.Versions], wit_world.GuestError](
			witTypes.None[wit_world.Versions](),
		)
	}
	return witTypes.Ok[witTypes.Option[wit_world.Versions], wit_world.GuestError](witTypes.Some(*versions))
}

func fetchReleaseNotes(dependency wit_world.Dependency, to string) notesResult {
	notes, err := ecosystem.FetchReleaseNotes(dependency, to)
	if err != nil {
		return witTypes.Err[[]wit_world.ReleaseNote](src.ToGuestError(err))
	}
	return witTypes.Ok[[]wit_world.ReleaseNote, wit_world.GuestError](notes)
}

func applyUpdates(dependency wit_world.Dependency, to string) unitResult {
	if err := ecosystem.ApplyUpdates(dependency, to); err != nil {
		return witTypes.Err[witTypes.Unit](src.ToGuestError(err))
	}
	return witTypes.Ok[witTypes.Unit, wit_world.GuestError](witTypes.Unit{})
}

// main is never called, the host calls the exports.
func main() {}
