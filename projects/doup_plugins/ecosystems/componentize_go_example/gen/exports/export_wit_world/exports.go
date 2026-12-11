// Package export_wit_world is the one hand-written package in gen/: the generated export glue (gen/exports/wit_exports)
// calls a function of this package for each of the world's exports, but componentize-go doesn't generate it. Each
// calls its slot in Exports, which main.go fills, see componentize-go's examples/sdk & ../../../README.md.
package export_wit_world

import (
	witTypes "go.bytecodealliance.org/pkg/wit/types"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/wit_world"
)

type (
	unitResult     = witTypes.Result[witTypes.Unit, wit_world.GuestError]
	depsResult     = witTypes.Result[[]wit_world.Dependency, wit_world.GuestError]
	versionsResult = witTypes.Result[witTypes.Option[wit_world.Versions], wit_world.GuestError]
	notesResult    = witTypes.Result[[]wit_world.ReleaseNote, wit_world.GuestError]
)

// Exports holds the implementation of each of the world's exports, an export whose slot is nil panics (traps).
var Exports struct {
	Configure         func(config string) unitResult
	DiscoverDeps      func() depsResult
	LookupVersions    func(dependency wit_world.Dependency) versionsResult
	FetchReleaseNotes func(dependency wit_world.Dependency, to string) notesResult
	ApplyUpdates      func(dependency wit_world.Dependency, to string) unitResult
}

func Configure(config string) unitResult {
	return Exports.Configure(config)
}

func DiscoverDeps() depsResult {
	return Exports.DiscoverDeps()
}

func LookupVersions(dependency wit_world.Dependency) versionsResult {
	return Exports.LookupVersions(dependency)
}

func FetchReleaseNotes(dependency wit_world.Dependency, to string) notesResult {
	return Exports.FetchReleaseNotes(dependency, to)
}

func ApplyUpdates(dependency wit_world.Dependency, to string) unitResult {
	return Exports.ApplyUpdates(dependency, to)
}
