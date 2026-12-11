# doup_container

The containers doup needs, behind one small API, so the rest of doup never deals with docker itself. Today it talks to
the Docker Engine API with [moby's client](https://pkg.go.dev/github.com/moby/moby/client), but nothing about docker
leaks out of it (no moby types, no docker networks or ids), so the backend could change (eg: to
[libcontainer](https://github.com/opencontainers/runc/tree/main/libcontainer), with no daemon at all) without changing
its users.

It's what the plugin host builds `host-api.run` on: the Rust doup did this inside its plugin host, with
[testcontainers](https://crates.io/crates/testcontainers) & [bollard](https://crates.io/crates/bollard), see
[Differences from the Rust & Zig versions](#differences-from-the-rust--zig-versions).

## Requirements

- A Docker daemon, found the way the docker CLI finds it: `DOCKER_HOST` (with `DOCKER_TLS_VERIFY` & `DOCKER_CERT_PATH`),
  else the current context (`DOCKER_CONTEXT`, else `currentContext` in `$DOCKER_CONFIG/config.json`, eg: Docker
  Desktop's `desktop-linux`), else the default socket. `ssh://` hosts & a context's own TLS material aren't supported.
- **Docker Engine 28 or newer** for a [Sandbox](#sandboxes) (isolated bridge gateways), an `*EngineTooOldError`
  otherwise. `Run` works with older engines (anything speaking API 1.40+).
- Linux containers only. Podman's Docker API may work for `Run`, but not for sandboxes or the reaper.
- The module must keep building with `CGO_ENABLED=0`, so doup cross-compiles easily. Tests may use cgo (eg: `-race`).

## Usage

```go
import doupcontainer "github.com/brad-jones/doup-go/projects/doup_container"

// Once per doup run.
engine, err := doupcontainer.Connect(ctx, doupcontainer.Options{Logger: logger})
defer engine.Close(context.WithoutCancel(ctx)) // removes anything of this engine's still around

// Runs a container to completion, then removes it.
result, err := engine.Run(ctx, doupcontainer.Spec{
  Image:      "docker.io/library/rust:slim",
  Command:    []string{"sh", "/container-init/update.sh"}, // argv, there's no implicit shell
  Env:        []string{"CARGO_HOME=/container-cache/cargo"},
  WorkingDir: "/workspace",
  User:       doupcontainer.OwnerOf(workspace), // so what it writes stays the workspace owner's
  Mounts: []doupcontainer.Mount{
    {Source: workspace, Target: "/workspace"},
    {Source: initDir, Target: "/container-init", ReadOnly: true},
  },
  Network: doupcontainer.NetworkNone, // the zero value, NetworkDirect for the daemon's default network
  Output:  func(stream doupcontainer.Stream, line string) { logger.Debug(line, "stream", stream) },
})
var exit *doupcontainer.ExitError
switch {
case err == nil:
  // result.Stdout & result.Stderr, collected separately
case errors.As(err, &exit):
  // a non-zero exit: exit.ExitCode, exit.Stdout, exit.Stderr
case errors.Is(err, context.DeadlineExceeded):
  // ctx's deadline passed: the container was killed & removed
}
```

`Run` blocks until the container exits & always removes it, however it ended. Bound it with ctx (eg: 30 minutes, the
pull included): once ctx is done the container is killed & removed, & `ctx.Err()` returned. A `Spec`:

| Field        | Is                                                                                                      |
| ------------ | ------------------------------------------------------------------------------------------------------- |
| `Image`      | Required. Pulled when the daemon doesn't have it, with the docker CLI's credentials (see below).        |
| `Entrypoint` | Overrides the image's entrypoint when not empty.                                                        |
| `Command`    | The argv given to the entrypoint, the image's default when empty.                                       |
| `Env`        | `KEY=value`. A repeated key's last value wins, so appending to a caller's `Env` forces a value.         |
| `WorkingDir` | Absolute, the image's default when empty.                                                               |
| `User`       | `uid[:gid]` or a name the image knows, see `OwnerOf`.                                                   |
| `Mounts`     | Host paths (absolute & existing) bound into the container, optionally read-only.                        |
| `Network`    | `NetworkNone` (the zero value, so a forgotten field is offline) or `NetworkDirect`.                     |
| `Hardened`   | Drops every capability, forbids gaining privileges (`no-new-privileges`) & makes the root fs read-only. |
| `Output`     | Called with every line written, as it's written (eg: to log it). The output is collected regardless.    |

Images are pulled once, even when many calls want the same image at once. Credentials come from the docker config like
the docker CLI's (`auths`, `credsStore` & `credHelpers`, ie: `docker login` & credential helpers), a registry without
any is pulled from anonymously.

### Sandboxes

What a plugin with network access gets: its containers can't reach anything but a **gateway** container (doup's proxy,
see [doup_proxy](../doup_proxy/README.md#as-a-sidecar)), which can reach the network.

```go
sandbox, err := engine.NewSandbox(ctx, doupcontainer.SandboxSpec{
  Gateway: doupcontainer.Spec{
    Image:    proxyImage,
    User:     doupcontainer.OwnerOf(cacheDir),
    Mounts:   []doupcontainer.Mount{{Source: cacheDir, Target: doupproxy.CacheDir}},
    Hardened: true,
    Output:   func(_ doupcontainer.Stream, line string) { logger.Debug(line) }, // its stderr
  },
  GatewayAlias: doupproxy.ProxyAlias, // what the jobs reach it by
})
defer sandbox.Close(context.WithoutCancel(ctx))

// Configure it over its stdin (nothing secret is in its env, args or `docker inspect`), & read its stdout.
config.ListenAddress = sandbox.GatewayAddress() // its address on the sandbox's network
json.NewEncoder(sandbox.Stdin()).Encode(config)
events := bufio.NewScanner(sandbox.Stdout()) // must be read, or the gateway blocks once it has written enough

result, err := sandbox.Run(ctx, spec) // as engine.Run, but its only route anywhere is the gateway
```

A sandbox is a new internal network (`doup-<random>`) with **isolated gateways**, so the host has no address on it & the
jobs can't reach the host's services. The gateway is on it (with its alias) & on the daemon's default network, its route
to everywhere else. The gateway starts attached (its stdin, stdout & stderr), so nothing it writes is missed. `Done()`
is closed once it exits.

`Close` kills the sandbox's running jobs (their `Run` fails), closes the gateway's stdin (giving it 5 seconds to exit,
eg: doup_proxy stops on EOF) before killing it, & removes the network. A sandbox's `Spec.Network` (job or gateway) is
ignored.

### Cleanup

Leaving containers behind was a known problem of the Rust doup, so there are three layers:

1. **Explicit removal.** Every container is removed as soon as it's done, with a context that isn't cancelled (but is
   bounded to 30 seconds), so a cancelled run still cleans up. `Sandbox.Close` removes a sandbox, `Engine.Close`
   anything of the engine's still around (eg: a sandbox that wasn't closed). Failures are logged as warnings.
2. **The reaper**, for when doup can't clean up: a [Ryuk](https://github.com/testcontainers/moby-ryuk) container
   (`DefaultReaperImage`) started in the background alongside the first container, that nothing waits for. The engine
   holds a connection to it, & 10 seconds after that drops (doup exited, however: SIGKILL, a crash, the power going)
   Ryuk removes everything labelled with the engine's session. When it can't be started a warning is logged & doup
   carries on without it (`WaitReaper` says why, for those who care). It needs the daemon's socket mounted, worked out
   from the daemon's address (Docker Desktop's is always `/var/run/docker.sock`), see `ReaperOptions` to override that,
   run it privileged (eg: for SELinux), use a mirror of its image or turn it off (eg: Podman, a remote daemon).
3. **`Prune`** removes the containers & networks of every session with no reaper running (but the engine's own), for eg:
   a `doup cleanup` command. A doup still running with its reaper disabled loses its containers too.

Everything is labelled `dev.doup.managed=true` & `dev.doup.session=<session>` (`ManagedLabel`, `SessionLabel`,
`Engine.Session()`), so it can be found with eg: `docker ps -a --filter label=dev.doup.managed`. Reapers are labelled
`dev.doup.reaper=<session>` instead, & remove themselves once done.

### Errors

| Error                     | When                                                                                     |
| ------------------------- | ---------------------------------------------------------------------------------------- |
| `*DaemonUnreachableError` | `Connect` can't reach the daemon, with its `Host`.                                       |
| `*InvalidSpecError`       | A `Spec` (or `SandboxSpec`) can't be run as is, eg: no image, a relative mount or `FOO`. |
| `*ImagePullError`         | An image is missing & can't be pulled.                                                   |
| `*ExitError`              | The command exited non-zero, holding the `Result` (its exit code & output).              |
| `*EngineTooOldError`      | `NewSandbox` on a daemon older than Docker Engine 28.                                    |
| `ErrClosed`               | The `Engine` (or `Sandbox`) has been closed.                                             |
| `context` errors          | ctx was done first, the container was killed & removed.                                  |

Anything else is the daemon's error, wrapped with what was being done (eg: `start a container of busybox: ...`).

### Concurrency

`Engine` & `Sandbox` are safe for concurrent use: run containers concurrently with goroutines. Each `Run` blocks only
its caller. `Output` is called from one goroutine per container.

## Layout

| File                 | Is                                                                                |
| -------------------- | --------------------------------------------------------------------------------- |
| [`lib.go`](./lib.go) | The public API, re-exported from `src`.                                           |
| `src/engine.go`      | `Engine`, `Connect`, `Close` & removing things.                                   |
| `src/host.go`        | Finding the daemon, docker contexts included.                                     |
| `src/spec.go`        | `Spec`, its validation & its translation into what the daemon is asked to create. |
| `src/run.go`         | `Run`: create, wait & attach, start, collect, remove.                             |
| `src/output.go`      | Splitting output into lines for `Spec.Output`.                                    |
| `src/sandbox.go`     | `Sandbox`: its network, gateway & jobs.                                           |
| `src/images.go`      | Pulling images, shared between callers, with registry credentials.                |
| `src/reaper.go`      | The reaper: starting Ryuk & its protocol.                                         |
| `src/prune.go`       | `Prune`, & `Engine.Close`'s sweep.                                                |
| `src/version.go`     | The Docker Engine 28 check of sandboxes.                                          |
| `src/owner_*.go`     | `OwnerOf`, unix & otherwise.                                                      |
| `src/labels.go`      | The labels everything is found by.                                                |
| `src/errors.go`      | The errors.                                                                       |
| [`tests/`](./tests)  | Integration tests, against a real Docker daemon.                                  |

## Dependencies

| Module                                                                                    | For                                                               |
| ----------------------------------------------------------------------------------------- | ----------------------------------------------------------------- |
| [`github.com/moby/moby/client`](https://pkg.go.dev/github.com/moby/moby/client)           | The Docker Engine API (`github.com/docker/docker` is deprecated). |
| [`github.com/moby/moby/api`](https://pkg.go.dev/github.com/moby/moby/api)                 | Its types, & `stdcopy` to split stdout from stderr.               |
| [`github.com/docker/go-sdk/context`](https://pkg.go.dev/github.com/docker/go-sdk/context) | Docker CLI contexts, which moby's client doesn't read.            |
| [`github.com/docker/go-sdk/config`](https://pkg.go.dev/github.com/docker/go-sdk/config)   | Registry credentials, credential helpers included.                |
| [`golang.org/x/sync/singleflight`](https://pkg.go.dev/golang.org/x/sync/singleflight)     | Sharing concurrent pulls of an image.                             |

The moby client is `v0.x` & the go-sdk modules are alphas, so breaking changes are possible on upgrades: they're pinned
& only this module needs to change with them.

[testcontainers-go](https://golang.testcontainers.org) was considered & rejected: it can't attach to a container's stdin
(the proxy's config), merges stdout & stderr, can't set a network's driver options (isolated gateways) & its reaper
can't be used on its own. Ryuk is used directly instead, its protocol is a line of TCP.

## Testing

```sh
task test:unit         # src/: specs, output lines, the reaper's protocol, docker contexts & pulls (a fake daemon)
task test:integration  # tests/: against the local Docker daemon, with busybox:stable
```

The integration tests skip without a reachable daemon, unless `CI` is set (then they fail). They need Docker Engine 28+
for sandboxes, pull `busybox:stable` & the reaper's image, & check every test leaves nothing behind. The reaper's test
SIGKILLs a helper process (the test binary, see `TestMain`) & waits for Ryuk to remove what it left. The sandbox's test
runs an HTTP server on every interface of the host, to prove the gateway can reach it & the jobs can't.

## Differences from the Rust & Zig versions

- **A module of its own** rather than part of the plugin host, & intent based: `Run` & `Sandbox` rather than networks &
  containers. Zig's `doup_docker` was a hand written Docker API client, with the lifecycle left to its plugin host, here
  the lifecycle lives in this module & the API client is moby's.
- **The proxy isn't known here.** The plugin host combines a `Sandbox` with doup_proxy's protocol (its config, `ready`
  event, CA & `ProxyEnv()`), which was `SidecarProxy` in Rust.
- **The reaper** is new: Rust relied on `Drop` (nothing on SIGKILL) & Zig on its `defer`s.
- **Registry credentials** are new: Rust & Zig only pulled anonymously.
- **Mounts & the user are the caller's**: `/workspace`, `/container-init` & `/container-cache` are the plugin host's
  idea, as is truncating stderr for the guest.
- `Env` is `KEY=value` with the last value winning, rather than a list of pairs, & a timeout is ctx's deadline.
