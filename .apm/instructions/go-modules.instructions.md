---
description: The custom layout every Go module under projects/ must follow.
applyTo: "projects/**,go.work"
---

### Go Module Layout

This is a monorepo of Go modules managed with a root `go.work`. Our module layout is deliberately **not** the standard
Go layout. When a new Go module is needed, copy this pattern; `projects/doup_config` is the reference example.

```text
projects/<project_name>/
├── go.mod          # module github.com/brad-jones/doup-go/projects/<project_name>
├── lib.go          # the public API, re-exported from src
├── README.md       # docs for humans & agents
├── src/
│   ├── <thing>.go         # the actual implementation
│   └── <thing>_test.go    # unit tests, next to the code they test
└── tests/          # OPTIONAL
    ├── go.mod      # module github.com/brad-jones/doup-go/projects/<project_name>/tests
    └── *_test.go   # integration & end to end tests
```

#### Rules

- **One module per project.** Each `projects/<project_name>/` has its own `go.mod`. Directory names are `snake_case`;
  the module path mirrors the directory path, rooted at `github.com/brad-jones/doup-go`.
- **`lib.go` is the public API.** It lives at the module root, uses a flat lowercase package name with no separators
  (eg: `projects/doup_config` → `package doupconfig`) and contains _only_ re-exports of what is public in `src`. Types
  are re-exported as aliases (`type Foo = src.Foo`) & functions as thin wrappers that delegate to `src`. Nothing else
  belongs here, no logic.
- **`src/` is the implementation.** It is always `package src` and holds all the real code, split into focused files
  named after what they contain (eg: `load_schema.go`). Embedded assets (`//go:embed`) live here too. Consumers import
  the module root, never `src` directly. Anything not re-exported from `lib.go` is private to the module.
- **Unit tests** go in `src/<thing>_test.go`, alongside the file they test, in `package src`. They must not need
  external resources.
- **Integration & end to end tests** go in `tests/`, which is its own module with its own `go.mod`
  (`.../projects/<project_name>/tests`) and `package tests`. Use it for anything needing real resources: the file
  system, network, docker, databases, etc. Tests here consume the module through its public API (`lib.go`) only.
- **`tests/` is optional.** Only add it when a project actually has integration or end to end tests. Do not create an
  empty one.
- **`README.md` is the docs.** One per project, written for humans and agents alike: what the module is for, how to use
  its public API and any non-obvious behaviour.
- **Register every module in `go.work`.** Add the module _and_ its `tests` module (if it has one) to the `use` block:

  ```text
  use (
  	./projects/<project_name>
  	./projects/<project_name>/tests
  )
  ```

  Prefer `go work use ./projects/<project_name>` (and `.../tests`) over editing the file by hand.

#### Why `go.work` registration matters

The Taskfile discovers modules by reading `go.work` (`go work edit -json`). `task lint` lints every registered module (&
checks each is tidy), `task tidy` tidies them all, `task test:unit` tests every module whose path does _not_ end in
`/tests`, and `task test:integration` tests only those that do. An unregistered module is silently skipped by all of
them.

#### Creating a new module

Run these from the repo root (prefix with `pixi run --` as usual):

```bash
mkdir -p projects/<project_name>/src
cd projects/<project_name> && go mod init github.com/brad-jones/doup-go/projects/<project_name> && cd -
go work use ./projects/<project_name>
# only if integration/e2e tests are needed:
mkdir -p projects/<project_name>/tests
cd projects/<project_name>/tests && go mod init github.com/brad-jones/doup-go/projects/<project_name>/tests && cd -
go work use ./projects/<project_name>/tests
```

Then add `src/*.go` (+ unit tests), `lib.go`, and `README.md`, run `task tidy` (see the instructions on keeping every
module tidy on its own), and verify with `task lint` and `task test`.

#### Exception: plugins

doup's own WASM plugins (`projects/doup_plugins/<kind>/<plugin_name>/`) are programs, not libraries, so they have a
`main.go` (`package main`, only wiring the plugin's exports to `src`) rather than `lib.go`, plus WIT & generated
bindings. Everything else above still applies. Plugins written in another language (eg: MoonBit) aren't Go modules at
all: only their `tests/` module (Go smoke tests) is registered in `go.work`. See `projects/doup_plugins/README.md`
before creating or changing one.
