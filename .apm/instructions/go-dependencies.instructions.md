---
description: Keep every Go module's go.mod & go.sum complete, so each builds on its own, not only in the workspace.
applyTo: "projects/**,go.work,go.mod,go.sum"
---

### Every Module Must Be Tidy On Its Own

Each module under `projects/` has its own `go.mod` & `go.sum`, and must build without the `go.work` workspace. The
workspace hides it when one doesn't: in workspace mode Go merges the requirements of _every_ module, so a module that's
missing a requirement silently borrows it from another. `go build`, `go test`, `go vet`, golangci-lint & so `task test`
all pass, while gopls (which also checks a module on its own) reports errors like `github.com/foo/bar is not in your
go.mod file` or `missing go.sum entry for module providing package ...`, & the module can't be used outside the
workspace.

The trap is modules that depend on each other through a `replace` (eg: `doup_config` → `../doup_proxy`, & every `tests`
module → `..`). A module's `go.mod` must list everything its build needs, **including the dependencies of the modules it
replaces in**. So adding (or removing) a dependency in one module changes what every module depending on it needs:
adding goproxy to `doup_proxy` meant `doup_config` & `doup_config/tests` had to list it too.

- After adding, removing or upgrading a dependency, or adding/removing an import of a third party package, run `task
  tidy` (prefixed with `pixi run --`). It runs `GOWORK=off go mod tidy` in **every** module registered in `go.work`, not
  just the one you edited. Never only tidy the module you changed.
- `go get` a new dependency in the module that imports it (eg: `cd projects/<project_name> && go get foo@latest`), then
  `task tidy` to carry it into the modules that depend on that one.
- Commit the resulting `go.mod` & `go.sum` changes of every module along with the change that caused them.
- `task lint` checks this (`GOWORK=off go mod tidy -diff` in each module) & fails with the diff when a module isn't
  tidy. The fix is always `task tidy`, never hand editing a `go.mod`.
- Don't "fix" these errors by restarting gopls or by editing `go.work`: the module files really are incomplete.
