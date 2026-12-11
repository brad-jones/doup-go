# doup_wit

The [WIT](https://component-model.bytecodealliance.org/design/wit.html) contract between doup (the host) and its WASM
plugins (the guests), ported from
[brad-jones/doup](https://github.com/brad-jones/doup/tree/master/projects/plugins/wit).

[plugin.wit](./plugin.wit) defines the `doup-go:plugin` package:

- `types` - types shared by every world, eg: `guest-error`.
- `host-api` - functions the host provides to every plugin, eg: running a container.
- `shared` - a host only world, used to generate the host bindings shared by every plugin.
- `platform` - the world implemented by repository platform plugins (eg: GitHub), which manage pull requests.
- `ecosystem` - the world implemented by package ecosystem plugins (eg: cargo), which discover & update dependencies.

The package is versioned with doup, so a plugin built against a given version of the contract is compatible with the
same version of the doup CLI.

## WASI 0.3 & 0.2 guests

`plugin.wit` is the WASI 0.3 (p3) contract: every export but `configure` is an `async func`, as is `host-api.run`, so a
guest can wait on I/O without blocking. WASI 0.2 (p2) has no `async func`, so guests built with p2 toolchains (eg:
TinyGo & its `wit-bindgen-go`) implement [sync/plugin.wit](./sync/plugin.wit) instead: the same contract with every
function sync, as the package `doup-go:plugin-sync`. It's a package of its own as `wit-bindgen-go` can't parse a package
holding any `async`.

`sync/plugin.wit` is **generated** from `plugin.wit` by [scripts/gen-sync-wit.ts](./scripts/gen-sync-wit.ts), never edit
it by hand: change `plugin.wit` & run `task build:wit`. `task lint` fails when it's out of date.

The plugin host accepts both & tells them apart by their exports, see
[doup_host](../doup_host/README.md#wasi-03--02-guests).

## Building

```bash
task build:wit
```

Regenerates `sync/plugin.wit`, then uses [wkg](https://github.com/bytecodealliance/wasm-pkg-tools) to package the
contracts into `bin/doup-plugin.wasm` & `bin/doup-plugin-sync.wasm`. Registries are configured by
[wasm-pkg.toml](../../wasm-pkg.toml) at the root of the repo.
