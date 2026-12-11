# doup_wkg

Resolves & downloads doup plugins published as wasm packages, eg: `doup:ecosystem-plugin-cargo@^0.1`, for `doup lock` &
the plugin host ([doup_host](../doup_host)). A port of the Rust doup-plugin-host's `wkg` module, see
[Differences from the Rust & Zig versions](#differences-from-the-rust--zig-versions).

Packages are found the way [wkg](https://github.com/bytecodealliance/wasm-pkg-tools) finds them, so any registry wkg can
pull from works, as long as it's an OCI registry (eg: `ghcr.io`) or a local dir. Downloads are cached by their content
digest, & a locked package that's already cached is used without touching the network at all.

## Usage

```go
import (
  doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
  doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// Once per doup run. The config is loaded on first use (see "Which registry"), the cache is `$DOUP_CACHE_DIR/plugins`.
client := doupwkg.NewClient(doupwkg.Options{
  Logger:   logger,
  Progress: func(p doupwkg.Progress) { bars.Update(p.Package, p.Done, p.Total, p.Finished) }, // optional
})

// A plugin's `use` & `registry`, see doupconfig.DoupRepoPlugin.Reference.
ref, err := plugin.Reference()
spec := ref.Package // a *doupconfig.PackageSpec, nil for a `.wasm` module path
pkg := doupwkg.Package{Name: spec.Name, Requirement: spec.Requirement, Registry: spec.Registry}

// `doup lock`: the highest version matching the requirement, downloaded so it's cached & its size known.
release, err := client.Lock(ctx, pkg)
var noMatch *doupwkg.NoMatchingVersionError
if errors.As(err, &noMatch) {
  // eg: no published version of doup:x@^2 matches, found: 0.1.0, 0.2.0 (noMatch.Available)
}
lock.Insert(*spec, doupconfig.LockedVersion{
  Requirement: spec.Requirement, Version: release.Version, Digest: release.Digest, Size: release.Size,
})

// `doup update` & the plugin host: exactly what was locked, from the cache, else downloaded & verified.
locked := lock.Find(*spec)
path, err := client.Fetch(ctx, pkg, doupwkg.Release{Version: locked.Version, Digest: locked.Digest, Size: locked.Size})
// path is the content in the cache, eg: ~/.cache/doup/plugins/sha256/<hex>.wasm. Don't change it.
```

- `Lock` picks the highest version that matches the requirement & isn't yanked, with
  [Masterminds/semver](https://github.com/Masterminds/semver) semantics (as doup_config parses requirements), so a
  pre-release only when the requirement names one. A nil `Requirement` is any version (`*`). An OCI registry's versions
  are its tags that are strict semver (eg: `1.2.3`), others (eg: `latest`, signature tags) are ignored.
- `Fetch` never resolves a version. Content that doesn't match the release's digest, or isn't exactly its size, fails
  with a `*DownloadError` & is never cached. Content larger than the size is rejected as soon as it's streamed past it.
- A cached package is used without the config, the registry or the network, so `doup update` works offline once locked.
- `Progress` is called as downloads advance (every chunk, from the goroutine downloading), with `Finished` once a
  download is over, whether it succeeded or not. `Total` is 0 when the size isn't known yet.
- Logged (`Logger`): `downloading` & `downloaded` (package, version, size, elapsed) at info, `using cached package` &
  each download's progress (throttled to once a second) at debug, a corrupt cache entry or registry metadata that can't
  be fetched at warn.

## Which registry

A package's namespace (`doup` of `doup:ecosystem-plugin-cargo`) maps to a registry:

1. `Package.Registry`, the plugin's `registry`, when it has one, & nothing else (no mapping of the config applies):
   - `host/prefix` is an OCI registry, eg: `ghcr.io/acme` → `ghcr.io/acme/<namespace>/<name>:<version>`.
   - a bare `host` is a wasm-pkg registry, whose metadata is fetched from it (see below), eg: `wa.dev`.

   Only the config's settings for that host (eg: its credentials, `[registry."ghcr.io".oci]`) are kept. An invalid
   registry (eg: `not a host`, `ghcr.io/Upper`) fails with an `*InvalidReferenceError`.
2. Otherwise `Options.Config`, as is. When that's nil it's `DefaultConfig()`, each of these merged over the last:
   - wasm-pkg's defaults: `wasi` → `wasi.dev`, `ba` → `bytecodealliance.org`.
   - doup's own: `doup` → `ghcr.io/brad-jones/doup/<name>`, so official plugins need no config. It's the `doup` line of
     the repo's [wasm-pkg.toml](../../wasm-pkg.toml).
   - The user's global wkg config, `<the OS's config dir>/wasm-pkg/config.toml`, when it exists: `$XDG_CONFIG_HOME`,
     else `~/.config` (macOS included, as wkg), & `%APPDATA%` on Windows.
   - The file named by `WKG_CONFIG_FILE` (`ConfigFileEnv`), which must exist.

   To add to the defaults rather than replace them, `DefaultConfig()` then `Merge` (or set `WKG_CONFIG_FILE`).

Within a config, a package resolves to the first of: its `package_registry_overrides` entry, its namespace's
`namespace_registries` entry, `default_registry`, wasm-pkg's defaults. A config is wkg's TOML (`ParseConfig`,
`LoadConfigFile`):

```toml
default_registry = "ghcr.io" # for every namespace without a mapping of its own

[namespace_registries]
acme = "acme.dev" # metadata fetched from https://acme.dev/.well-known/wasm-pkg/registry.json
mine = { registry = "mine", metadata = { preferredProtocol = "oci", oci = { registry = "ghcr.io", namespacePrefix = "me/" } } }

[package_registry_overrides]
"acme:special" = "special.acme.dev" # takes the same values as namespace_registries

[registry."ghcr.io".oci]
auth = { username = "me", password = "ghp_..." } # or a base64 "user:pass" string
protocol = "http" # for a registry without TLS, https by default

[registry."local.test"]
default = "local" # or `type`, the backend: oci or local
[registry."local.test".local]
root = "/path/to/registry" # packages at <root>/<namespace>/<name>/<version>.wasm
```

A registry's settings are found by the mapping's registry name (eg: `mine`, not `ghcr.io`). `Merge` replaces whole
mappings, & merges a registry's settings key by key (eg: `auth` from one file, `protocol` from another).

**The backend** is the registry's `default`, else the only backend it has settings for (so even an empty
`[registry."x".oci]` table means OCI), else what its metadata prefers, else OCI. Only `oci` & `local` are supported,
anything else (eg: `warg`) fails with a `*RegistryConfigError`, as does metadata asking for `local`.

**Metadata** says which OCI registry & prefix a registry's packages are at: `{"preferredProtocol": "oci", "oci":
{"registry": "ghcr.io", "namespacePrefix": "webassembly/"}}` (or the legacy `ociRegistry` & `ociNamespacePrefix`). A
mapping's `metadata` is used as is, otherwise it's fetched from `https://<registry>/.well-known/wasm-pkg/registry.json`
(plain HTTP only when the registry's `oci.protocol` is `http`) with `Options.HTTPClient`. A registry without metadata (a
`404`), or whose metadata can't be fetched (logged), is an OCI registry of the same name with no prefix, as wkg does.

### Credentials

For an OCI registry, like wasm-pkg-client, first match winning:

1. `WKG_REGISTRY_<REGISTRY>_AUTH_BEARER`, eg: `WKG_REGISTRY_GHCR_IO_AUTH_BEARER`, a bearer token for the OCI registry.
2. The registry's `auth` in the config (by the mapping's registry name).
3. Docker's config, as the docker CLI finds it (`$DOCKER_CONFIG/config.json`): `credHelpers`, `credsStore` & `auths`, by
   the OCI registry & then `https://<registry>`. Identity tokens are supported.
4. Anonymous, which [oras-go](https://oras.land) turns into an anonymous bearer token when the registry asks for one (as
   ghcr.io does).

Credentials are only sent to the OCI registry itself, not to where it redirects (eg: ghcr.io's blob CDN). They're looked
up on the registry's first challenge, once per client & package.

## The cache

Packages are kept at `<CacheDir>/sha256/<hex>.wasm`, `CacheDir` being `DefaultCacheDir()` by default:
`$DOUP_CACHE_DIR/plugins` (when set & not empty), else `<os.UserCacheDir()>/doup/plugins`, alongside doup_proxy's
`proxy` cache. It's shared by every doup process on the machine:

- Content is written to a temp file (`.<hex>-*.tmp`) in the same dir & renamed into place only once its digest & size
  have been checked, so a reader never sees half a file. Another process having cached it first is fine.
- Every entry is re-hashed whenever it's used, a corrupt one is deleted (logged as a warning) & downloaded again.
- Concurrent requests for the same content (by digest) share one download & re-hash. Each caller can give up (its ctx)
  without failing the others, the download is cancelled once all of them have.
- wasm-pkg-client's own cache isn't used, so it doesn't need to be compatible with it.

## Errors

| Error                     | When                                                                                                |
| ------------------------- | --------------------------------------------------------------------------------------------------- |
| `*InvalidReferenceError`  | A `Package`'s name isn't `namespace:name` (kebab case labels), or its `Registry` isn't valid.       |
| `*NoMatchingVersionError` | `Lock` found no version matching the requirement, with `Available` (not yanked, ascending).         |
| `*RegistryConfigError`    | The config can't be loaded, has no registry for the package, or the registry can't be used.         |
| `*ResolveError`           | Listing versions or fetching a manifest failed, eg: a `401`. Wraps `ErrPackageNotFound` on a `404`. |
| `*DownloadError`          | The content can't be downloaded, or doesn't match the digest or size.                               |
| `*InvalidDigestError`     | `Fetch` was given a `Release` whose `Digest` isn't `sha256:<64 lower case hex digits>`.             |
| `*CacheError`             | The cache (its `Path`) can't be read or written.                                                    |
| `*InvalidConfigError`     | `ParseConfig`, `LoadConfigFile` or `DefaultConfig` was given an invalid config (or file).           |
| `ErrNoCacheDir`           | No `CacheDir` was given & the OS has no cache dir.                                                  |
| `context` errors          | ctx was done first, wrapped by any of the above (use `errors.Is`).                                  |

Those about a package have it as `Package` (`Package.String()`, eg: `doup:x@^0.1 (from ghcr.io/acme)`), & they wrap
their cause.

## Concurrency

A `Client` is safe for concurrent use: lock & fetch any number of packages at once from goroutines. Its config is loaded
once (retried after a failure), & each package's registry is worked out once. A `Config` must not be changed once a
client uses it.

## Layout

| File                               | Is                                                                               |
| ---------------------------------- | -------------------------------------------------------------------------------- |
| [`lib.go`](./lib.go)               | The public API, re-exported from `src`.                                          |
| `src/client.go`                    | `Client`, `Options`: `Lock`, `Fetch`, downloading & sharing downloads.           |
| `src/package.go`                   | `Package`, `Release`, package names & digests.                                   |
| `src/config.go`                    | `Config`: the wkg config, `DefaultConfig`, merging & `Package.Registry`'s.       |
| `src/source.go`                    | Turning a config's mapping into a source (OCI or local), & registry metadata.    |
| `src/oci.go`                       | The OCI backend: tags, manifests & blobs, with oras-go.                          |
| `src/local.go`                     | The local backend, a dir of `<namespace>/<name>/<version>.wasm`.                 |
| `src/credentials.go`               | OCI registry credentials: env, config & docker's.                                |
| `src/versions.go`                  | Picking a version.                                                               |
| `src/cache.go`                     | The content addressed cache, `DefaultCacheDir`.                                  |
| `src/progress.go`                  | `Progress` & download logging.                                                   |
| `src/errors.go`                    | The errors.                                                                      |
| [`tests/`](./tests)                | Integration tests, see [Testing](#testing).                                      |
| [`tests/helpers_test.go`](./tests) | In-process OCI registries & publishing to them the way wkg does, local ones too. |

## Dependencies

| Module                                                                                            | For                                                           |
| ------------------------------------------------------------------------------------------------- | ------------------------------------------------------------- |
| [`oras.land/oras-go/v2`](https://pkg.go.dev/oras.land/oras-go/v2)                                 | The OCI distribution protocol: tags, manifests, blobs & auth. |
| [`github.com/docker/go-sdk/config`](https://pkg.go.dev/github.com/docker/go-sdk/config)           | Docker's registry credentials, credential helpers included.   |
| [`github.com/Masterminds/semver/v3`](https://pkg.go.dev/github.com/Masterminds/semver/v3)         | Versions & requirements, as doup_config has them.             |
| [`github.com/pelletier/go-toml/v2`](https://pkg.go.dev/github.com/pelletier/go-toml/v2)           | Reading wkg configs.                                          |
| [`github.com/opencontainers/image-spec`](https://pkg.go.dev/github.com/opencontainers/image-spec) | OCI manifest types (oras-go's own dependency).                |

[oras-go](https://oras.land) is purpose built for OCI artifacts (which a wasm package is), pure Go (so `CGO_ENABLED=0`
builds), & does the registry auth dance (basic, bearer tokens, anonymous tokens, refresh tokens) itself, taking
credentials from a function, which docker's config plugs into. It was chosen over
[go-containerregistry](https://github.com/google/go-containerregistry), which is built around container images (a
package would be read as an image with an odd config) & gets credentials through the docker CLI's packages, & over hand
rolling the protocol, as the Zig version did with oci.zig, whose auth & redirect handling needed working around. The
go-sdk module is an alpha, so it's pinned, as in doup_container.

go-containerregistry is only used by the integration tests, for its in-process registry.

## Testing

```sh
task test:unit         # src/: configs, explicit registries, version selection, digests, the cache, shared downloads
task test:integration  # tests/: in-process OCI registries (go-containerregistry) & local registries, no network
DOUP_TEST_NETWORK=1 go test ./projects/doup_wkg/tests/ -run GHCR  # also a real plugin from ghcr.io
```

The integration tests use only the public API. They publish packages the way wkg does (an OCI image manifest, a
`application/vnd.wasm.config.v0+json` config & one `application/wasm` layer) to registries served with
`net/http/httptest`, wrapped to require basic auth, serve `.well-known` metadata (over TLS, trusted through
`Options.HTTPClient`), tamper with blobs or count downloads. They isolate themselves from the docker credentials & wkg
config of whoever runs them (`TestMain`).

## Differences from the Rust & Zig versions

- **Only the OCI & local backends**, as the Zig version. Rust used wasm-pkg-client, which also has warg; a registry
  whose metadata only offers warg fails with a `*RegistryConfigError`.
- **Progress is a callback** (`Options.Progress`) & throttled slog events, rather than tracing-indicatif spans (Rust) or
  a `std.Progress.Node` (Zig). Rendering a progress bar is the CLI's job.
- **Independent of doup_config**: `Package` & `Release` mirror its `PackageSpec` & `LockedVersion`, so this module
  doesn't depend on it (& the lock file's shape isn't its concern).
- **Registry metadata is fetched over HTTPS** unless the registry's `oci.protocol` is `http`. wasm-pkg-client (& Zig)
  use plain HTTP for `localhost` & `127.0.0.1`.
- **`package_registry_overrides`** are supported (Zig ignored them). A package override's metadata is its own, where
  wasm-pkg-client would use the namespace's when the override is a bare registry name.
- **The content layer** is the manifest's `application/wasm` layer, else its first. wasm-pkg-client always takes the
  first.
- **The size is checked** on every download, both ways, as is the digest; Rust only rejected content larger than the
  lock. A `Release.Size` of 0 means empty content, not an unknown size.
- **Credentials**: docker identity tokens are supported (as OAuth2 refresh tokens). wasm-pkg-client retries anonymously
  when credentials are rejected, this doesn't. `accept_invalid_certificates` & `extra_root_certificates` in a registry's
  `oci` settings are ignored, use `Options.HTTPClient` instead.
- **Shared downloads are cancellable**: one caller giving up doesn't fail the others, & a download nobody waits for is
  cancelled. `golang.org/x/sync/singleflight` (as doup_container uses) can't do the latter, so it's a small map of
  in-flight downloads.
- **Errors** are one struct type per failure, rather than Rust's `PluginError` variants or Zig's error set &
  `Diagnostics`. The plugin host wraps them.
