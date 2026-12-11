# doup_plugins

doup's official WASM plugins, each a [WebAssembly component](https://component-model.bytecodealliance.org) implementing
a world of the [plugin contract](../doup_wit/README.md), run by [doup_host](../doup_host/README.md).

```text
doup_plugins/
├── tinygo.Taskfile.yaml          # the shared tasks of every TinyGo plugin
├── componentize-go.Taskfile.yaml # the shared tasks of every componentize-go plugin
├── moonbit.Taskfile.yaml         # the shared tasks of every MoonBit plugin
├── scripts/                      # what the shared tasks run that doesn't fit in YAML
├── ecosystems/<plugin_name>/     # ecosystem plugins (eg: cargo), the `ecosystem` world
└── platforms/<plugin_name>/      # platform plugins (eg: GitHub), the `platform` world
```

| Plugin                                                                     | Language             | WASI        | Is                                               |
| -------------------------------------------------------------------------- | -------------------- | ----------- | ------------------------------------------------ |
| [ecosystems/tinygo_example](./ecosystems/tinygo_example)                   | TinyGo               | 0.2 (sync)  | An example: mocked responses, no real I/O        |
| [ecosystems/componentize_go_example](./ecosystems/componentize_go_example) | Go (componentize-go) | 0.3 (async) | An example: mocked responses, goroutines, no I/O |
| [ecosystems/moonbit_example](./ecosystems/moonbit_example)                 | MoonBit              | 0.3 (async) | An example: mocked responses, tasks, no I/O      |

Which to start from? componentize-go builds with the standard Go toolchain (the whole standard library, goroutines
inside async exports, `os` reads work) & targets the async contract, but for now needs a patched Go that it downloads
itself. TinyGo is pinned by pixi & makes smaller components, but is WASI 0.2 only (every import blocks) & needs its I/O
done through the bindings. MoonBit is pinned by pixi, targets the async contract & makes a pure WASI 0.3 component (no
WASI 0.2 underneath, structured concurrency inside async exports), but its component tooling is young & all its I/O is
done through the bindings.

## Building

