# doup_git

The git operations doup needs, behind one small API, so the rest of doup never deals with git itself. It shells out to
the `git` executable. Ported from the Rust crate
[`doup-git`](https://github.com/brad-jones/doup/tree/master/projects/git), see
[Differences from the Rust version](#differences-from-the-rust-version).

## Requirements

- `git` **2.31 or newer** on `PATH` (for `GIT_CONFIG_COUNT`), failing with `ErrGitNotInstalled` without it.
- For `SSHAuth`, an OpenSSH `ssh` client on `PATH`, or on Windows, Windows' own OpenSSH at
  `%SystemRoot%\System32\OpenSSH\ssh.exe` (an `SSHNotFoundError` without it).
- The module must keep building with `CGO_ENABLED=0`, so doup cross-compiles easily: never add a dependency that needs
  cgo (or stdlib packages that use it by default, eg: `os/user`). Tests may use cgo (eg: `-race`).

## Usage

```go
import doupgit "github.com/brad-jones/doup-go/projects/doup_git"

repo, err := doupgit.Clone(ctx, doupgit.CloneOptions{
  URL:         "https://github.com/owner/repo.git",
  Destination: "repo",
  Depth:       1,
  Auth:        doupgit.HTTPSAuth{User: "x-access-token", Pass: token},
})

heads, err := repo.RemoteHeads(ctx)                           // like `git ls-remote --symref origin HEAD 'refs/heads/*'`
status, err := repo.BranchStatus(ctx, "doup/foo")             // its own commits' Authors, & whether it's Behind
status, err = repo.BranchStatusIsolated(ctx, "doup/foo", heads) // as above, in a throwaway repo, concurrently
err = repo.DeleteRemoteBranch(ctx, "doup/old")                // like `git push --force-with-lease origin :doup/old`
err = repo.DeleteRemoteBranchAt(ctx, "doup/old", vettedTip)    // as above, with the lease given

worktree, err := repo.WorktreeAdd(ctx, "doup/foo")            // like `git worktree add -B doup/foo <tmp> HEAD`
worktree, err = repo.WorktreeAddAt(ctx, "doup/foo", vettedTip) // as above, with the lease given ("" = must not exist)
defer worktree.Remove(context.WithoutCancel(ctx))             // like `git worktree remove --force`
os.WriteFile(filepath.Join(worktree.Path(), "go.sum"), sum, 0o644)
id, err := worktree.Commit(ctx, "chore(doup): update foo")    // `git add --all && git commit`
err = worktree.PushForce(ctx)                                 // a `--force-with-lease` push
```

Every operation is synchronous, takes a `context.Context` (cancelling it kills git) & fails with a typed error, see
[Errors](#errors). Run operations concurrently with goroutines, see [Concurrency](#concurrency).

`DiscoverLocal(ctx, dir)` finds a repo that's already checked out instead, like `git -C <dir> rev-parse
--show-toplevel`, returning a `LocalRepo` with its working tree's `Root` & the URL of its `Origin`. It changes nothing.
It works from a subdir or a linked worktree, fails with a `NotARepoError` outside a working tree (bare repos included)
and with a `NoOriginError` when there's no `origin` remote. A relative local-path origin (eg: `../origin.git`) is made
absolute against the root, so it can be cloned from anywhere.

`ClonedRepo` keeps the clone's `Auth` in memory (never on disk), so later operations reach `origin` with the same
credentials. `Auth`, `ClonedRepo`, `Worktree` & `LocalRepo` redact secrets for every `fmt` verb & `slog`, & every error
message redacts URLs with `RedactURL`.

`SameRepo(a, b)` & `ParseRemoteLocation(url)` compare & take apart remote URLs whatever the transport:
`git@github.com:a/b.git`, `ssh://git@github.com/a/b` & `https://github.com/a/b.git` are all `github.com` & `a/b`.

### A branch's status

`BranchStatus(ctx, branch)` reports the commits a branch has on top of origin's default branch, & works whatever state
the clone is in (shallow, single-branch, branch created or force-pushed since cloning):

- It fetches only those commits, without file contents: `git fetch --filter=blob:none
  --shallow-exclude=refs/heads/<default> origin +refs/heads/<branch>:refs/remotes/origin/<branch>`. This makes the clone
  a partial clone (`remote.origin.promisor`).
- `Authors` are the `%ae` of those commits, sorted & deduplicated. They're read from the raw commit objects, as `git
  log` hides the parents of a commit on a shallow boundary.
- `Behind` is `false` when the branch's tip is the default branch's tip, or when one of its own commits has the default
  branch's tip as a parent (built on top of it, or merged it in). Otherwise it is `true`.
- A branch whose tip is the default branch's tip (including the default branch itself) has no authors & isn't behind,
  without fetching anything.
- A branch strictly behind the default branch (eg: merged) has no authors & is behind. git refuses a shallow-exclude
  fetch that would send nothing; over smart HTTP (eg: GitHub) that refusal is only `error processing shallow info`.
- **Merges stop the walk.** Shallow boundaries are per commit, so a merge of the default branch into the branch is a
  boundary & the commits behind it are not fetched: the merge's author is listed, the authors before it are not.
- It asks `origin` for the branch's tip first. To inspect many branches, list every tip once with `RemoteHeads` & pass
  it to `BranchStatusIsolated`, which fetches into a throwaway repository (made with the clone's object format, URL &
  credentials, then deleted) instead of the clone. As it never touches the clone, it may run alongside anything else,
  including other calls to it. It doesn't leave a tracking ref behind to lease a later deletion, so pass the listed tip
  to `DeleteRemoteBranchAt`.

### Worktrees

`WorktreeAdd(ctx, branch)` checks `branch` out in a linked worktree in its own temp dir, so the clone's working tree is
never touched & each update starts clean. The branch is created, or reset if the clone already has it, at the clone's
`HEAD` (the default branch). It works from a shallow clone.

- `Commit(ctx, message)` stages every change (`git add --all`) & commits it, returning the new commit's id. It fails
  with `ErrNothingToCommit` when nothing changed.
- `PushForce(ctx)` pushes the branch to the same name on `origin` with `--force-with-lease`. The lease is `origin`'s tip
  of the branch when the worktree was added (or that it didn't exist then), then whatever this worktree last pushed. So
  a branch someone else pushed to or created in the meantime is never overwritten: that fails with a `StaleLeaseError`.
  `WorktreeAddAt(ctx, branch, lease)` takes the lease instead of asking `origin`, eg: the tip the branch was vetted at,
  so a branch someone pushed to since it was vetted is never overwritten either.
- `Remove(ctx)` is `git worktree remove --force`, then deletes the temp dir. Go has no destructors, so **always** call
  it, eg: `defer worktree.Remove(context.WithoutCancel(ctx))`. It's idempotent, & should git fail it still deletes the
  worktree's admin dir (`.git/worktrees/<id>`) & the worktree, so the branch can be checked out again.

Commits are made as `DefaultIdentity()`, `doup[bot] <doup[bot]@users.noreply.github.com>` (`ClonedRepo.Identity()`), for
both author & committer, are never signed, & no hooks run at any step: `core.hooksPath` points at an empty dir, so
neither the user's (eg: a global hooks path) nor the clone's run.

### Deleting branches

`DeleteRemoteBranch(ctx, branch)` deletes `branch` on `origin` with a lease, so a branch someone pushed to since doup
last looked at it is never deleted:

- The lease is the tip last fetched into `refs/remotes/origin/<branch>`, eg: by `BranchStatus` when vetting the branch.
  A branch that was never fetched is leased at the tip `origin` has just before deleting it.
- A branch that moved since fails with a `StaleLeaseError` & is left alone.
- A branch that doesn't exist on `origin`, or that someone else deletes meanwhile, is not an error.
- `origin`'s default branch is never deleted: that fails with a `DeleteDefaultBranchError`.
- The clone's `refs/remotes/origin/<branch>` is deleted too, if it has one, as push only prunes it when the fetch
  refspec covers it, which a `--depth` (so single-branch) clone's does not. Without one, the clone is not written to.
- `pre-push` hooks never run.

`DeleteRemoteBranchAt(ctx, branch, lease)` takes the lease instead, so only reaches `origin` to push the deletion. It
doesn't look up `origin`'s default branch to refuse it (most remotes refuse to delete it themselves), but is otherwise
the same.

Branch names are checked with git's own rules (`git check-ref-format`, plus what `git branch` refuses: a leading `-` &
`HEAD`) before anything else, failing with `ErrEmptyBranch` or an `InvalidBranchError`.

### Update branch names

`UpdateBranch{Plugin, Dependency, Registry, Latest}.String()` names the branch a dependency update is pushed to, always
a valid branch name of the form `doup/<plugin>/<next|latest>/<dependency>-<hash>` (all starting with `BranchPrefix`):

- `<hash>` is a short SHA-256 of the dependency's identity: `Plugin` (pass doup_config's `DoupRepoPlugin.Name()`, a wasm
  module's file stem or a wkg package without its version), `Dependency` & `Registry`. It alone keeps distinct
  dependencies on distinct branches.
- `<plugin>` & `<dependency>` are just for humans, sanitised with git's own rules (a port of gix-validate's
  `name_partial_or_sanitize`) & with `/` replaced, so every branch sits at the same depth & one can never be the
  "directory" of another, which git refuses.

```go
doupgit.UpdateBranch{Plugin: plugin.Name(), Dependency: "serde"}.String() // "doup/cargo/next/serde-<hash>"
```

### Concurrency

Every type is safe for concurrent use, but git itself locks a repository's refs & index while it writes them. Pushes &
deletes of different branches (`PushForce`, `DeleteRemoteBranchAt`), & `BranchStatusIsolated`, may run concurrently on
the same clone & are tested to. Other operations write to the clone (eg: `BranchStatus` fetches into it, `WorktreeAdd`
registers a worktree), so serialise those per clone.

## Authentication

`Auth` is `HTTPSAuth` or `SSHAuth` (or a pointer to one), mirroring doup_config's `DoupBotRepoAuth`, & must suit the
URL's transport or `Clone` fails with an `AuthMismatchError`. Without `Auth`, the user's existing git & ssh setup is
used.

- `HTTPSAuth{User, Pass}`: a basic auth `http.<origin>.extraheader` is passed through `GIT_CONFIG_*` env vars, never in
  args (which `ps` shows), & only for the remote's own origin.
- `SSHAuth{Key}`: the key (an unencrypted OpenSSH private key, Ed25519, ECDSA or RSA) is held by an ssh-agent served
  from doup's own process (`golang.org/x/crypto/ssh/agent`), so it never touches disk. Only the public key & the agent's
  socket live in an owner-only temp dir, deleted after each git command, so a SIGKILL leaves nothing secret behind. git
  runs `ssh -o IdentityAgent=SSH_AUTH_SOCK -o IdentitiesOnly=yes -o ControlPath=none -i <key>.pub -o BatchMode=yes -o
  StrictHostKeyChecking=accept-new` with `SSH_AUTH_SOCK` pointing at the agent, so only this key is ever offered, & a
  multiplexed connection from the user's ssh config is neither reused nor left running.
  - The agent only lists & signs with its key, refusing everything else, including SHA-1 (`ssh-rsa`) RSA signatures
    (`rsa-sha2-256` / `rsa-sha2-512` only).
  - On Windows the agent is a randomly named pipe only the current user may open (via `Microsoft/go-winio`), & the
    command runs Windows' own OpenSSH, because the MSYS ssh bundled with Git for Windows can't reach named pipes. The
    pipe is named in a small `ssh_config` beside the public key & passed with `-F`, as the MSYS shell that runs
    `GIT_SSH_COMMAND` mangles a `\\.\pipe\...` path given via the environment or arguments.

git never prompts: `GIT_TERMINAL_PROMPT=0` stops terminal prompts, a set but empty `GIT_ASKPASS` stops git running an
askpass program (eg: the one VS Code sets, or `core.askPass`/`SSH_ASKPASS`), & `SSH_ASKPASS_REQUIRE=never` stops ssh
running one. Missing or wrong credentials fail with an `AuthenticationFailedError` instead.

## Errors

Errors are idiomatic Go, matched with `errors.Is` (sentinels) & `errors.As` (types). git exits 128 for nearly
everything, so failures are classified by reading its stderr, which `LC_ALL=C` keeps in English; anything unrecognised
is a `*CommandError{Args, ExitCode, Stderr}`. A context cancellation wraps `ctx.Err()`.

| Error                                                                               | When                                                         |
| ----------------------------------------------------------------------------------- | ------------------------------------------------------------ |
| `ErrGitNotInstalled`                                                                | No `git` on `PATH`.                                          |
| `ErrEmptyBranch`, `*InvalidBranchError`                                             | A branch name git refuses.                                   |
| `ErrEmptyCommitMessage`, `ErrNothingToCommit`                                       | `Worktree.Commit` with nothing to say, or nothing to commit. |
| `*InvalidURLError`, `*AuthMismatchError`, `*DestinationNotEmptyError`               | Bad `CloneOptions`, checked before running git.              |
| `ErrEncryptedSSHKey`, `*InvalidSSHKeyError`, `*SSHNotFoundError`                    | An `SSHAuth` that can't be used.                             |
| `*AuthenticationFailedError`, `*RepositoryNotFoundError`, `*RemoteUnreachableError` | Reaching `origin` failed.                                    |
| `*BranchNotFoundError`, `*NoDefaultBranchError`                                     | `origin` has no such branch, or its `HEAD` isn't a branch.   |
| `*StaleLeaseError`, `*PushRejectedError`, `*DeleteDefaultBranchError`               | A push or delete that was refused.                           |
| `*NotARepoError`, `*NoOriginError`                                                  | `DiscoverLocal` found no usable repo.                        |
| `*InvalidCommitError`                                                               | A commit object that couldn't be parsed.                     |
| `*CommandError`                                                                     | Anything else git failed at.                                 |

## Adding an operation

Only add operations doup actually needs:

1. Build its git invocation in [src/invocations.go](./src/invocations.go): secrets only ever go in `env` (see
   `authEnv`), never `args`, & anything reaching `origin` goes through `ClonedRepo.runRemote`, which starts & stops the
   ssh agent.
2. Map its failures to typed errors in [src/classify.go](./src/classify.go), redacting URLs.
3. Add the method in `src/`, validating input up front (eg: `validateBranch`), & re-export anything new in
   [lib.go](./lib.go).
4. Unit test the invocation, parsing & classification in `src/` (no git, no disk), & the behaviour end to end against
   the `file://` fixture in [tests/](./tests/).

## Testing

```sh
task test:unit        # src/, no git & no disk
task test:integration # tests/, runs git against file:// & local smart HTTP remotes, & GitHub over the network
```

The integration tests isolate git from your own config (`GIT_CONFIG_GLOBAL`, `GIT_CONFIG_NOSYSTEM`) & need
`git-http-backend` (shipped with git) & `ssh`. `go test -short` skips the one that clones from GitHub over HTTPS.

The SSH test against GitHub needs a repo & a read-only deploy key for it. It is skipped unless both are set (eg: in the
gitignored `.env` at the repo's root, which `task` loads), & fails in CI (`CI` set) if they are missing:

```sh
DOUP_TEST_SSH_URL=git@github.com:owner/repo.git
DOUP_TEST_SSH_KEY="-----BEGIN OPENSSH PRIVATE KEY-----
...
-----END OPENSSH PRIVATE KEY-----"
```

## Differences from the Rust version

For anyone porting code that used the Rust `doup-git` crate.

### Only the `GitCli` backend was ported

The Rust crate put every operation behind a `GitBackend` trait with two backends, `GitCli` & `Grit` (an in-process git),
held to the same contract tests. Go has no grit, & [go-git](https://github.com/go-git/go-git) (checked against its
`main` & `v6.0.0-beta.2`, Dec 2026) can't do what doup needs:

- Its client has no `--shallow-exclude` (deepen-not is only implemented server side), which `BranchStatus` is built on.
- It can fetch with `--filter=blob:none` but can't then check out a partial clone, as it can't fetch missing blobs.
- Linked worktrees are only in v6's experimental `x/plumbing/worktree`.

So the strategy pattern is gone: there's no `Git`, `GitBackend`, `GitCli` or `Grit`, just functions & methods that run
`git`. doup_config's `git_backend` (`GitBackendKind`) was removed with it; a bot config that still sets it now fails
schema validation.

### API mapping

| Rust                                                                     | Go                                                                                           |
| ------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------- |
| `Git::new(GitCli).clone_repo(&options).await`                            | `Clone(ctx, options)`                                                                        |
| `git.discover_local(dir).await`                                          | `DiscoverLocal(ctx, dir)`                                                                    |
| `CloneOptions::new(url, dest).with_depth(..).with_auth(..)` (a builder)  | `CloneOptions{URL, Destination, Depth, Auth}` (`Depth` 0 = full history)                     |
| `Auth::Https { user, pass }` / `Auth::Ssh { key }`                       | `HTTPSAuth{User, Pass}` / `SSHAuth{Key}`, both implementing the sealed `Auth` interface      |
| `Identity` (configurable)                                                | `Identity{Name, Email}`, always `DefaultIdentity()`                                          |
| `LocalRepo::root()` / `origin()`                                         | `LocalRepo{Root, Origin}`                                                                    |
| `RemoteHeads { default_branch, default_tip, branch_tips }`, `branches()` | `RemoteHeads{DefaultBranch, DefaultTip, BranchTips}`, `Branches()`                           |
| `BranchStatus::authors()` / `is_behind()`                                | `BranchStatus{Authors, Behind}`                                                              |
| `worktree_add_at(branch, Option<&str>)`                                  | `WorktreeAddAt(ctx, branch, lease string)`, `""` for `None` (git's own `--force-with-lease`) |
| `Worktree::push_force()`                                                 | `Worktree.PushForce(ctx)`                                                                    |
| `Worktree::remove()`, or dropping it                                     | `Worktree.Remove(ctx)`; there is no `Drop`, so always call it                                |
| `UpdateBranch::new(&plugin, &dependency, latest)`                        | `UpdateBranch{Plugin: plugin.Name(), Dependency, Registry, Latest}.String()`                 |
| `DOUP_BRANCH_PREFIX`                                                     | `BranchPrefix`                                                                               |
| `same_repo`, `remote_location`, `redact_url`                             | `SameRepo`, `ParseRemoteLocation` (`(RemoteLocation, bool)`), `RedactURL`                    |
| `GitError` enum                                                          | Sentinels & `*XxxError` types, see [Errors](#errors)                                         |
| `GitError::CommandFailed { status, stderr }`                             | `*CommandError{Args, ExitCode, Stderr}`                                                      |
| async on tokio, cancelled by dropping the future                         | Synchronous, cancelled with `ctx`; use goroutines for concurrency                            |

### Not ported, as doup doesn't use them

`list_remote_branches`, `default_branch` (use `RemoteHeads`), `branch_fetch`, `branch_commits`, `branch_authors`,
`branch_is_behind` (use `BranchStatus`), `branch_status_at` (use `BranchStatusIsolated`), the fast-forward only
`Worktree::push` (use `PushForce`), `CloneOptions::with_branch`, `with_identity` (& so `Identity::new` &
`GitError::InvalidIdentity`), and the public `GitCommit` & `RemoteTips`, which are internal now. Add them back if
something needs them. `GitError::NoUniqueCommits` is internal too, as `BranchStatus` turns it into "behind".

Also gone: `GitError::Grit` & `Join` (no grit or tokio), `Io` (wrapped with `%w`, so `errors.Is(err, fs.ErrNotExist)`
works), `InvalidSshPath` (any path can be quoted), `UnsupportedSshKey` (an unsupported key is an `InvalidSSHKeyError`) &
`SshAgent` (wrapped with `%w`).

### Behaviour changes

- **git never prompts.** As well as `GIT_TERMINAL_PROMPT=0`, `GIT_ASKPASS` is set empty & `SSH_ASKPASS_REQUIRE=never`.
  The Rust version would run an askpass program (eg: VS Code's), so could block waiting for a person.
- **`LC_ALL=C`** for every git, so stderr classification also works on systems that aren't in English.
- `SSH_AUTH_SOCK` is set in git's environment instead of being inlined into `GIT_SSH_COMMAND` (a grit workaround), & ssh
  gets `-o ControlPath=none`.
- The Windows agent pipe gets an owner-only security descriptor, rather than the default pipe ACL.
- SSH keys must be in the OpenSSH format (`-----BEGIN OPENSSH PRIVATE KEY-----`), like doup_config demands.
- `CloneOptions.Destination` is made absolute, so the clone keeps working if the process changes dir.
- `UpdateBranch` hashes exactly as Rust did (so existing branches keep their names), except that an empty `Registry` is
  the same as none, where Rust's `Some("")` & `None` hashed differently. The sanitiser is ported from gix-validate's
  current `main`, so the human-readable parts may differ from Rust's pinned version in rare edge cases.
- Unit tests in `src/` never run git or touch disk; the Rust contract tests became the integration tests in `tests/`,
  which add an offline smart HTTP remote (`git http-backend`) to test `HTTPSAuth` without GitHub.
