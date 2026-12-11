# doup_host's test fixtures

Probe plugins: real WebAssembly components of each plugin world, whose exports do what their inputs ask, so the
integration tests can check exactly what the host grants. There's a pair per WASI the host supports:

| Probe                   | WASI       | Contract                                                   | Built with                             |
| ----------------------- | ---------- | ---------------------------------------------------------- | -------------------------------------- |
| `bin/ecosystem-p2.wasm` | 0.2 (sync) | `doup-go:plugin-sync/ecosystem` (`../../../doup_wit/sync`) | [TinyGo](./tinygo) & `wit-bindgen-go`  |
| `bin/platform-p2.wasm`  | 0.2 (sync) | `doup-go:plugin-sync/platform`                             | [TinyGo](./tinygo) & `wit-bindgen-go`  |
| `bin/ecosystem-p3.wasm` | 0.3        | `doup-go:plugin/ecosystem` (`../../../doup_wit`)           | [Rust](./rust) & `wit-bindgen` (async) |
| `bin/platform-p3.wasm`  | 0.3        | `doup-go:plugin/platform`                                  | [Rust](./rust) & `wit-bindgen` (async) |

The `.wasm` are **committed**, so neither CI nor the tests compile them. Rebuild & commit them after changing a probe or
the plugin contract:

```sh
task build:host:fixtures   # in docker, needs the network
```

It runs [scripts/build-fixtures.ts](../../scripts/build-fixtures.ts), which builds the TinyGo probes in
`ghcr.io/samyfodil/wazy-build-tinygo` (TinyGo & `wit-bindgen-go`, tested against wazy; TinyGo isn't on conda-forge) &
the Rust ones in `docker.io/library/rust:<version>-slim` with the `wasm32-wasip3` target, caching cargo's registry &
target dir in the `doup-fixtures-cargo` & `doup-fixtures-target` volumes. Plain Go can't build either: it only targets
`wasip1`, & [componentize-go](https://github.com/bytecodealliance/componentize-go) needs a patched Go for async exports
until golang/go#76775 lands, after which it could replace the Rust probes.

## What the probes do

Both flavours of a world behave the same, so the tests run against each.

**`configure`** keeps its config (any JSON object). `{"reject": true}` fails it with `invalid-config`, "rejected by the
probe" & the causes "first cause", "second cause". `{"probe_io": true}` first writes `configure` to stdout & tries to
read `/workspace`, failing with "configure had I/O" when it can (the host discards stdio until `configure` returns, so
the tests check nothing reached its stdout).

**Ecosystem:**

| Export                         | Does                                                                                                                                                                                                                                                                                                                                                                                                       |
| ------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `discover-deps`                | Reads `name=version` lines from `/workspace/deps.txt`, then tries to write `/workspace/.write-probe`, adding the dependency `write-probe` whose version is `allowed` or `denied`.                                                                                                                                                                                                                          |
| `lookup-versions(dep)`         | GETs `dep.registry` with `Authorization: Bearer <dep.current-version>`, returning the status as `next` & the body as `latest`. A failure is an `http` error.                                                                                                                                                                                                                                               |
| `fetch-release-notes(dep, to)` | `to` = `trap` panics, `unsupported` is an `unsupported` error, `stdio` writes `probe stdout`/`probe stderr`. Returns one note whose body is `host-api.host-version`.                                                                                                                                                                                                                                       |
| `apply-updates(dep, to)`       | Writes `to` to `/workspace/<dep.name>` & `dep.current-version` to `/container-init/run.sh`. When `dep.registry` is set, runs `sh /container-init/run.sh` in that image (with `GREETING=hello`) & writes its stdout to `/workspace/run.stdout`. A failed run is a `container` error whose cause is `not-permitted`, `invalid-request: ...`, `runtime: ...` or `exited: code=Some(3) stdout=... stderr=...`. |

**Platform:** every pull request it returns is numbered by how many calls its instance has had (its `url` is
`calls:<n>`), so the tests can tell instances apart. A content's title of `trap` panics, `fail` is an `other` error &
`http` GETs the URL in its body (the `url` is then `status:<code>`). `close-pr` returns its comment as the `url`,
`list-open-prs` one pull request whose head branch is `<prefix>one`, `list-closed-prs` one per branch &
`inspect-branches` is `unsupported`.

## wazy's WASI 0.2 gaps

wazy's WASI 0.2 host doesn't implement everything TinyGo's runtime uses, so the TinyGo probes work around it (see
[doup_host's README](../../README.md#known-gaps)):

- `wasi:filesystem` `descriptor.read` & `descriptor.write` (& `set-size`, `set-times`, `readlink-at`, `symlink-at`,
  `advise`): TinyGo's `os` package reads & writes files with them, so `os.ReadFile`/`os.WriteFile` trap. The probes do
  their file I/O through the bindings with `read-via-stream` & `write-via-stream` instead
  ([probe/fs.go](./tinygo/probe/fs.go)).
- `wasi:http` `fields.append`: the probes use `fields.set`.

## Layout

| Path                   | Is                                                                                                                                                                                         |
| ---------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `bin/`                 | The built probes, committed.                                                                                                                                                               |
| `tinygo/`              | A Go module of its own (not in `go.work`): `ecosystem/` & `platform/` (the probes), `probe/` (config, errors, HTTP & files).                                                               |
| `tinygo/wit/`          | The worlds TinyGo builds against: the contract's plus the WASI 0.2.0 imports its runtime uses. `deps/` holds the WASI 0.2.0 WIT (`wkg wit fetch`), the contract is copied in by the build. |
| `tinygo/bindgen-wasi/` | A world of the WASI interfaces the probes call directly, only to generate their bindings: `wit-bindgen-go` can't print a world that includes another package's `use`.                      |
| `tinygo/gen/`          | The `wit-bindgen-go` bindings, generated by the build (ignored by git).                                                                                                                    |
| `rust/`                | A cargo workspace: `ecosystem/` & `platform/`, built for `wasm32-wasip3`.                                                                                                                  |
