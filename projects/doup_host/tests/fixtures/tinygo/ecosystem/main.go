// A WASI 0.2 (sync) ecosystem plugin that probes what the host grants it, see ../../README.md.
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/ecosystem"
	hostapi "github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/host-api"
	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/doup-go/plugin-sync/types"
	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/probe"
)

type (
	depsResult     = cm.Result[ecosystem.GuestErrorShape, cm.List[ecosystem.Dependency], ecosystem.GuestError]
	versionsResult = cm.Result[ecosystem.OptionVersionsShape, cm.Option[ecosystem.Versions], ecosystem.GuestError]
	notesResult    = cm.Result[ecosystem.GuestErrorShape, cm.List[ecosystem.ReleaseNote], ecosystem.GuestError]
	unitResult     = cm.Result[ecosystem.GuestError, struct{}, ecosystem.GuestError]
)

func init() {
	ecosystem.Exports.Configure = probe.Configure
	ecosystem.Exports.DiscoverDeps = discoverDeps
	ecosystem.Exports.LookupVersions = lookupVersions
	ecosystem.Exports.FetchReleaseNotes = fetchReleaseNotes
	ecosystem.Exports.ApplyUpdates = applyUpdates
}

// discoverDeps reads `name=version` lines from /workspace/deps.txt, then reports whether it could write the workspace
// as the dependency `write-probe`.
func discoverDeps() depsResult {
	content, err := probe.ReadFile("/workspace/deps.txt")
	if err != nil {
		return cm.Err[depsResult](probe.Error(types.ErrorKindIO, "failed to read deps.txt", err.Error()))
	}
	var deps []ecosystem.Dependency
	for line := range strings.SplitSeq(string(content), "\n") {
		if name, version, ok := strings.Cut(line, "="); ok {
			deps = append(deps, dependency(name, version))
		}
	}
	write := "allowed"
	if err := probe.WriteFile("/workspace/.write-probe", []byte("x")); err != nil {
		write = "denied"
	}
	deps = append(deps, dependency("write-probe", write))
	return cm.OK[depsResult](cm.ToList(deps))
}

// lookupVersions GETs the dependency's registry, with its current version as a bearer token, returning the status as
// next & the body as latest.
func lookupVersions(dependency ecosystem.Dependency) versionsResult {
	url := ""
	if registry := dependency.Registry.Some(); registry != nil {
		url = *registry
	}
	status, body, err := probe.Get(url, dependency.CurrentVersion)
	if err != nil {
		return cm.Err[versionsResult](probe.Error(types.ErrorKindHTTP, "GET "+url+" failed", err.Error()))
	}
	return cm.OK[versionsResult](cm.Some(ecosystem.Versions{Next: strconv.Itoa(status), Latest: cm.Some(body)}))
}

// fetchReleaseNotes does what `to` asks: trap, be unsupported or write to stdio, then returns the host's version.
func fetchReleaseNotes(_ ecosystem.Dependency, to string) notesResult {
	switch to {
	case "trap":
		panic("the probe trapped as asked")
	case "unsupported":
		return cm.Err[notesResult](probe.Error(types.ErrorKindUnsupported, "not implemented"))
	case "stdio":
		fmt.Fprintln(os.Stdout, "probe stdout")
		fmt.Fprintln(os.Stderr, "probe stderr")
	}
	note := ecosystem.ReleaseNote{Version: to, Body: hostapi.HostVersion()}
	return cm.OK[notesResult](cm.ToList([]ecosystem.ReleaseNote{note}))
}

// applyUpdates writes `to` to /workspace/<name> & the dependency's current version to /container-init/run.sh, then
// runs it in the dependency's registry (an image), when it has one, keeping its stdout in /workspace/run.stdout.
func applyUpdates(dependency ecosystem.Dependency, to string) unitResult {
	if err := probe.WriteFile("/workspace/"+dependency.Name, []byte(to)); err != nil {
		return cm.Err[unitResult](probe.Error(types.ErrorKindIO, "failed to write the workspace", err.Error()))
	}
	if err := probe.WriteFile("/container-init/run.sh", []byte(dependency.CurrentVersion)); err != nil {
		return cm.Err[unitResult](probe.Error(types.ErrorKindIO, "failed to write /container-init", err.Error()))
	}
	image := dependency.Registry.Some()
	if image == nil {
		return cm.OK[unitResult](struct{}{})
	}
	result := hostapi.Run(hostapi.RunRequest{
		Image:   *image,
		Command: cm.ToList([]string{"sh", "/container-init/run.sh"}),
		Env:     cm.ToList([][2]string{{"GREETING", "hello"}}),
	})
	if result.IsErr() {
		return cm.Err[unitResult](probe.Error(types.ErrorKindContainer, "run failed", runError(*result.Err())))
	}
	if err := probe.WriteFile("/workspace/run.stdout", []byte(result.OK().Stdout)); err != nil {
		return cm.Err[unitResult](probe.Error(types.ErrorKindIO, "failed to write run.stdout", err.Error()))
	}
	return cm.OK[unitResult](struct{}{})
}

func dependency(name, version string) ecosystem.Dependency {
	return ecosystem.Dependency{
		Name: name,
		Occurrences: cm.ToList([]ecosystem.Occurrence{
			{ManifestPath: "deps.txt", CurrentVersion: version},
		}),
		CurrentVersion: version,
	}
}

func runError(err hostapi.RunError) string {
	switch {
	case err.NotPermitted():
		return "not-permitted"
	case err.InvalidRequest() != nil:
		return "invalid-request: " + *err.InvalidRequest()
	case err.Runtime() != nil:
		return "runtime: " + *err.Runtime()
	default:
		exit := err.Exited()
		code := "None"
		if c := exit.Code.Some(); c != nil {
			code = fmt.Sprintf("Some(%d)", *c)
		}
		return fmt.Sprintf("exited: code=%s stdout=%s stderr=%s", code, exit.Stdout, exit.Stderr)
	}
}

func main() {}
