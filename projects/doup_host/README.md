# doup_host

Loads & runs doup's WASM plugins: the host side of the [plugin contract](../doup_wit/README.md). A port of the Rust
`doup-plugin-host` crate, on [wazy](https://github.com/samyfodil/wazy) (a pure Go WebAssembly runtime with the component
model & WASI 0.2 & 0.3) rather than wasmtime, see
[Differences from the Rust & Zig versions](#differences-from-the-rust--zig-versions).

- `EcosystemPlugin` teaches doup about a package ecosystem (eg: cargo): it discovers & updates dependencies.
- `PlatformPlugin` teaches doup about a hosting platform (eg: GitHub): it manages pull requests.
- `ModuleResolver` finds a plugin's wasm module: a path, or a locked package downloaded with
  [doup_wkg](../doup_wkg/README.md).
- `PluginNetwork` puts a plugin behind [doup_proxy](../doup_proxy/README.md): in process for its own requests & as a
  sidecar for its containers, which [doup_container](../doup_container/README.md) runs.

Plugins may target WASI 0.3 (async, eg: Rust's `wasm32-wasip3`, Go with componentize-go or MoonBit) or WASI 0.2 (sync,
eg: TinyGo), see [WASI 0.3 & 0.2 guests](#wasi-03--02-guests).

## Usage

```go
import (
  doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
  doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"
  douphost "github.com/brad-jones/doup-go/projects/doup_host"
  doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// Once per doup run: the runtime, what every plugin's proxy shares, packages & the lock file.
engine, err := doupcontainer.Connect(ctx, doupcontainer.Options{Logger: logger})
defer engine.Close(context.WithoutCancel(ctx))
host := douphost.New(ctx, douphost.Options{Logger: logger, Containers: engine})
defer host.Close(context.WithoutCancel(ctx))

proxyOptions := douphost.DefaultProxyOptions() // eg: .Image from the bot config's `proxy.image`
proxyOptions.Logger = logger
settings := douphost.NewProxySettings(proxyOptions)

lock, err := doupconfig.LoadLock("/repo/doup.lock") // nil when there's none
resolver := douphost.NewModuleResolver(doupwkg.NewClient(doupwkg.Options{Logger: logger}), "/repo").
  WithLock(lock, "/repo/doup.lock")

// Per plugin (per repo): its network from its resolved config, then the plugin itself.
resolved, err := doupconfig.ResolvePlugin(repoPlugin, doupconfig.NewResolveContext(bot))
network, err := douphost.NewPluginNetwork(repoPlugin.Name(), resolved, settings)
cargo, err := host.LoadEcosystemPlugin(ctx, resolved.Plugin, resolver, network)
defer cargo.Close(context.WithoutCancel(ctx))

deps, err := cargo.DiscoverDeps(ctx, "/repo")
for _, dep := range deps {
  versions, err := cargo.LookupVersions(ctx, dep)
  if versions != nil {
    err = cargo.ApplyUpdates(ctx, "/repo", dep, versions.Next)
  }
}
```

`Load*Plugin` resolves the module, checks it's a plugin of the right world, then instantiates & configures a first
instance, so a missing, invalid or misconfigured plugin fails here rather than part way through real work. `New*Plugin`
does only the checking, for a module that's already been resolved. Every call takes a `ctx`, which bounds it,
host-api.run included.

### The lifecycle

Every world shares one lifecycle, written once (`src/pool.go`) & parameterised by the world's generated bindings:

1. The module is read & its WIT (embedded in the component) checked: it must export a sync `configure` & every function
   of its world, all `async` (WASI 0.3) or all sync (WASI 0.2). wazy compiles it once per Host (`CompileCache`).
2. An **instance** is created with a policy (what it's granted) & the plugin's `configure` export is called with its
   config (`with`, as a JSON object, `{}` when empty). A plugin that rejects its config fails with `*ConfigureError`.
3. Only then is the instance granted its policy, & used for calls. An instance is only ever used by one call at a time.

Calls that need more than their world's default policy get an instance of their own, made for the call & closed after
it. Every platform call shares pooled instances: an idle one is reused, a new one made when none is. An instance that
traps is closed rather than reused; one whose call returned a guest error is healthy.

| Call                                | Files                                       | HTTP | Containers | Instance |
| ----------------------------------- | ------------------------------------------- | ---- | ---------- | -------- |
| `configure` (every instance)        | -                                           | -    | -          | -        |
| `EcosystemPlugin.DiscoverDeps`      | `/workspace` read-only                      | -    | -          | its own  |
| `EcosystemPlugin.LookupVersions`    | -                                           | yes  | -          | its own  |
| `EcosystemPlugin.FetchReleaseNotes` | -                                           | yes  | -          | its own  |
| `EcosystemPlugin.ApplyUpdates`      | `/workspace` & `/container-init` read-write | yes  | yes        | its own  |
| every `PlatformPlugin` call         | -                                           | yes  | -          | pooled   |

"yes" means through the plugin's network: a plugin with no network never gets HTTP & its containers get no network.
stdout & stderr reach `Options.Stdout` & `Options.Stderr` (`os.Stdout` & `os.Stderr` by default) in every call.

### Sandboxing

A guest only gets what the host grants. wazy fixes an instance's WASI when it's made, so everything a guest can reach
checks a gate (`src/gate.go`) that's only opened once its `configure` has returned:

- **Files:** nothing by default. Calls mount only the dirs they need, refused (`EACCES`) until the gate is open &
  read-only ones refusing any write (`EROFS`). Until then a stat of a mount itself is a bare directory (nothing of the
  real one): WASI 0.2's preview1 adapter, which Go's runtime runs on (see below), checks every preopen as it starts &
  traps when it can't.
- **HTTP:** every `wasi:http` request goes through the host's `http.Client` (never `http.DefaultClient`): refused, sent
  directly, or through the plugin's in process `doupproxy.Session`. Redirects are the guest's to follow, as a
  `wasi:http` request is exactly one request. A request the guest starts within `configure` & doesn't await (wazy may
  send it later, on a goroutine of its own) is refused & cancelled whenever it's sent. No sockets.
- **stdio:** until the gate is open what a guest writes is **discarded** (not failed: wazy's WASI 0.2 traps a guest
  whose stdout fails), so `configure` may log but nobody sees it.
- **Containers:** `host-api.run` is `not-permitted` unless the call's policy allows it, only `ApplyUpdates`'s does.
  Containers never outlive their call: closing an instance stops (& removes) any its guest left running.
- No env, args, stdin or preopens beyond the above, & clocks & randomness are the host's.

### WASI 0.3 & 0.2 guests

The contract has two flavours, [plugin.wit](../doup_wit/plugin.wit) (WASI 0.3, `async` exports & `host-api.run`) & its
generated twin [sync/plugin.wit](../doup_wit/sync/plugin.wit) (WASI 0.2, everything sync, eg: for TinyGo), see
[doup_wit](../doup_wit/README.md). The host tells them apart from the component's own WIT (are its exports async?) &
gives each its WASI (`wasip3` or `wasip2`, gated alike) & its `host-api`: a 0.3 guest awaits `run` while the container
runs on a goroutine of the host's, a 0.2 guest blocks in it. Both are driven by the same (0.3) bindings of the world's
exports, so plugins expose one set of types whatever the flavour.

A 0.3 guest may import WASI 0.2 as well, & then gets both (gated alike, but HTTP only through 0.3). Go guests built with
[componentize-go](https://github.com/bytecodealliance/componentize-go) do: their exports are async, but Go's runtime
does its own I/O (stdio, files, clocks, randomness) through the WASI 0.1 (preview1) adapter, which imports WASI 0.2, see
[componentize_go_example](../doup_plugins/ecosystems/componentize_go_example/README.md).

### Networking

`ProxySettings` (one per run) holds what every plugin's proxy shares: the sidecar's image (`DefaultProxyImage()`, the
image of this version of doup), the response cache (opened on first use), upstream connections, DNS lookups & GitHub
Actions OIDC. `NewPluginNetwork` turns a plugin's `doupconfig.ResolvedPlugin` into its view of the network:

| `ResolvedPlugin.Network.Mode` | The plugin's requests                    | Its containers                             |
| ----------------------------- | ---------------------------------------- | ------------------------------------------ |
| `NetworkNone`                 | refused                                  | no network                                 |
| `NetworkProxied`              | an in process proxy session              | a sidecar proxy, on a network of their own |
| `NetworkDirect` (proxy off)   | straight out, no rules, secrets or cache | the daemon's default network               |

Both proxies get the same `SessionSpec` (`<name>-<40 hex>`, the plugin's rules, secrets & cache), so the plugin sees the
same placeholders & rules either way & every request is logged as the plugin's (`doupproxy.Trace`). A rule's refusal
reaches the guest as the proxy's `403` with `X-Doup-Reason`, as it would through the sidecar.

### Containers

`host-api.run` runs on a `doupcontainer.Engine` (`Options.Containers`, without one every run is a `runtime` error). Each
container:

- mounts `/workspace` (the guest's, with its permissions), `/container-init` (read-only, a temp dir per call the guest
  writes scripts into) & `/container-cache` (read-write, a temp dir per plugin, shared by its calls until `Close` &
  invisible to the guest).
- runs as the workspace's owner (`doupcontainer.OwnerOf`), in `/workspace` unless asked otherwise, for at most 30
  minutes (the pull included) & is always removed. A failed command is `exited` with the last 4 KiB of its stderr, any
  other failure `runtime` with its error.
- with a proxied network, reaches everything through a **sidecar proxy started on the call's first run & shared by the
  call's containers**, then removed with the call (`src/sidecar.go`): a `doupcontainer.Sandbox` whose gateway is the
  proxy's image, hardened, as the response cache's owner, fed its `ProxyConfig` (secrets & all) over stdin, ready once
  it reports its CA. The containers get the CA at `doupproxy.CACertPath` & `doupproxy.ProxyEnv()`, set after the guest's
  env so it can't be overridden. A sandbox only ever serves one call of one plugin, so a plugin never sees another's
  secrets. Without a proxy (`NetworkNone`) a container has no network at all.

### Errors

Every error is one of these types (use `errors.As`), wrapping its cause:

| Error                    | When                                                                                             |
| ------------------------ | ------------------------------------------------------------------------------------------------ |
| `*NotFoundError`         | A module path that doesn't exist, with everywhere it was looked for.                             |
| `*InvalidReferenceError` | A `use` that's neither a module path nor a valid package reference.                              |
| `*NotLockedError`        | A package plugin missing from the lock file (run `doup lock`).                                   |
| `*PackageError`          | A package that can't be downloaded, wrapping doup_wkg's error.                                   |
| `*LoadError`             | A module that can't be read, isn't a component, or isn't a plugin of the world.                  |
| `*SandboxError`          | A sandbox that can't be made, eg: a workspace that doesn't exist.                                |
| `*InstantiateError`      | An instance that can't be made, eg: it imports something the host doesn't provide.               |
| `*ConfigureError`        | The plugin rejected its config, wrapping its `*GuestError`.                                      |
| `*GuestCallError`        | An export returned an error, wrapping its `*GuestError`, see `IsUnsupported`.                    |
| `*TrapError`             | An export (`configure` included) trapped (eg: panicked) or ctx was done. The instance is closed. |
| `*NetworkError`          | `NewPluginNetwork` with an invalid rule or secret.                                               |
| `ErrClosed`              | The Host was closed.                                                                             |

A plugin's own errors are the WIT `guest-error` record, a `*GuestError`: its `Kind` (eg: `ErrorKindHTTP`) lets the host
react without parsing messages, `Error()` is its message & its `Causes` (outermost first) are its `Unwrap` chain.
`IsUnsupported(err)` is true when a plugin doesn't implement an optional export (eg: `inspect-branches`).

### Concurrency

`Host`, `EcosystemPlugin`, `PlatformPlugin`, `ModuleResolver`, `ProxySettings` & `PluginNetwork` are safe for concurrent
use: concurrent calls into a plugin get instances of their own, & a container run blocks only its call. Close plugins,
then the Host.

## WIT bindings

The Go bindings of the plugin worlds are generated by wazy's `wazy-bindgen` (a `go tool` of this module) into
[src/bindings](./src/bindings), from both flavours of the contract, & committed:

```sh
task build:host:bindings   # go generate ./projects/doup_host/src, see src/generate.go
```

They're a tree of packages: one per world (`ecosystem`, `platform`, & their sync twins) & one per imported interface
(`host-api`, `types`), shared by the worlds. This is the one deviation from the repo's module layout (`src` is `package
src`): generated subpackages of `src`, never edited by hand.

## Adding an export

1. Add it to [plugin.wit](../doup_wit/plugin.wit) & run `task build:wit` (which regenerates the sync twin) & `task
   build:host:bindings`.
2. Add its name to its world's `exports` in `src/world.go`, which every plugin is checked against.
3. Add a method calling it to `EcosystemPlugin` (`call` with a policy granting what it needs) or `PlatformPlugin`
   (`callPooled`), & re-export any new types in `lib.go`.
4. Add it to the probes (both flavours, see [tests/fixtures](./tests/fixtures/README.md)), `task build:host:fixtures`, &
   test it.

## Known gaps

wazy is young (pinned at v0.9.1, no stability promise yet). What it doesn't do that doup would like, none of which stops
doup's plugins running:

- **WASI 0.2 files:** wazy's `wasip2` doesn't implement `wasi:filesystem` `descriptor.read` & `descriptor.write` (nor
  `set-size`, `set-times(-at)`, `readlink-at`, `symlink-at`, `advise`), which TinyGo's `os` package uses, so a TinyGo
  plugin can't `os.ReadFile` or `os.WriteFile`: it must use `read-via-stream` & `write-via-stream` through its bindings,
  as [the probes do](./tests/fixtures/tinygo/probe/fs.go). WASI 0.3 is complete, as are Rust's WASI 0.2 needs.
- **WASI 0.2 HTTP:** no `fields.append` (use `fields.set`), whole bodies are buffered in memory, & every failure (a
  refused request included) reaches the guest as `connection-refused`.
- **Refused requests** reach a WASI 0.3 guest as `internal-error` (with the reason), not `HTTP-request-denied`, as wazy
  maps a transport's errors itself. A rule's refusal is the proxy's `403`, as in Rust.
- **Request timeouts:** a guest's `request-options` timeouts are ignored, `doupproxy.DefaultTimeouts()` apply.

## Layout

| File                                            | Is                                                                                       |
| ----------------------------------------------- | ---------------------------------------------------------------------------------------- |
| [`lib.go`](./lib.go)                            | The public API, re-exported from `src`.                                                  |
| `src/host.go`                                   | `Host` & `Options`: the runtime & compile cache.                                         |
| `src/ecosystem.go`                              | `EcosystemPlugin`: the `ecosystem` world's calls & the policy of each.                   |
| `src/platform.go`                               | `PlatformPlugin`: the `platform` world's calls.                                          |
| `src/pool.go`                                   | The lifecycle: creating, configuring, granting, pooling & calling instances.             |
| `src/world.go`                                  | Each world's exports, flavour detection & loading a module.                              |
| `src/policy.go`                                 | What a call's instance is granted.                                                       |
| `src/gate.go`                                   | Holding I/O back until `configure` returns: stdio & mounts.                              |
| `src/http.go`                                   | Guests' `wasi:http` requests: refused, direct or proxied.                                |
| `src/network.go`                                | `ProxySettings` & `PluginNetwork`.                                                       |
| `src/hostapi.go`                                | `host-api`, async (WASI 0.3) & sync (0.2).                                               |
| `src/containers.go`                             | `host-api.run`: the container's spec & outcome.                                          |
| `src/sidecar.go`                                | A call's sidecar proxy: its sandbox, config, events & CA.                                |
| `src/resolver.go`                               | `ModuleResolver`: a plugin's module, from a path or the lock file & doup_wkg.            |
| `src/errors.go`                                 | The errors & `GuestError`.                                                               |
| `src/generate.go`                               | The `go:generate` directives of `src/bindings`.                                          |
| `src/bindings/`                                 | The generated WIT bindings.                                                              |
| [`tests/`](./tests)                             | Integration tests: the probes on wazy, containers & sidecars against docker, benchmarks. |
| [`tests/fixtures/`](./tests/fixtures/README.md) | The probe plugins & how they're built.                                                   |
| `scripts/build-fixtures.ts`                     | Builds the probes, `task build:host:fixtures`.                                           |

## Dependencies

| Module                                                           | For                                                                      |
| ---------------------------------------------------------------- | ------------------------------------------------------------------------ |
| [`github.com/samyfodil/wazy`](https://github.com/samyfodil/wazy) | Running components: the component model, WASI 0.2 & 0.3, `wazy-bindgen`. |
| [doup_config](../doup_config/README.md)                          | Plugins, their resolved config & network, the lock file.                 |
| [doup_wkg](../doup_wkg/README.md)                                | Downloading locked package plugins.                                      |
| [doup_proxy](../doup_proxy/README.md)                            | The in process proxy session & the sidecar's protocol.                   |
| [doup_container](../doup_container/README.md)                    | Running containers & sandboxes.                                          |

Everything is pure Go & builds with `CGO_ENABLED=0`.

## Testing

```sh
task test:unit         # src/: errors, the gate & mounts, HTTP policies (against httptest), container specs, sidecar events...
task test:integration  # tests/: the probes on wazy (both flavours), containers & the real sidecar against docker
task bench:host        # the sidecar benchmark, see below
```

- The integration tests run every probe of [tests/fixtures](./tests/fixtures/README.md), so each flavour of each world:
  configure (rejected, & without I/O), every export, the read-only workspace, HTTP refused, direct & proxied (secrets
  swapped, rules enforced), stdio, guest errors, traps, pooling, concurrency & world checking.
- The docker tests skip without a daemon (failing when `CI` is set) & pull `busybox:stable`. The sidecar test needs the
  proxy's image: `task test:integration` builds it & sets `DOUP_TEST_PROXY_IMAGE`, a plain `go test` skips it.
- The probes are committed `.wasm`, rebuild them with `task build:host:fixtures` (docker & the network).

### Benchmarks

`tests/bench_test.go` ports the Rust host's `bench_cargo_through_the_sidecar`: `cargo update --workspace --dry-run` of
the Rust probes' workspace in `rust:slim`, through the sidecar against no proxy at all, with cold & warm `CARGO_HOME`s &
response caches. It needs docker, the network & the proxy's image, so only runs with `DOUP_BENCH=1`:

```text
$ task bench:host
pull                                            3.11s
start & stop only, direct                       0.41s
start & stop only, proxied                      1.03s
direct, cold cargo                              3.35s
direct, warm cargo                              0.41s
proxied, no cache, cold cargo                   5.12s
proxied, no cache, warm cargo                   1.12s
proxied, cold cache, cold cargo                 2.26s
proxied, warm cache, warm cargo                 1.35s
proxied, warm cache, cold cargo                 1.44s
```

The sidecar costs about 0.6s per call (its network & container), & a warm response cache saves most of what a cold
`CARGO_HOME` costs. crates.io is behind a CDN, so expect variance.

## Differences from the Rust & Zig versions

- **wazy rather than wasmtime (Rust) or zwasm (Zig).** zwasm couldn't run doup's plugins at all (no blocking async,
  typed async exports, embedder imports or HTTP hook), wazy runs them unmodified.
- **WASI 0.2 guests** are new: the contract's sync twin, so plugins can be written with TinyGo.
- **One sidecar per call**, shared by the call's containers, rather than one per container.
- **Policies are data** (`policy`: stdio, HTTP, containers, mounts) rather than closures over a `WasiCtxBuilder`, &
  granting is a gate every capability checks, as wazy's WASI is fixed when an instance is made. Until then stdio is
  discarded, as wasmtime's empty stdio did.
- **An explicit `Host`** (runtime & compile cache) rather than a lazily made process wide `Engine` & `Linker`s.
- **Bindings are generated & committed** (`wazy-bindgen`) rather than made by a macro, & the worlds' lifecycle is a
  generic pool over them rather than a `PluginWorld` trait.
- **Sub-modules split out:** `wkg` is [doup_wkg](../doup_wkg/README.md) & testcontainers/bollard is
  [doup_container](../doup_container/README.md), which also brings a reaper & registry credentials.
- **Errors are types** (`*TrapError`, `*GuestCallError`, ...) rather than `PluginError` variants, & logging is
  `log/slog` rather than tracing.
- **The probes are real plugins** of both flavours (TinyGo & Rust), where the Rust host tested against its real plugins
  & Zig had hand written `.wat`.
