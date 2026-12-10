# doup_config

Loads, validates and saves doup's config files: the bot config, the per-repo config and the per-repo lock file. The rest
of doup reads config through this module and never parses the files itself.

Ported from the Rust crate [`doup-config`](https://github.com/brad-jones/doup/tree/master/projects/config), see
[differences from the Rust version](#differences-from-the-rust-version) if you are porting code that used it.

| Type                 | File names                                    | Env prefix  | Schema                                             |
| -------------------- | --------------------------------------------- | ----------- | -------------------------------------------------- |
| `DoupBotConfigFile`  | `doupbot.json`, `doupbot.yaml`, `doupbot.yml` | `DOUP_BOT`  | [bot.schema.json](./src/schemas/bot.schema.json)   |
| `DoupRepoConfigFile` | `doup.json`, `doup.yaml`, `doup.yml`          | `DOUP_REPO` | [repo.schema.json](./src/schemas/repo.schema.json) |
| `DoupLockFile`       | `doup.lock`                                   | n/a         | n/a                                                |

- The **bot config** sets up the bot itself: which repos to update, how to authenticate to each, which Git backend to
  use, how much work to do at once, the secrets plugins may use & the network they may reach.
- The **repo config** sits at the root of each repo being updated: which platform plugin to open pull requests with, and
  which ecosystem plugins to update dependencies with.
- The **lock file** sits next to the repo config & pins every package plugin to an exact version & content digest, see
  [below](#the-lock-file).

## Usage

```go
import doupconfig "github.com/brad-jones/doup-go/projects/doup_config"

// Find doupbot.{json,yaml,yml} in the current dir or a parent, then apply DOUP_BOT_* env vars over it.
loaded, err := doupconfig.Load[doupconfig.DoupBotConfigFile]()
if err != nil {
	return err
}
bot := loaded.Merged
resolveContext := doupconfig.NewResolveContext(bot)

for index, repo := range bot.Repos {
	// ...clone repo.Origin into dir...

	// Find doup.{json,yaml,yml} in dir or a parent up to the repo root, then apply DOUP_REPO_* and DOUP_REPO_<index>_*
	// env vars over it. Its `${env:...}` references may only name the vars the bot config's `repo_env` allows.
	loaded, err := doupconfig.Load[doupconfig.DoupRepoConfigFile](
		doupconfig.WithStartDir(dir),
		doupconfig.WithEnvScope(doupconfig.RepoEnvPrefix(index)),
		doupconfig.WithEnvAllow(bot.RepoEnv.Allows),
	)
	if err != nil {
		return err
	}

	// Everything needed to run each plugin behind doup's proxy.
	for _, plugin := range loaded.Merged.Plugins() {
		resolved, err := doupconfig.ResolvePlugin(*plugin, resolveContext)
		// ...
	}
}
```

Every function that works on a config file is generic over `ConfigFile`, the type set `DoupBotConfigFile |
DoupRepoConfigFile`. You only ever write the first type parameter, eg: `Load[DoupBotConfigFile]()`; the second
(`ConfigFilePtr`) is inferred.

`Load` returns a `*Loaded[T]` with two copies, or views, of the config:

- `Merged`: the resolved view (`ViewResolved`). The file with env overrides applied,
  [env var references](#env-var-references) resolved and config wide defaults applied (the repo config's top-level
  `with`, the bot config's top-level `auth`). Use this to read config. It has no source path, so `Save()` fails with
  `ErrNoSource`, and env overrides & resolved references (which may hold secrets) never end up in the file.
- `File`: the literal view (`ViewLiteral`). Exactly what is in the file, `${env:...}` references and all, or nil when no
  file was found. Use this to change and `Save()` the config, back to the path it was loaded from.

With no file, `Merged` is built from the env alone. Either way it is validated against the schema as a whole.

`LoadBotOrDefault` is the same, except that a missing file with no `DOUP_BOT_REPOS__*` env vars gives a config with no
repos rather than a schema error. Local mode (`doup update --local`) uses it, as it needs no repos but still honours the
rest of the bot config, eg: `DOUP_BOT_GIT_BACKEND`.

`Load`, `LoadBotOrDefault` & `FromEnv` take functional options:

| Option                | Does                                                                                                             |
| --------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `WithStartDir(dir)`   | Where to start looking for the file, the current dir by default.                                                 |
| `WithEnvScope(scope)` | Layers a further env prefix over the type's, eg: `DOUP_REPO_0`, see [per-repo overrides](#per-repo-overrides).   |
| `WithEnvAllow(fn)`    | Limits which env vars `${env:...}` may reference, see [env var references](#env-var-references).                 |
| `WithEnviron(env)`    | Uses `KEY=VALUE` pairs instead of the process env, for both overrides & references. Lets tests avoid `t.Setenv`. |

The rest of the API does each step on its own:

| Function / method                           | Does                                                                                     |
| ------------------------------------------- | ---------------------------------------------------------------------------------------- |
| `LocateFile[T](startDir)`                   | Walks up from `startDir` (default: current dir) to the first config file, see below.     |
| `FromFile[T](path)` / `config.ToFile(path)` | Reads or writes JSON or YAML, chosen by the extension (`.json`, `.yaml`, `.yml`).        |
| `FromJSON[T](data)` / `FromYAML[T](data)`   | Parses, validates and hydrates bytes, giving the literal view.                           |
| `config.ToJSON()` / `config.ToYAML()`       | Serializes back to bytes.                                                                |
| `FromEnv[T](opts...)`                       | Builds a config from env vars alone, giving the resolved view.                           |
| `config.Save()`                             | Writes back to where `FromFile` read it from, keeping a YAML file's comments, see below. |
| `config.Source()`                           | The path the config was loaded from, empty if none.                                      |

Every config round trips: `$schema` is kept (as `SchemaURI`) if the file has one, and an SSH key given as a `key_path`
is written back as the path, not the key. JSON is written with 2 space indents & sorted map keys. YAML is written in
block style, with 2 space indents & sequences indented under their key.

`Save()` edits a YAML file in place with [go.yaml.in/yaml/v4](https://github.com/yaml/go-yaml)'s node API: only the
values that changed are replaced, so comments, quoting, flow style & key order survive. The file is re-encoded though,
so **blank lines are dropped & indentation is normalised**. The edited file must read back exactly as `ToYAML` would
have it, otherwise (or for a JSON file) it's rewritten whole, like `ToFile`. An existing file keeps its permissions.

### Finding the file

`LocateFile` looks in `startDir`, then each parent in turn, and returns the first file it finds (`""` for none). The
nearest dir wins, and within a dir `.json` beats `.yaml`, which beats `.yml`. A dir with a config file's name is
skipped. The repo config searches no higher than the first dir containing `.git` (a dir, or a file in a linked
worktree), so a repo without a config never picks one up from outside it, eg: from `/tmp` above a clone. The bot config
searches all the way up.

### Validation

Every way of building a config goes through the same steps:

1. For the resolved view only, `${env:...}` references are resolved, see [below](#env-var-references). The literal view
   only checks they are well formed.
2. The generic value is validated against the type's JSON schema, embedded into the binary with `//go:embed`, so the
   schema files are not needed at runtime.
3. It is decoded into the Go type with `encoding/json/v2`. As env values are always strings, every `bool` field accepts
   `"true"`/`"false"` & every number field a string of digits (the schemas only allow those strings where it matters).
4. `hydrate(baseDir, view)` runs, for checks the schema can't express. `baseDir` is the config file's dir, if there is
   one, for resolving relative paths. For the bot config this fills in defaults (`git_backend`, `concurrency`), reads
   every `key_path` into `Key` and checks each SSH key is an OpenSSH private key without a passphrase. For both, every
   network rule & `${secret:...}` reference is checked. In the literal view a value that uses `${env:...}` is skipped,
   as it is only known once resolved.
5. For the resolved view only, `applyDefaults()` fills values in from config wide defaults: the repo config's top-level
   `with` and the bot config's top-level `auth`.

## The bot config

```yaml
$schema: https://raw.githubusercontent.com/brad-jones/doup-go/refs/heads/master/projects/doup_config/src/schemas/bot.schema.json
git_backend: git_cli # or grit; optional, defaults to git_cli
concurrency: # optional, as is every limit in it
  repos: 4 # repos updated at once
  plugin_calls: 8 # plugin calls (version lookups, release notes, pull request changes) in flight at once, per repo
  apply_updates: 2 # dependency updates applied at once across every repo, these may run containers
  git_operations: 4 # git operations reaching a repo's remote at once (fetches, pushes, branch deletions), per repo
auth: # optional, used by every repo without an `auth` of its own
  https: # for repos with an https:// or http:// origin
    user: x-access-token
    pass: ${env:GITHUB_TOKEN}
  ssh: # for every other repo
    key_path: /path/to/id_ed25519
repo_env: [SOME_VAR] # env vars each repo's doup.yaml may reference; optional, defaults to none, or `allow_any`
secrets: # optional, secrets plugins may use as `${secret:NAME}` but never see
  github_token:
    value: ${env:GITHUB_TOKEN}
    hosts: [api.github.com, github.com, "*.githubusercontent.com"] # the only places it's ever sent
  jfrog: # minted by the proxy from a GitHub Actions OIDC ID token, needs `id-token: write`
    oidc: { provider: jfrog, url: https://acme.jfrog.io, provider_name: github }
    hosts: [acme.jfrog.io]
network: # optional
  allow: [api.github.com, "*.githubusercontent.com"] # no plugin may reach anything else, on top of its own allow
  deny: [169.254.169.254] # no plugin may ever reach these, added to every plugin's deny
proxy: # optional
  disabled: false # `true` turns the proxy off: plugins get the real secrets & no network rule is enforced
  cache: { max_size: 1073741824, max_entry_size: 104857600 } # the defaults, or `false` to turn it off
  image: ghcr.io/brad-jones/doup/proxy:1.2.3 # defaults to the proxy image of this doup's version
repos:
  # No auth: uses the top-level `auth.https` if given, otherwise the existing Git and SSH setup.
  - origin: https://github.com/owner/repo.git

  # An https:// or http:// origin takes a username and password (eg: a token).
  - origin: https://github.com/owner/repo.git
    auth:
      user: x-access-token
      pass: ghp_...

  # Any other origin (ssh:// or user@host:path) takes a private key, inline or as a path.
  - origin: git@github.com:owner/repo.git
    auth:
      key: |
        -----BEGIN OPENSSH PRIVATE KEY-----
        ...
        -----END OPENSSH PRIVATE KEY-----
  - origin: ssh://git@github.com/owner/repo.git
    auth:
      key_path: /path/to/id_ed25519
```

- `repos` must have at least one repo.
- `auth` must match the origin: `user` + `pass` for HTTP(S), and exactly one of `key` or `key_path` otherwise. In Go a
  repo's `Auth` is a `*DoupBotRepoAuth` with exactly one of `HTTPS` or `SSH` set.
- The top-level `auth` is shared: in the resolved view, every repo without an `auth` of its own gets a copy of
  `auth.https` if its origin is `http(s)://`, otherwise of `auth.ssh` (when given), see `DoupBotAuth.ForOrigin`. A
  repo's own `auth` always replaces it whole, the two are never merged.
- `repo_env` (`RepoEnv`) lists the env vars that the doup config of each repo may [reference](#env-var-references), as
  anyone who can commit to a repo can write its config, while the bot's env may hold every repo's secrets. It defaults
  to none. `allow_any` (`RepoEnv.AllowAny`) allows every var, accepting that risk. Pass `bot.RepoEnv.Allows` to
  `WithEnvAllow`. Set it from the env with eg: `DOUP_BOT_REPO_ENV__0=GITHUB_TOKEN` or `DOUP_BOT_REPO_ENV=allow_any`.
- SSH keys must be OpenSSH private keys (`-----BEGIN OPENSSH PRIVATE KEY-----`) without a passphrase.
- A relative `key_path` (from the file or the env) is looked for next to the config file first, then in the current dir.
  With no config file, or from `FromJSON`/`FromYAML`/`FromEnv`, only the current dir is used. A key found in neither
  fails with an `SSHKeyNotFoundError`, listing where it looked.
- After loading, an `SSHAuth`'s `Key` is always set, with `KeyPath` also set, exactly as written, if that is where it
  came from.
- Every `concurrency` limit must be 1 or more, a missing one is filled in with its default (`DefaultConcurrency()`). As
  env values are strings, a string of digits is also accepted, eg: `DOUP_BOT_CONCURRENCY__REPOS=1`.
- `secrets` are what plugins use instead of env vars, see [secrets & the network](#secrets--the-network). Names are
  snake_case, eg: `DOUP_BOT_SECRETS__GITHUB_TOKEN__VALUE='${env:GITHUB_TOKEN}'` &
  `DOUP_BOT_SECRETS__GITHUB_TOKEN__HOSTS__0=api.github.com`. Each is a `BotSecret`: a `Source` (a `value` or an `oidc`
  credential: `azure`, `jfrog`, `aws`, `cloudsmith` or `gcp`, see the schema) & at least one of `Hosts`. A
  `SecretSource` always prints as `Value(<redacted>)`, so logging a config never leaks a secret's value.
- `network.allow`, `network.deny`, & every secret's `hosts`, are [network rules](../doup_proxy/README.md#network-rules),
  checked when the config is loaded (a rule using `${env:...}` only in the resolved view), failing with an
  `InvalidNetworkRuleError`.
- `proxy.cache` (a `ProxyCache`) is the response cache shared by every plugin & every run. It takes `true`/`false` (or
  `"true"`/`"false"` from the env) or its limits in bytes. Its zero value is on, with the default limits; `Options()`
  gives the effective limits.
- `proxy.disabled` (default `false`, `DOUP_BOT_PROXY__DISABLED=true` from the env) turns the proxy off, see
  [disabling the proxy](#disabling-the-proxy). `proxy.cache` & `proxy.image` are then ignored.

## The repo config

```yaml
$schema: https://raw.githubusercontent.com/brad-jones/doup-go/refs/heads/master/projects/doup_config/src/schemas/repo.schema.json
with: # optional, shared by every plugin
  github_token: ${secret:github_token} # the plugin only ever sees a placeholder
platform:
  use: doup:platform-plugin-github@^0.1.0
  with:
    any: plugin specific config
  network: # optional, every public destination by default
    allow: [api.github.com]
ecosystems:
  - use: doup:ecosystem-plugin-cargo@^0.1.0
  - use: acme:ecosystem-plugin-npm@^1
    registry: ghcr.io/acme
    network: { deny: [evil.example.com], cache: false }
  - use: ./plugins/npm.wasm
    with:
      any: plugin specific config
    network: false # no network at all
```

Exactly one `platform` and at least one ecosystem must be given. Each plugin is a `DoupRepoPlugin`:

- `use` is a wkg package reference (`namespace:package` with an optional `@version`), or a path to a `.wasm` module.
  Anything ending in `.wasm` is a path. `DoupRepoPlugin.Reference()` parses it into a `PluginRef`: a `ModulePath`, or a
  `*PackageSpec` whose `Requirement` is a [Masterminds/semver](https://github.com/Masterminds/semver) constraint. **A
  bare version is exact** (`@0.1.0` means `=0.1.0`), use `@^0.1.0` for any compatible version. No version means any
  (`*`).
- `registry` optionally overrides where a package is downloaded from, & is rejected alongside a `.wasm` path:
  `host/prefix` is an OCI registry (`ghcr.io/acme` → `ghcr.io/acme/<namespace>/<package>:<version>`), a bare `host` a
  wasm-pkg registry whose metadata is discovered. Without it, the `doup` namespace maps to `ghcr.io/brad-jones` & any
  other namespace to the user's wkg config.
- `with` is an optional, untyped `map[string]any` handed to the plugin as JSON. The plugin validates it itself. Its
  strings may reference the bot config's secrets as `${secret:NAME}`, see
  [secrets & the network](#secrets--the-network).
- `network` is where the plugin, & every container it runs, may reach (a `*PluginNetwork`): nil for the default (every
  public destination), `false` (`Disabled`) for nothing, or `allow` & `deny` lists of
  [network rules](../doup_proxy/README.md#network-rules) & whether it may use the response `cache` (default `true`, see
  `CacheEnabled()`).
- The top-level `with` is shared by every plugin: in the resolved view it is merged into the `with` of the platform &
  every ecosystem. The merge is shallow, a plugin's own key replaces the shared one whole, even when both are objects.
  Plugins ignore keys they don't know, so a value needed by several plugins (eg: `github_token`) can be given once.
- `DoupRepoPlugin.Name()` is a short, version independent name: the module's file stem (`./a/npm.wasm` → `npm`) or the
  package without its version (`doup:cargo@^1` → `doup-cargo`), with `_` & `:` turned into `-` & the official
  `doup-ecosystem-plugin-`/`doup-platform-plugin-` prefixes dropped (`doup:ecosystem-plugin-cargo` → `cargo`). It
  identifies the plugin's update branches.
- `DoupRepoConfigFile.Plugins()` gives the platform followed by every ecosystem, & `LockPath()` where its lock file
  lives.

### Secrets & the network

Every request a plugin makes, & every container it runs, goes through doup's proxy. `ResolvePlugin(plugin, context)`
turns a plugin of the resolved view into a `*ResolvedPlugin`, what's needed to run it behind the proxy. `context` is a
`ResolveContext`, built from the resolved bot config with `NewResolveContext`.

- Every `${secret:NAME}` in its `With` is replaced by a placeholder (`NewPlaceholder()`: `doup_` & 40 random hex chars),
  fresh for every call & shared by every reference to the same secret. The secrets referenced are returned as
  `[]doupproxy.SessionSecret` for the proxy, which swaps their placeholders for the real values only in the headers of
  requests to their `hosts`. The plugin never sees a secret. `NAME` must match `[a-z][a-z0-9_]*` & `$${secret:` gives a
  literal `${secret:`.
- A secret the bot config doesn't have fails with an `UnknownSecretError`, & a plugin with `network: false` that
  references any with a `SecretsNeedNetworkError`.
- Its `Network` (a `NetworkAccess`) is `NetworkProxied` by default, with `Proxy` holding the rules: every public
  destination with the cache on. The bot config's `network.deny` is always added to its `Deny`, & the bot config's
  `network.allow` (`BotAllow`, when not empty) is a ceiling its own `Allow` can't widen: a destination must match both.

#### Disabling the proxy

A bot admin who trusts every plugin can set `proxy.disabled: true`, which makes `ResolveContext.ProxyDisabled` true &
`ResolvePlugin` give a plugin `NetworkDirect` rather than `NetworkProxied`:

- Each `${secret:NAME}` is replaced by the secret's real value, so the plugin sees it & the secret's `hosts` aren't
  enforced. There are no placeholders & `ResolvedPlugin.Secrets` is empty.
- `network.allow`, `network.deny` & a plugin's own `network` rules are not enforced & nothing is cached.
- A secret minted with OIDC fails with an `OIDCNeedsProxyError`, as only the proxy can mint it.
- A plugin's `network: false` still means no network at all (`NetworkNone`).

Secret references are never resolved by loading the config: both views keep them as written, so anything hashing the
literal view never changes when a secret is rotated. The value of an env var is escaped (`${secret:` becomes
`$${secret:`) as it's inserted into a repo config, so an env var can never smuggle in a secret reference. Only the repo
config takes them, anything looking like one in the bot config is just text.

## The lock file

`DoupLockFile` is `doup.lock`, written by `doup lock` next to the repo config (`DoupRepoConfigFile.LockPath()`) & meant
to be committed. `doup update` only ever runs the exact package versions it pins. Its TOML mirrors wkg's `wkg.lock`
(v1), plus each package's `size`, which lets downloads show their progress:

```toml
# This file is automatically generated by `doup lock`.
# It is not intended for manual editing.
version = 1

[[packages]]
name = "doup:platform-plugin-github"

[[packages.versions]]
requirement = "^0.1.0"
version = "0.1.0"
digest = "sha256:91ab6f3239a5b525b7d3ddca670f4cdabc0863ad1258041845774ee1b35c7425"
size = 1416040
```

- Its zero value is an empty lock. `Find(spec)` matches a plugin by its package name, its `registry` (as written) & its
  version requirement (as Masterminds normalises it, eg: `>= 1.2, < 2` is `>=1.2 <2`), so editing either in the config
  makes the entry stale. `Insert(spec, locked)` replaces the entry for the same requirement.
- Packages are kept sorted, so an unchanged lock serializes identically (`MarshalTOML`), & `Write(path)` writes it
  atomically (a temp file in the same dir, renamed over it).
- `LoadLock(path)` returns nil for a missing file & a `version` other than `1` fails with an
  `UnsupportedLockVersionError`. `ParseLock(data)` parses bytes.

## Environment variables

Any value can be set or overridden with an env var named `<ENV_PREFIX>_<PATH>`. `<PATH>` is the value's path in the
config, upper-cased, with `__` between its segments and array indexes as numbers, the same as .NET's configuration:

```sh
DOUP_BOT_GIT_BACKEND=grit                                    # git_backend
DOUP_BOT_AUTH__HTTPS__PASS=ghp_...                           # auth.https.pass, shared by every https repo
DOUP_BOT_REPOS__0__ORIGIN=https://github.com/owner/repo.git  # repos[0].origin
DOUP_BOT_REPOS__0__AUTH__PASS=ghp_...                        # repos[0].auth.pass
DOUP_BOT_REPOS__0__AUTH__KEY_PATH=./id_ed25519               # repos[0].auth.key_path
DOUP_REPO_PLATFORM__USE=doup:github@^1                       # platform.use
DOUP_REPO_WITH__GITHUB_TOKEN=ghp_...                         # with.github_token, shared by every plugin
DOUP_REPO_ECOSYSTEMS__0__WITH__GITHUB_TOKEN=ghp_...          # ecosystems[0].with.github_token
```

- A single `_` is always part of a key, at any depth. Only `__` goes a level deeper.
- Env values are merged over the file: objects by key and arrays by index, so a var can override one field of an
  existing item or add a new item.
- A segment that is empty, or starts or ends with `_`, fails with an `InvalidEnvVarError`, eg: `DOUP_BOT__X`,
  `DOUP_BOT_X___Y` or `DOUP_BOT_X__`. The error names the var but never includes its value.
- Values are always strings and keys are always lowercased, so keys with capitals can't be set from the env. Numeric &
  boolean settings accept strings for this reason.
- Indexes above 65535 are treated as object keys, so a stray var can't allocate a huge array.
- The schemas reject keys they don't know (other than in `with` config), so a typo, or any other var that shares the
  prefix (eg: `DOUP_BOT_LOG`), fails validation rather than being ignored.

### Per-repo overrides

`WithEnvScope` layers a further prefix over the type's. doup passes `RepoEnvPrefix(index)` (eg: `DOUP_REPO_0`) when
loading the repo config of the bot's `repos[index]`, so one repo can be configured differently from the rest:

```sh
DOUP_REPO_PLATFORM__USE=doup:gitlab@^2     # every repo
DOUP_REPO_0_PLATFORM__USE=doup:github@^1   # just repos[0], wins over the above
```

Like the prefix, the scope is followed by a single `_`. Vars that look like a scope (`DOUP_REPO_<n>_...`) are only ever
read as one, never as part of the `DOUP_REPO` layer, as no top-level key is a number.

## Env var references

String values may reference env vars, so a secret can come from the env without its own `DOUP_*` var:

```yaml
with:
  github_token: ${env:GITHUB_TOKEN} # GITHUB_TOKEN must be set
  api_url: ${env:GITHUB_API_URL:-https://api.github.com} # the default is used when unset or empty
  note: costs $${env:CASH} # a literal `${env:CASH}`
```

- `${env:NAME}` is replaced by the value of `NAME`, which must match `[A-Za-z_][A-Za-z0-9_]*`. An unset var fails with
  an `UnsetEnvVarError`, naming the var & the JSON pointer of the value, eg: `/with/github_token`.
- `${env:NAME:-default}` falls back to `default` when `NAME` is unset or empty, as in a POSIX shell. The default is
  taken literally & ends at the first `}`.
- `$${env:` gives a literal `${env:`. Anything else starting with `${` (eg: `${{ secrets.X }}`, `${FOO}`) is left as it
  is, while a malformed `${env:...}` fails with an `InvalidInterpolationError`, which never includes the value.
- References may appear anywhere in a string, any number of times, and in values set by env vars too, eg:
  `DOUP_BOT_AUTH__HTTPS__PASS='${env:GITHUB_TOKEN}'`. They are resolved in one pass, so a var's value is never itself
  scanned for references. Only values are resolved, never keys.
- They are only resolved in the resolved view (`Merged`, `FromEnv`). The literal view (`File`, `FromFile`, `FromJSON`,
  `FromYAML`) keeps them as written, so saving a config never writes a secret into it.
- Prefer [secrets](#secrets--the-network) for anything a plugin uses to authenticate: a value resolved from an env var
  is handed to the plugin as is.
- A repo's config in bot mode may only reference the vars its bot config's `repo_env` allows, see `WithEnvAllow`. A var
  that is not allowed is never read: a reference to it uses its default if it has one, otherwise it fails with an
  `EnvVarNotAllowedError`. The bot config, & a repo config in local mode, may reference any var.
- Because the literal view must still match the schema, references only work where the schema allows them: any free form
  string (every `with` value, `user`, `pass`, `key_path`, the path of an `origin`) & an SSH `key`. A plugin's `use` &
  `registry` (pinned by `doup lock`), `git_backend`, `concurrency` & the scheme of an `origin` (which picks the kind of
  auth) must be written literally; use their `DOUP_*` env vars to set them from the env instead.

## Errors

Errors are idiomatic Go: anything a caller may want to act on is a typed error, matched with `errors.As`, everything
else is wrapped with `%w` so eg: `errors.Is(err, fs.ErrNotExist)` works. A message never includes a config value, as it
may be a (resolved) secret.

| Error                                                                       | When                                                               |
| --------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| `ErrNoSource` (sentinel)                                                    | `Save()` of a config not loaded from a file, eg: `Merged`.         |
| `*FileError{Path, Err}`                                                     | Wraps any parse, validation or hydration failure of a file.        |
| `*UnsupportedExtensionError`                                                | A file that isn't `.json`, `.yaml` or `.yml`.                      |
| `*SchemaError{Pointer, Message}`                                            | Doesn't match the schema: where (a JSON pointer), never the value. |
| `*InvalidEnvVarError`                                                       | An env var name that isn't a valid path.                           |
| `*UnsetEnvVarError`, `*EnvVarNotAllowedError`, `*InvalidInterpolationError` | A bad `${env:...}` / `${secret:...}` reference.                    |
| `*SSHKeyNotFoundError`, `*InvalidSSHKeyError`, `*EncryptedSSHKeyError`      | A bad SSH key.                                                     |
| `*InvalidNetworkRuleError`                                                  | A network rule that doesn't parse.                                 |
| `*InvalidVersionRequirementError`                                           | `Reference()` of a plugin with a bad `@version`.                   |
| `*UnsupportedLockVersionError`                                              | A lock file from a newer doup.                                     |
| `*UnknownSecretError`, `*SecretsNeedNetworkError`, `*OIDCNeedsProxyError`   | `ResolvePlugin` failures.                                          |

## Adding a field

1. Add it to the schema in [src/schemas/](./src/schemas/), which is the source of truth for editors and for validation.
2. Add the matching field to the Go type, keeping its shape the same as the schema's: a `json` tag with `omitzero` (or
   `omitempty` for a map/slice left out when empty) for anything optional, & an `IsZero()` method on types whose default
   isn't their zero value.
3. If it needs checks the schema can't express, or to load something it refers to, do that in `hydrate()`, leaving
   values that use `${env:...}` alone in the literal view. If it is a default for other values, apply it in
   `applyDefaults()`.
4. Re-export any new type in [lib.go](./lib.go).
5. Add tests, including that it round trips.

## Testing

```sh
task test:unit         # src/*_test.go, no disk access
task test:integration  # tests/, the file system & end to end, through the public API only
```

## Differences from the Rust version

For anyone porting code that used the Rust `doup-config` crate, the API maps across like so:

| Rust                                                              | Go                                                                                                |
| ----------------------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| `ConfigFile` trait, eg: `DoupBotConfigFile::load(...)`            | Generic functions over the `ConfigFile` type set, eg: `Load[DoupBotConfigFile](...)`              |
| `config.save()`, `to_json()`, `to_yaml()`, `to_file()`            | The same methods on each type: `Save()`, `ToJSON()`, `ToYAML()`, `ToFile()`                       |
| `load(start_dir, env_prefix)`, `load_allowing(.., allow)`         | `Load(WithStartDir(dir), WithEnvScope(prefix), WithEnvAllow(allow))`                              |
| `load_or_default`                                                 | `LoadBotOrDefault`                                                                                |
| `load_with_env(env, vars)` (crate private, for tests)             | Public `WithEnviron([]string)`, for both overrides & references                                   |
| `from_json(&str)` / `to_json() -> String`                         | `FromJSON([]byte)` / `ToJSON() ([]byte, error)`, the same for YAML                                |
| `Loaded { file: Option<T>, merged: T }`                           | `Loaded[T]{File *T, Merged *T}`                                                                   |
| `View::Literal` / `View::Resolved`                                | `ViewLiteral` / `ViewResolved`                                                                    |
| `ConfigError` enum, its cause via `source()`                      | Typed errors & `errors.As`, the cause is part of the message & available via `Unwrap`             |
| `Option<T>` fields                                                | Pointers (`*DoupBotAuth`, `*PluginNetwork`) or zero values with an `IsZero()` method              |
| `GitBackendKind` enum                                             | `GitBackend` string type, `GitBackendGitCLI` / `GitBackendGrit`                                   |
| `Concurrency` of `NonZeroUsize`                                   | `Concurrency` of `int`, defaults filled in on load, `DefaultConcurrency()`                        |
| `RepoEnv::AllowAny` / `RepoEnv::Allow(BTreeSet)`                  | `RepoEnv{AllowAny bool, Names []string}` (sorted)                                                 |
| `DoupBotRepoAuth::Https` / `::Ssh`                                | `DoupBotRepoAuth{HTTPS *HTTPSAuth, SSH *SSHAuth}`, exactly one set                                |
| `SshAuth { key: Option<String>, key_path: Option<PathBuf> }`      | `SSHAuth{Key, KeyPath string}`                                                                    |
| `ProxyCache::Off` / `::On(CacheOptions)`                          | `ProxyCache{Off, MaxSize, MaxEntrySize}`, the zero value is on with defaults, `Options()`         |
| `PluginNetwork::Off` / `::On(NetworkRules)`                       | `*PluginNetwork{Disabled, Allow, Deny, Cache *bool}`, nil for the default                         |
| `PluginRef::Module(&Path)` / `::Package(PackageSpec)`             | `PluginRef{ModulePath string, Package *PackageSpec}`                                              |
| `semver::VersionReq`                                              | `*semver.Constraints` from [Masterminds/semver](https://github.com/Masterminds/semver)            |
| `NetworkAccess::None` / `::Direct` / `::Proxied(ResolvedNetwork)` | `NetworkAccess{Mode, Proxy *ResolvedNetwork}`, `NetworkNone` / `NetworkDirect` / `NetworkProxied` |
| `DoupLockFile::from_toml` / `to_toml` / `load` / `write`          | `ParseLock` / `MarshalTOML` / `LoadLock` / `Write`                                                |
| `DoupRepoConfigFile::repo_env_prefix(i)`                          | `RepoEnvPrefix(i)`                                                                                |
| `plugins()` iterator, `lock_path() -> Option<PathBuf>`            | `Plugins() []*DoupRepoPlugin`, `LockPath() string` (empty for none)                               |
| `doup_proxy::rules`, `doup_proxy::spec`, `PLACEHOLDER_PREFIX`     | The [doup_proxy](../doup_proxy/) module                                                           |
| `SecretSource` redacted in its `Debug` impl                       | `SecretSource` redacted by `String`/`GoString`, so by every `fmt` verb                            |

And behaves differently in these ways:

- **Version requirements** use Masterminds semantics rather than Cargo's: **a bare `@1.2.3` means exactly `1.2.3`**,
  write `@^1.2.3` for a compatible range (Cargo read `@1.2.3` as `^1.2.3`). Masterminds also accepts some syntax Cargo
  doesn't, eg: `1.2 - 1.4` & `||`. Lock entries compare the normalised requirement string.
- **Saving YAML** keeps comments, quoting, flow style & key order but, unlike Rust's `yaml-edit`, re-encodes the file,
  so blank lines are dropped & indentation becomes 2 spaces with sequences indented under their key.
- **Generated output**: YAML is block style, with 2 space indents & indented sequences; JSON ends with a newline & has
  sorted map keys.
- **Saving** keeps an existing file's permissions.
- **Schemas** live in [src/schemas/](./src/schemas/) & their `$id`s point at this repo.
- **Error messages** include their cause, as is usual in Go, rather than only describing their own step.
