# doup_proxy

The proxy every doup plugin reaches the network through. Plugins never see a secret, only a placeholder that the proxy
swaps for the real value in the headers of requests to the secret's hosts. On top of that it enforces each plugin's
allow & deny rules, keeps a shared HTTP response cache & mints short lived credentials with OIDC.

Ported from the Rust crate [`doup-proxy`](https://github.com/brad-jones/doup/tree/master/projects/proxy), see
[Differences from the Rust version](#differences-from-the-rust-version). Like the Rust version it's inspired by
[Dependabot's proxy](https://github.com/dependabot/proxy) & like Dependabot's it's built on
[goproxy](https://github.com/elazarl/goproxy).

## Two ways in, one pipeline

```text
           doup (the host)
┌──────────────────────────────────────────────────┐
│ WASM plugin ──wasi:http──▶ Session.Send ──────────┼──▶ upstream, at the IP the policy allowed
│                               │                  │
│ host-api.run ──┐              ▼                  │
└────────────────┼──── $DOUP_CACHE_DIR/proxy ◀─────┼──┐ bind mount
                 ▼                                    │
 docker:  [internal network doup-<random>, isolated gateway]
          plugin's container ──HTTP(S)_PROXY──▶ doup_proxy (sidecar) ──bridge──▶ upstream
          (trusts /etc/doup/ca.pem)              (MITM with a throwaway CA)
```

- **In process**: the plugin host hands every `wasi:http` request of a WASM plugin to `Session.Send`. The host already
  holds the request in plain text, so there's no MITM, no CA & no docker.
- **As a sidecar** (the `doup_proxy` binary, see [`cmd/main.go`](./cmd/main.go)): every container a plugin runs with
  `host-api.run` gets a proxy of its own, on a new internal docker network that only the two of them are on. The proxy
  is the container's only route anywhere. It intercepts HTTPS with a throwaway CA, so the requests within are treated
  exactly like the in process ones.

Both get the same `SessionSpec` for a plugin, so it sees the same placeholders, rules & cache either way. A bot admin
may turn the proxy off with `proxy.disabled: true` in the bot config, then neither exists: plugins reach the network
directly & get the real secrets.

`Session.Send` handles every request:

1. Upgrades (eg: websockets) & requests with more than one `Host` are refused.
2. The host is resolved & the first address the policy allows is picked, see [Network rules](#network-rules). The
   request is sent to exactly that address, so a second DNS lookup can't send it elsewhere. What a host resolved to is
   remembered for 30 seconds (`CachingResolver`), as a lookup in a docker container can take ~50ms.
3. Placeholders are found in the request's headers, as is or within base64/base64url, eg: the credentials of
   `Authorization: Basic ...`. A request carrying a placeholder to anywhere but its secret's `hosts` is refused, as is
   one in plain HTTP to a public address, where anyone on the way could read it. Otherwise the placeholders are swapped
   for the real values (an OIDC secret is minted on first use).
4. A `GET` may be answered from the [cache](#cache), which only ever sees placeholders.
5. Hop-by-hop headers are dropped both ways, & real secret values in the response's headers (eg: an echoed token) are
   swapped back for their placeholders.
6. Every request is logged as a `LogEntry`, through the session's `LogSink`. URLs never hold a secret.

Connections upstream are reused (`Upstream`), per IP address, scheme, host & port, for up to 30 seconds idle, as a new
one costs a TCP & a TLS handshake, often more than the request itself. HTTP/2 is used where the server offers it, so
requests made at once share one connection. The sidecar offers HTTP/2 within its tunnels too, so clients that speak it
(eg: cargo, through curl) multiplex their requests rather than queueing them on a couple of HTTP/1 connections.

A refused request gets a `403` (or `400`/`421`/`501`) from the proxy itself, with the reason in its `text/plain` body &
the `X-Doup-Reason` header, see `ErrorResponse`. When the upstream can't be reached the error is a `*SendError` that
isn't `Denied`: a container gets a `502` & the host can map its `Err` to a `wasi:http` error code for a WASM plugin.

## Usage

### In process

What the plugin host does with a WASM plugin's `wasi:http` requests:

```go
import doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"

// Once per doup run, shared by every session (& every sidecar, through a bind mount).
dir, err := doupproxy.DefaultCacheDir()
cache, err := doupproxy.OpenResponseCache(dir, botConfig.CacheOptions)
upstream := doupproxy.NewUpstream(nil) // shared, so sessions share connections

// Once per plugin per repo, spec coming from doup_config.
session, err := doupproxy.NewSession(spec, doupproxy.SessionOptions{
  Cache:    cache,
  Upstream: upstream,
  IDTokens: idTokens, // nil, or NewGitHubActions(*token, client) when GithubIDTokenFromEnv() isn't nil
  Log:      func(entry doupproxy.LogEntry) { doupproxy.Trace(logger, plugin, entry) },
})

// For every request, whose context bounds the whole exchange.
resp, err := session.Send(target, req, doupproxy.DefaultTimeouts())
var sendErr *doupproxy.SendError
switch {
case err == nil:
  // stream resp to the plugin, then close resp.Body (which is what stores it in the cache)
case errors.As(err, &sendErr) && sendErr.Denied:
  resp = sendErr.Response() // the plugin gets the proxy's 4xx
  resp.Request = req         // so http.Response.Write leaves out the body of a response to a HEAD
case errors.Is(err, doupproxy.ErrConnectTimeout):
  // eg: wasi:http's ConnectionTimeout, see also ErrResponseTimeout & *net.OpError
}
```

`target` is where the request goes (`TargetFromURL(req.URL)`), only the path & query of `req.URL` are used. A response
body fails with `ErrBodyTimeout` when nothing arrives for `Timeouts.BetweenBytes`. `doup cache info` & `doup cache clear
--proxy` are `ResponseCache.Stats` & `ResponseCache.Clear`, open the cache with a `MaxSize` of `math.MaxUint64` for
those so it doesn't evict anything as it opens.

### As a sidecar

`RunSidecar` (what the image's `/doup_proxy` runs) reads one `ProxyConfig` as a line of JSON from stdin, then writes
`ProxyEvent`s as lines of JSON to stdout:

```jsonc
// stdin, the config holds the secrets, so they're never in the env, the args, `docker inspect` or on disk.
{"listen_address":"10.1.2.3","session":{"id":"...","allow":[],"secrets":[...]},"cache":{"max_size":1073741824,"max_entry_size":104857600}}
// stdout
{"ready":{"version":"0.1.0","ca_cert_pem":"-----BEGIN CERTIFICATE-----\n..."}}
{"log":{"session_id":"...","request_id":"...","method":"GET","url":"https://...","status":200,"decision":"allowed",...}}
// or, when it can't start
{"error":{"message":"invalid config: ..."}}
```

It listens on `listen_address` only (its address on the plugin's network), port `ProxyPort` (3128) unless `port` says
otherwise, keeps its cache in `CacheDir` (`/cache`) when `cache` is set, & mints OIDC secrets with `id_token` when it's
set. It stops once stdin is closed (so it never outlives the host), or on `SIGINT`/`SIGTERM`.

The host (not yet ported, see `doup_plugin_host::network` & `host::container_runner` in the Rust repo) runs the proxy
for each container like so (steps 1 to 3, 6 & 7 are a [doup_container](../doup_container/README.md#sandboxes)
`Sandbox`):

1. Docker Engine 28 or newer is required, for isolated bridge gateways, which keep the host off the plugin's network.
2. Creates an internal network `doup-<random>` with isolated gateways, labelled `dev.doup.managed=true`.
3. Creates the proxy's container on it, aliased `ProxyAlias` (`doup-proxy`), & connects it to the default `bridge`, its
   route to the internet. It runs with every capability dropped, `no-new-privileges`, a read-only root fs, as the cache
   dir's owner, with the cache dir mounted at `CacheDir`.
4. Starts it attached & writes its `ProxyConfig` to its stdin. The config includes the proxy's address on the internal
   network, the only address it listens on.
5. Waits for the `ready` event (or an `error`), then reads a `log` event for every request.
6. Runs the plugin's container on the internal network only, with the CA from the ready event mounted read-only at
   `CACertPath` (`/etc/doup/ca.pem`) & `ProxyEnv()`: `HTTP(S)_PROXY`, `http(s)_proxy`, an empty `NO_PROXY`, &
   `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO` & `REQUESTS_CA_BUNDLE` pointing at the CA.
   These win over the plugin's own env. Tools with settings of their own are up to the plugin, eg: `CARGO_HTTP_CAINFO`.
7. Afterwards, whatever happened, removes the container, closes the proxy's stdin (it exits on EOF), removes the proxy &
   the network. A doup that's killed can leave them behind, find them with `docker network ls --filter
   label=dev.doup.managed=true`.

A plugin with `network: false` gets no proxy & its containers `--network none`. `NewServer` & `NewCertAuthority` are
exported too, for anyone who wants the MITM server without the stdin/stdout protocol.

## Network rules

`ParseRule` parses an entry of an allow or deny list, or of the `hosts` of a secret. A `Rule` is one of:

| Rule                     | Matches                                                  |
| ------------------------ | -------------------------------------------------------- |
| `example.com`            | exactly that host                                        |
| `*.example.com`          | any subdomain of example.com, but not example.com itself |
| `1.2.3.4`, `::1`         | exactly that IP address                                  |
| `10.0.0.0/8`, `fd00::/8` | any IP address in that range                             |
| `example.com:8443`       | a host or IP address, on that port only                  |
| `[::1]:8080`             | an IPv6 address, on that port only                       |

Rules are case insensitive & a trailing dot is ignored. Anything else fails with a `*RuleError`, naming the rule (which
is never a secret) & why.

`Rule.Matches(Destination{Host, Port, IP})` reports whether a request matches: a host rule matches the host the request
was addressed to, a CIDR rule the IP address it is sent to (or the host, when it was addressed to an IP address).
IPv4-mapped IPv6 addresses (`::ffff:10.0.0.1`) are compared as the IPv4 address they map. `IsNonPublicIP` reports
whether an IP is loopback, private, link-local (eg: cloud metadata), reserved or otherwise not on the internet.

A `Policy` (built by `NewSession` from `SessionSpec.Allow`, `Deny` & `BotAllow`) puts them together:

- `deny` always wins. An empty `allow` allows every destination, a non-empty one only those it matches.
- The bot config's `network.allow` (`BotAllow`) works the same way but is a ceiling on top of a plugin's `allow`: when
  it isn't empty a destination must match both, so a repo's config can't widen it.
- Addresses that are not on the internet are refused even when allowed, unless an IP/CIDR rule or a host rule without a
  wildcard (in either list) explicitly allows them. So a plugin can't reach the docker host, other containers or
  `169.254.169.254`, including through DNS that it controls.
- The `hosts` of a plugin's secrets (without a wildcard) count as explicitly allowing their own non-public addresses
  too, eg: a GitHub Enterprise server on a private network, as only the bot config sets them. They never add to `allow`.
- `Policy.Precheck` checks what it can before resolving the host (the sidecar uses it to refuse a `CONNECT` before any
  TLS), `Policy.Resolve` resolves & picks the first allowed address.

## Secrets & OIDC

- `SecretSource` is where a secret's value comes from: its `Value` or an `OIDC` credential minted by the proxy. It
  prints as `Value(<redacted>)` (or `OIDC(<provider>)`) with every `fmt` verb, so it never leaks a secret.
- `SessionSecret` is a secret as a plugin's session takes it: its name, the placeholder the plugin sees in its place
  (`PlaceholderPrefix` & 40 hex chars, at least 16 of `A-Z a-z 0-9 _ -`) & the only hosts it's sent to (at least one).
  Its `Source` is embedded in its JSON as `value` or `oidc`.
- `OIDCCredential` holds exactly one of `Azure`, `Jfrog`, `AWS`, `Cloudsmith` or `GCP`. As JSON it's an object tagged by
  `provider`, eg: `{"provider": "azure", "tenant_id": "t", "client_id": "c"}`, & unknown fields are rejected.

The exchanges (`Exchange`) are the same as Dependabot's proxy: `azure` (Azure DevOps via Entra ID), `jfrog`, `aws`
(CodeArtifact, via `AssumeRoleWithWebIdentity` & SigV4), `cloudsmith` & `gcp` (workload identity federation, optionally
impersonating a service account). The ID token comes from an `IDTokenSource`, `GitHubActions` being GitHub Actions'
(`ACTIONS_ID_TOKEN_REQUEST_URL` & `_TOKEN`, see `GithubIDTokenFromEnv`, which need the `id-token: write` permission). An
`OIDCToken` reuses its token until it's within 5 minutes of expiring (4 for direct GCP tokens), & concurrent requests
wait for the one token. The in process proxy mints one per plugin per repo & every sidecar its own.

The proxy's own requests (OIDC exchanges, ID tokens) aren't a plugin's, so no rules apply to them. They're sent with an
`*http.Client` (`SessionOptions.Client`, by default `DefaultFetchClient()`, which ignores `HTTP(S)_PROXY`).

## Cache

`ResponseCache` is a shared HTTP cache (RFC 9111) of `GET` responses, in `$DOUP_CACHE_DIR/proxy` (by default the OS's
cache dir, eg: `~/.cache/doup/proxy`, see `DefaultCacheDir`). It's shared by the host & every sidecar (bind mounted at
`CacheDir`), & kept between runs of doup. `CacheOptions` bounds it, `DefaultCacheOptions()` being 1 GiB holding
responses of up to 100 MiB.

- Only `200` responses that a shared cache may store are stored. Requests carrying a secret count as authorized, so
  their responses are only stored when explicitly cacheable (eg: `public`). A response that sets a cookie is only stored
  when explicitly cacheable & the cookie is never replayed. `Vary: *` is never stored.
- Whether a response may be stored & how long it's fresh for comes from
  [pquerna/cachecontrol](https://github.com/pquerna/cachecontrol). On top of that (`src/cache_policy.go`): `Vary`, the
  response's `no-cache`, its `Age`, the request's `no-cache`/`Pragma: no-cache`, `max-age`, `min-fresh` & `max-stale`,
  validators & 304s.
- Stale responses are revalidated with `If-None-Match`/`If-Modified-Since`. When the answer can't be used to reuse the
  cached response, it's forgotten & the request is sent again as the plugin made it, so a plugin never gets a `304` it
  didn't ask for.
- Responses larger than `MaxEntrySize` aren't stored, & the least recently used are evicted once it holds more than
  `MaxSize`.
- A response is stored once the plugin has read its body to the end (or to its `Content-Length`), it's abandoned when
  the body is closed before that.
- Several processes use it at once (incl. through Docker Desktop's file sharing), so there's no database: each entry is
  a JSON file (`entries/<sha256 of the URL>.json`, its mtime when it was last used) replaced atomically, & each body a
  file of its own (`bodies/<random>`), so replacing an entry never changes a body someone is reading. Orphaned bodies
  are swept after an hour.

## The image

`ghcr.io/brad-jones/doup-go/proxy:<version>`: a static `doup_proxy` binary `FROM scratch`, for `linux/amd64` &
`linux/arm64`, running as `65534:65534` (the host overrides that with the cache dir's owner).

- `task build:proxy` cross-compiles the binaries on the host with `CGO_ENABLED=0` into
  `dist/doup_proxy/<arch>/doup_proxy`, stamping `Version` with `-ldflags -X` from the Taskfile's `VERSION`. There's no
  build inside docker.
- `task build:proxy:image` packages them with the [Dockerfile](./Dockerfile), for the host's architecture, tagged as the
  image this version of doup runs (`PROXY_IMAGE:VERSION` in the Taskfile). The multi-arch image is `docker buildx build
  --platform linux/amd64,linux/arm64 -f projects/doup_proxy/Dockerfile dist/doup_proxy`.

`scratch` works because nothing needs more than the binary: it's static, trusts Mozilla's roots when there are no system
ones (`golang.org/x/crypto/x509roots/fallback`), Go's own resolver reads the `/etc/resolv.conf` & `/etc/hosts` docker
mounts in, it needs no user database (a numeric `USER`) & logs times in UTC.

## Layout

| File                                  | What                                                                                 |
| ------------------------------------- | ------------------------------------------------------------------------------------ |
| [`lib.go`](./lib.go)                  | The public API, re-exported from `src`.                                              |
| [`cmd/main.go`](./cmd/main.go)        | The `doup_proxy` binary, `RunSidecar` & signal handling.                             |
| `src/rules.go`                        | `Rule`, `ParseRule`, `Destination`, `IsNonPublicIP`.                                 |
| `src/spec.go`                         | The JSON types: secrets, `SessionSpec`, `ProxyConfig`, `ProxyEvent`, `LogEntry`, ... |
| `src/consts.go`                       | `Version`, `ProxyPort`, `ProxyAlias`, `CacheDir`, `CACertPath`, `ProxyEnv`.          |
| `src/policy.go`, `src/resolver.go`    | `Policy`, `SystemResolver`, `CachingResolver`.                                       |
| `src/secrets.go`                      | Finding, checking, injecting & scrubbing placeholders.                               |
| `src/target.go`, `src/upstream.go`    | `Target`, `Upstream` (an `http.Transport` per IP), `Timeouts`.                       |
| `src/cache.go`, `src/cache_policy.go` | `ResponseCache` & RFC 9111 for a shared cache.                                       |
| `src/oidc.go`                         | `IDTokenSource`, `GitHubActions`, `Exchange`, `OIDCToken`.                           |
| `src/session.go`                      | `Session`, `Send`, `SendError`, `ErrorResponse`, `Trace`.                            |
| `src/ca.go`, `src/server.go`          | `CertAuthority`, & `Server`, the MITM server on goproxy.                             |
| `src/sidecar.go`                      | `RunSidecar`: the stdin/stdout protocol.                                             |
| [`tests/`](./tests)                   | Integration & end to end tests, see [Testing](#testing).                             |
| [`Dockerfile`](./Dockerfile)          | The image, packaging the binaries of `task build:proxy`.                             |

## Dependencies

| Dependency                                   | For                                                                                   |
| -------------------------------------------- | ------------------------------------------------------------------------------------- |
| `github.com/elazarl/goproxy`                 | The MITM server: `CONNECT`, intercepting TLS, HTTP/2 within tunnels & signing leaves. |
| `github.com/hashicorp/golang-lru/v2`         | Keeping the 1000 most recently used leaf certificates.                                |
| `github.com/pquerna/cachecontrol`            | Whether a shared cache may store a response & for how long it's fresh.                |
| `github.com/aws/aws-sdk-go-v2` (`signer/v4`) | Signing the CodeArtifact request with SigV4, as Dependabot does.                      |
| `golang.org/x/sync` (`singleflight`)         | Sharing DNS lookups & leaf minting in flight.                                         |
| `golang.org/x/crypto/x509roots/fallback`     | Mozilla's roots, used when the system has none (the scratch image).                   |
| `golang.org/x/net` (`httpguts`)              | Checking a header value is valid once a secret is in it.                              |

Everything else (the OIDC exchanges, the upstream connection pool, the CA, the cache's storage) is the standard library.
Everything builds with `CGO_ENABLED=0`.

## Differences from the Rust version

There's no backwards compatibility with the Rust version: the image, its protocol & the cache's files may all differ.

### Shape

| Rust                                                    | Go                                                                                                    |
| ------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| Features: none (`rules`, `spec`), `client`, `server`    | One module. Go only links what's used, but importing it (eg: `doup_config`) pulls in its dependencies |
| The `doup-proxy` binary, `src/bin/doup-proxy.rs`        | `doup_proxy`, `cmd/main.go`, all of its logic in `RunSidecar` (testable, stops on `SIGINT`/`SIGTERM`) |
| `ghcr.io/brad-jones/doup/proxy`, a musl build in docker | `ghcr.io/brad-jones/doup-go/proxy`, cross-compiled on the host, no build stage                        |
| `VERSION` from `Cargo.toml`                             | `Version()`, stamped with `-ldflags -X`, `dev` otherwise                                              |
| `tracing` events on the `doup::proxy` target, `trace()` | `LogSink func(LogEntry)`, `Trace(*slog.Logger, plugin, entry)`                                        |
| `proxy_env() -> Vec<(&str, String)>`                    | `ProxyEnv() []EnvVar`                                                                                 |

### Types

| Rust                                                   | Go                                                                                   |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------ |
| `Rule::parse` / `parse_rules`                          | `ParseRule` / `ParseRules`                                                           |
| `Destination { host: &str, port, ip: Option<IpAddr> }` | `Destination{Host, Port, IP netip.Addr}`, the zero `netip.Addr` until resolved       |
| `std::net::IpAddr` & a hand rolled CIDR type           | `net/netip`'s `Addr` & `Prefix`. Addresses with a zone (`fe80::1%eth0`) are rejected |
| `OidcCredential` enum tagged by `provider`             | `OIDCCredential` struct of one pointer per provider, `Provider()` names the set one  |
| `SecretSource::Value(String)` / `::Oidc(..)`           | `SecretSource{Value string, OIDC *OIDCCredential}`                                   |
| `#[serde(flatten)] source`                             | `Source SecretSource` tagged `json:",embed"`                                         |
| `CacheOptions::default()`                              | `DefaultCacheOptions()`                                                              |
| `ProxyEvent` enum (`Ready`, `Log`, `Error`)            | `ProxyEvent{Ready, Log, Error}`, one pointer set, the same JSON                      |
| `Option<T>` in `LogEntry`                              | `*T`, still `null` in JSON                                                           |
| `GithubIdToken::from_env() -> Option<Self>`            | `GithubIDTokenFromEnv() *GithubIDToken`                                              |

### Behaviour & internals

| Rust                                                                         | Go                                                                                                                                                |
| ---------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Session::send(target, Request<B>, Timeouts)`, async                         | `Session.Send(target, *http.Request, Timeouts)`, the request's context bounds it, body included                                                   |
| `SendError::Denied` / `::Failed { source }`                                  | `*SendError{Denied, Status, Reason, Err}`, `errors.Is`/`As` see through it, eg: `ErrConnectTimeout`                                               |
| `SessionError` enum                                                          | `*RuleError` (wrapped), `*NoHostsError`, `*PlaceholderError`                                                                                      |
| `error_chain()`                                                              | Gone, Go's wrapped errors already read as a chain                                                                                                 |
| `Upstream`: a hand rolled hyper pool (~500 lines)                            | An `http.Transport` per IP; net/http retries requests a stale connection never sent                                                               |
| A lock held while connecting to a possibly HTTP/2 server                     | The same, `firstDial` in `src/upstream.go`, net/http would otherwise dial once per waiting request                                                |
| `Timeouts::between_bytes`, measured while polled                             | Only runs while a `Read` waits, so a slow reader is never timed out                                                                               |
| `Timeouts::connect` bounding the dial itself                                 | Bounds the request's wait for a connection; each dial is also bounded to 30s (net/http dials apart from the request)                              |
| `Resolver`: `Arc<dyn Fn(String) -> BoxFuture>`                               | `func(ctx, host) ([]netip.Addr, error)`, `CachingResolver` shares lookups with `singleflight`                                                     |
| `Policy::check` / `precheck` -> `Option<String>`                             | `string`, empty when allowed. `Resolve` returns the `Destination`                                                                                 |
| `Fetch` trait & `DirectFetch` for the proxy's requests                       | An `*http.Client`, resolving with the system resolver rather than `CachingResolver`                                                               |
| `IdTokenSource` trait, `GithubActions`                                       | `IDTokenSource` interface (taking a context), `GitHubActions`                                                                                     |
| `OidcError` enum                                                             | `ErrNoIDToken`, `*OIDCStatusError`, `*OIDCResponseError`, `*ExpiresTooSoonError`, wrapped errors                                                  |
| SigV4 hand rolled, tested with AWS's test suite                              | `aws-sdk-go-v2/aws/signer/v4`                                                                                                                     |
| STS's XML read with a hand rolled `xml_tag`                                  | `encoding/xml`, expecting STS's real `AssumeRoleWithWebIdentityResult>Credentials` nesting                                                        |
| `http-cache-semantics` `CachePolicy`, serialised                             | Our own `cachePolicy` on `pquerna/cachecontrol`; no `stale-while-revalidate`/`stale-if-error`                                                     |
| `Lookup::Fresh` / `::Stale`                                                  | `Lookup` returns `(*CachedResponse, *StaleResponse)`, at most one set                                                                             |
| `CacheWriter` aborts on `Drop`                                               | `Finish` or `Abort` must be called; `Send`'s response body does it as it's read or closed                                                         |
| A response is stored once its body says it has ended                         | Once read to `io.EOF` or to its `Content-Length`                                                                                                  |
| `etcetera`'s cache dir                                                       | `os.UserCacheDir()`, eg: `~/Library/Caches` on macOS & `%LocalAppData%` on Windows                                                                |
| `HeaderValue::set_sensitive` on injected headers                             | No equivalent in Go                                                                                                                               |
| CA & leaves with `rcgen`: 1 year CA, 7 day leaves sharing one key, 1000 kept | A `crypto/x509` CA valid for 2 years (backdated a month); goproxy signs the leaves (a year each, a key per host derived from the CA's), 1000 kept |
| hyper's HTTP/1 & HTTP/2 servers & `rustls`                                   | goproxy, with `AllowHTTP2`. It also accepts plain HTTP (& h2c) inside a `CONNECT` tunnel, treated as an `http` target                             |
| The `CONNECT` target in the inner service's closure                          | `ctx.UserData`, which goproxy carries to every request in the tunnel                                                                              |
| `tests/server.rs`, a docker test in the plugin host                          | `tests/` & `src/session_test.go` (all of `server.rs`'s scenarios & more), & a docker test of the image here                                       |
| `tests/bench.rs`, against crates.io                                          | `tests/bench_test.go`, the same crates, scenarios & output, see [Benchmarks](#benchmarks)                                                         |
| `bench_cargo_through_the_sidecar`, in the plugin host                        | Not ported, it needs the plugin host's sidecar orchestration, port it with the host                                                               |

## Testing

```sh
task test:unit         # src/, pure logic only
task test:integration  # tests/: sockets, the file system & docker
```

- Unit tests (`src/*_test.go`) cover the rules, policy, secrets, cache policy, OIDC exchanges (against a fake
  `http.RoundTripper`), the CA & the session's refusals, none of which touch the network or the file system.
- [`tests/`](./tests) drives the MITM server end to end against local upstreams (HTTP & HTTPS, HTTP/1 & HTTP/2), the
  session's timeouts & OIDC secrets, the on disk cache, & `RunSidecar` over pipes.
- `tests/docker_test.go` runs the real image as the host would (attached, config on stdin, locked down, as the cache
  dir's owner), with upstreams on the host it reaches as `host.docker.internal`. It needs `DOUP_TEST_PROXY_IMAGE`, which
  `task test:integration` sets after building the image with `task build:proxy:image`. A plain `go test` skips it (or
  fails it when `CI` is set).

### Benchmarks

`tests/bench_test.go` measures the in process proxy (as WASM plugins use it) against the real crates.io sparse index,
with & without the cache, fetching the index file of every crate in `tests/support/bench_crates.txt`. It's a port of the
Rust crate's `tests/bench.rs` & matches the Zig port's `tests/bench_test.zig`: the same crates (those of the Rust doup's
`Cargo.lock`), the same five runs & the same output, so results compare with both. It needs the network, so it's skipped
unless `DOUP_BENCH=1`:

```sh
task bench:proxy  # DOUP_BENCH_CONCURRENCY (default 8) sets how many requests are in flight at once
```

```text
590 index files, 8 at a time
no cache, 1st                n=590  wall=  15.84s p50=  60.1ms p90= 682.7ms max=1488.6ms hit=0 revalidated=0 miss=0 bypass=590
no cache, 2nd (same session) n=590  wall=   6.34s p50=  67.5ms p90= 104.6ms max= 702.8ms hit=0 revalidated=0 miss=0 bypass=590
cold cache                   n=590  wall=  15.23s p50=  75.1ms p90= 663.4ms max=1370.2ms hit=0 revalidated=0 miss=590 bypass=0
warm cache                   n=590  wall=   0.72s p50=   0.0ms p90=   0.1ms max= 678.6ms hit=579 revalidated=11 miss=0 bypass=0
warm cache, new session      n=590  wall=   0.08s p50=   0.0ms p90=   0.3ms max=  67.7ms hit=590 revalidated=0 miss=0 bypass=0
```

Durations are each request's `LogEntry.DurationMS` (until its response's headers), `wall` the whole run. It runs without
`-race`, which would slow it down. The index is behind a CDN, so expect a fair bit of variance between runs.

Rust's other benchmark, `cargo update` in a container through a real sidecar compared to no proxy at all, lives in the
plugin host & needs its sidecar orchestration, so it's left for when the host is ported.