Everything a plugin needs is pinned in `pixi.toml` (or the plugin's `go.mod`), so no docker is needed:

```sh
task build:plugins                      # every plugin, into its bin/plugin.wasm (git ignored)
task plugins:tinygo_example:build       # just one
task test                               # unit tests natively, then each plugin's smoke test against its bin/plugin.wasm
```

`task test:integration` builds the plugins first. The tasks are incremental: they only run when their sources have
changed. A plugin's unit tests & smoke test run with everything else's (`task test:unit` & `task test:integration`),
MoonBit ones' unit tests through their own task, as they aren't Go modules.

## TinyGo plugins

### Toolchain

| Tool                                                                                          | From                              | For                                                                            |
| --------------------------------------------------------------------------------------------- | --------------------------------- | ------------------------------------------------------------------------------ |
| [TinyGo](https://tinygo.org)                                                                  | pixi (brads-forge)                | Compiling to a WASI 0.2 component (`-target=wasip2`), using pixi's `go`.       |
| [wasm-tools](https://github.com/bytecodealliance/wasm-tools)                                  | pixi (brads-forge)                | TinyGo makes the component with it, & the WIT is resolved with it for bindgen. |
| [wkg](https://github.com/bytecodealliance/wasm-pkg-tools)                                     | pixi (brads-forge)                | Fetching the plugin's WIT dependencies into `wit/deps`, pinned by `wkg.lock`.  |
| [wit-bindgen-go](https://github.com/bytecodealliance/go-modules/tree/main/cmd/wit-bindgen-go) | a `tool` of the plugin's `go.mod` | Generating the plugin's Go bindings into `gen/` (`go tool wit-bindgen-go`).    |

TinyGo has no win-arm64 release, so TinyGo plugins can't be built on Windows on ARM.

### Layout

A plugin is a Go module, registered in `go.work` like every other (so gopls, `task lint`, `task tidy` & `task test`
cover it), but it's a program rather than a library: it has a `main.go` rather than the usual `lib.go`.

```text
<kind>/<plugin_name>/
├── go.mod          # module github.com/brad-jones/doup-go/projects/doup_plugins/<kind>/<plugin_name>, `tool wit-bindgen-go`
├── main.go         # package main: only wires gen's Exports to src, converting errors to guest-errors
├── README.md
├── wkg.toml        # overrides the contract to come from ../../../doup_wit/sync, rather than a registry
├── wkg.lock        # pins the WASI WIT, committed
├── wit/
│   ├── world.wit   # the plugin's own WIT package & world: the contract's world plus the WASI imports TinyGo needs
│   └── deps/       # fetched by wkg, committed
├── gen/            # generated by wit-bindgen-go, committed, never edited by hand
├── src/            # package src: everything else, with its unit tests
├── bin/            # built by the tasks, git ignored: plugin.wasm
└── tests/          # its own module: smoke tests loading bin/plugin.wasm in doup_host
```

`wit/deps` & `gen` are committed so a fresh clone builds, lints & has working editor support without a build step.

### The tasks

The root Taskfile includes [tinygo.Taskfile.yaml](./tinygo.Taskfile.yaml) once per plugin (as `plugins:<plugin_name>`,
run in the plugin's dir). Its tasks run in this order, each only when its sources changed:

1. **`wit`**: `wkg fetch ./wit` fetches the WASI WIT from its registry (configured by the root `wasm-pkg.toml`) & the
   contract from [doup_wit/sync](../doup_wit/sync/plugin.wit). The contract is the generated WASI 0.2 twin of
   `plugin.wit`, so run `task build:wit` after changing the contract.
2. **`bindings`**: `wasm-tools component wit ./wit --json`, then `go tool wit-bindgen-go generate` from that JSON into
   `gen/`. wit-bindgen-go can't resolve a world that includes another package's `use` itself (the contract's worlds `use
   types.{guest-error}`), but it reads wasm-tools' resolved JSON fine, so every binding comes from the plugin's own
   world in one go.
3. **`build`**: `tinygo build -target=wasip2 --wit-package ./wit --wit-world plugin -o bin/plugin.wasm .`

### WASI versions

TinyGo's runtime imports a specific WASI 0.2 version, so a plugin's world must include that version of
`wasi:cli/imports`. TinyGo 0.45 uses **WASI 0.2.12** (its runtime calls `wasi:cli/exit@0.2.12#exit-with-code`). Upgrade
TinyGo & the version in each plugin's `wit/world.wit` together. doup_host's runtime (wazy) runs both 0.2.0 (doup_host's
TinyGo 0.43 probes) & 0.2.12 components.

### Testing

As with the Rust doup plugins, the logic lives in `src/` & is unit tested natively (`go test -race`, by `task
test:unit`). The generated bindings compile for the host, so `src` can use their types (`cm.List`, `cm.Option`, ...).
What can't run natively is a call to an **import** (`host-api`, `wasi:*`): keep those at the edges (eg: behind a
function or interface `src` is given) so everything else can be tested.

The `tests/` module is a smoke test of the built component: it loads `bin/plugin.wasm` in doup_host through its public
API & checks each export reaches the host. Keep it small; behaviour belongs in the unit tests.

### Known gaps

wazy's WASI 0.2 host doesn't implement everything TinyGo's standard library uses, see
[doup_host's known gaps](../doup_host/README.md#known-gaps):

- **Files:** `os.ReadFile`, `os.WriteFile` (& anything else using `wasi:filesystem` `descriptor.read` & `.write`) trap.
  Read & write files through the bindings with `read-via-stream` & `write-via-stream` instead, as
  [doup_host's probes do](../doup_host/tests/fixtures/tinygo/probe/fs.go).
- **HTTP:** doup_host grants no sockets, only `wasi:http`, so make requests through the bindings (add `import
  wasi:http/outgoing-handler@<version>;` to the world). Use `fields.set` rather than `fields.append`.

## Adding a TinyGo plugin

1. Copy [ecosystems/tinygo_example](./ecosystems/tinygo_example) (or start from scratch with the layout above) to
   `<kind>/<plugin_name>`, & rename its module paths (both `go.mod`s & every import) & its WIT package
   (`doup-plugins:<plugin-name>`). Platform plugins include `doup-go:plugin-sync/platform@0.1.0` instead.
2. Register both modules: `go work use ./projects/doup_plugins/<kind>/<plugin_name>` (& `.../tests`).
3. Include the shared tasks for it in the root `Taskfile.yaml` & add its `build` to `build:plugins`:

   ```yaml
   includes:
     plugins:<plugin_name>:
       taskfile: projects/doup_plugins/tinygo.Taskfile.yaml
       dir: projects/doup_plugins/<kind>/<plugin_name>
   ```

4. `task plugins:<plugin_name>:build`, `task tidy`, then `task lint` & `task test`.

## componentize-go plugins

[componentize-go](https://github.com/bytecodealliance/componentize-go) turns a Go program built by the standard Go
toolchain (`GOOS=wasip1`) into a component. [ecosystems/componentize_go_example](./ecosystems/componentize_go_example)
is the reference, its README details the gotchas below.

### Toolchain

| Tool                                                                   | From                              | For                                                                                               |
| ---------------------------------------------------------------------- | --------------------------------- | ------------------------------------------------------------------------------------------------- |
| [componentize-go](https://github.com/bytecodealliance/componentize-go) | a `tool` of the plugin's `go.mod` | Generating the bindings & building the component. Downloads its release.                          |
| A patched Go 1.27.1 ([dicej/go](https://github.com/dicej/go/releases)) | downloaded by componentize-go     | Async (WASI 0.3) exports, until [golang/go#76775](https://github.com/golang/go/pull/76775) lands. |
| [wkg](https://github.com/bytecodealliance/wasm-pkg-tools)              | pixi (brads-forge)                | Fetching the plugin's WIT dependencies into `wit/deps`, pinned by `wkg.lock`.                     |

Both downloads land in the user's cache dir (eg: `~/.cache/componentize-go`) the first time a plugin builds. Neither has
a win-arm64 release, & the patched Go no darwin-amd64 one.

### Layout

As a TinyGo plugin's, except:

- `go.mod` says `go 1.27.1` (the patched Go's version) & has `tool github.com/bytecodealliance/componentize-go`.
- `wit/world.wit` includes the async contract (`doup-go:plugin/<world>@0.1.0`, `wkg.toml` overriding it to come from
  `../../../doup_wit`) & no WASI: Go's runtime brings its own (WASI 0.2, through the preview1 adapter).
- `gen/imports/` & `gen/exports/wit_exports/` are generated, but `gen/exports/export_wit_world/` is **hand-written**:
  the `Exports` slots the generated export glue calls & `main.go` fills.

### The tasks

The root Taskfile includes [componentize-go.Taskfile.yaml](./componentize-go.Taskfile.yaml) once per plugin, as for
TinyGo. `wit` fetches the contract, `bindings` runs `componentize-go bindings` as a library of the plugin's module (&
adds the `empty.s` the export glue needs to compile natively), `build` runs `componentize-go build` into
`bin/plugin.wasm` with `GOROOT` unset (pixi exports one), `GOWORK=off` & `GOTOOLCHAIN=local`.

### Testing

As for TinyGo: `src/` is unit tested natively (the generated bindings compile, imports aside) & `tests/` smoke tests the
built component in doup_host.

### Adding a componentize-go plugin

As for TinyGo, copying [ecosystems/componentize_go_example](./ecosystems/componentize_go_example) & including
`componentize-go.Taskfile.yaml` rather than `tinygo.Taskfile.yaml`. Platform plugins include
`doup-go:plugin/platform@0.1.0` & so need `gen/exports/export_wit_world` rewritten for the platform world's exports (the
signatures are in the generated `gen/exports/wit_exports`).

## MoonBit plugins

[MoonBit](https://www.moonbitlang.com)'s `wasm` backend makes a core module, which
[wit-bindgen](https://github.com/bytecodealliance/wit-bindgen/tree/main/crates/moonbit) binds & wasm-tools turns into a
component. [ecosystems/moonbit_example](./ecosystems/moonbit_example) is the reference, its README details the gotchas
below.

### Toolchain

| Tool                                                                                   | From               | For                                                                           |
| -------------------------------------------------------------------------------------- | ------------------ | ----------------------------------------------------------------------------- |
| [MoonBit](https://www.moonbitlang.com) (`moon`, ≥ 1.0.0-rc2)                           | pixi (brads-forge) | Building the core module (`--target wasm`) & unit testing it (`moon test`).   |
| [wit-bindgen](https://github.com/bytecodealliance/wit-bindgen) (`wit-bindgen moonbit`) | pixi (brads-forge) | Generating the plugin's bindings & async runtime into `gen/`.                 |
| [wasm-tools](https://github.com/bytecodealliance/wasm-tools)                           | pixi (brads-forge) | Embedding the world (`--encoding utf16`) & making the component.              |
| [wkg](https://github.com/bytecodealliance/wasm-pkg-tools)                              | pixi (brads-forge) | Fetching the plugin's WIT dependencies into `wit/deps`, pinned by `wkg.lock`. |

Upgrade MoonBit & wit-bindgen together: wit-bindgen generates the MoonBit syntax of its time (0.64 needs MoonBit's
attribute syntax, `#derive(...)`, so 1.0.0-rc2 or later). brads-forge has no win-arm64 MoonBit, so MoonBit plugins can't
be built on Windows on ARM.

### Layout

A MoonBit plugin is a MoonBit module, not a Go one, so only its `tests/` module is registered in `go.work` & the root
Taskfile runs its unit tests & checks itself (`task test:unit` & `task lint` call its `test` & `check`).

```text
<kind>/<plugin_name>/
├── moon.mod        # the MoonBit module, eg: name = "brad-jones/doup_<plugin_name>", preferred_target = "wasm"
├── README.md
├── wkg.toml        # overrides the contract to come from ../../../doup_wit, rather than a registry
├── wkg.lock        # pins any WASI WIT, committed
├── wit/
│   ├── world.wit   # the plugin's own WIT package & world: the contract's async world, plus any WASI it calls
│   └── deps/       # fetched by wkg, committed
├── gen/            # generated by wit-bindgen (& patched, see below), committed, never edited by hand, except:
│   └── exports/world/plugin/exports.mbt   # hand-written: implements the exports wit-bindgen declares
├── src/            # the plugin's own package, with its unit tests (*_test.mbt), warnings = "@a"
├── bin/            # built by the tasks, git ignored: plugin.wasm
├── _build/         # moon's build dir, git ignored
└── tests/          # a Go module: smoke tests loading bin/plugin.wasm in doup_host
```

### The tasks

The root Taskfile includes [moonbit.Taskfile.yaml](./moonbit.Taskfile.yaml) once per plugin, as for TinyGo:

1. **`wit`**: `wkg fetch ./wit`, as componentize-go's.
2. **`bindings`**: [scripts/moonbit-bindings.ts](./scripts/moonbit-bindings.ts) regenerates `gen/` from scratch with
   `wit-bindgen moonbit` (as packages of the plugin's module, the export glue in `gen/exports`), keeping the
   hand-written `exports.mbt`. Then it adds `src` to the imports of the exports' generated `moon.pkg`, sorts the
   top-level items of the `ffi.mbt` files (wit-bindgen's order changes every run) & runs `moon fmt`.
3. **`build`**: `moon build --target wasm --release`, then `wasm-tools component embed --encoding utf16` & `wasm-tools
   component new` into `bin/plugin.wasm`.
4. **`test`**: `moon test --target wasm`, in moon's own wasm runtime.
5. **`check`**: `moon check` (the plugin's own warnings are errors) & `moon fmt --check`.

### Testing

As for Go plugins: `src/` is unit tested natively (`moon test`, using the generated WIT types), so keep calls to imports
& the async runtime at the edges (`exports.mbt`), & `tests/` smoke tests the built component in doup_host.

### Adding a MoonBit plugin

1. Copy [ecosystems/moonbit_example](./ecosystems/moonbit_example) to `<kind>/<plugin_name>`, & rename its module
   (`moon.mod` & every import path in the `moon.pkg`s), its WIT package (`doup-plugins:<plugin-name>`) & its tests' Go
   module path. The bindings task regenerates `gen/` around `exports.mbt`. Platform plugins include
   `doup-go:plugin/platform@0.1.0` & so need `exports.mbt` rewritten for the platform world's exports (the signatures
   are in the generated `gen/exports/world/plugin/top.mbt`).
2. Register its tests: `go work use ./projects/doup_plugins/<kind>/<plugin_name>/tests`.
3. Include the shared tasks for it in the root `Taskfile.yaml` (`taskfile: projects/doup_plugins/moonbit.Taskfile.yaml`)
   & add its `build` to `build:plugins`, its `test` to `test:unit` & its `check` to `lint`.
4. `task plugins:<plugin_name>:build`, `task tidy`, then `task lint` & `task test`.
