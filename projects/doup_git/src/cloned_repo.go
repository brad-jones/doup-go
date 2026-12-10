package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// CloneOptions is what to clone, where to put it, and how to authenticate.
type CloneOptions struct {
	// URL is the remote to clone, which becomes the clone's `origin`.
	URL string

	// Destination is where to clone to. It must not exist, or be an empty dir. A relative path is made absolute
	// against the current dir.
	Destination string

	// Depth makes a shallow clone holding only this many commits of history. 0 clones every commit.
	Depth int

	// Auth authenticates against the remote, & must suit its URL: HTTPSAuth for `http(s)://`, SSHAuth for SSH. When
	// nil, the user's existing git & ssh setup is used.
	Auth Auth
}

// ClonedRepo is a repository that Clone just cloned, with operations that act on it. It is safe for concurrent use,
// though git itself may refuse concurrent operations that write to the clone, see the README.
//
// The clone's Auth is kept in memory, as it is never written into the clone itself, so that later operations can
// reach origin with the same credentials. Likewise its Identity is only ever handed to the commands that commit,
// never written to config.
type ClonedRepo struct {
	path     string
	url      string
	auth     Auth
	identity Identity
}

// Clone clones a repository as described by options, returning a handle to the new clone.
func Clone(ctx context.Context, options CloneOptions) (*ClonedRepo, error) {
	options.Auth = normalizeAuth(options.Auth)
	if err := validateCloneOptions(&options); err != nil {
		return nil, err
	}
	agent, err := newSSHAgentFor(options.Auth)
	if err != nil {
		return nil, err
	}
	defer func() { _ = agent.Close() }()
	inv, err := cloneInvocation(options, agent)
	if err != nil {
		return nil, err
	}
	if _, err := run(ctx, inv, classifyCloneFailure(options)); err != nil {
		return nil, err
	}
	return &ClonedRepo{
		path:     options.Destination,
		url:      options.URL,
		auth:     options.Auth,
		identity: DefaultIdentity(),
	}, nil
}

// validateCloneOptions rejects bad options up front, making Destination absolute.
func validateCloneOptions(options *CloneOptions) error {
	remote, err := parseRemoteURL(options.URL)
	if err != nil {
		return err
	}
	if err := checkAuthMatches(options.URL, remote, options.Auth); err != nil {
		return err
	}
	if options.Depth < 0 {
		return fmt.Errorf("clone depth must not be negative, got %d", options.Depth)
	}
	if options.Destination, err = filepath.Abs(options.Destination); err != nil {
		return fmt.Errorf("resolve clone destination: %w", err)
	}
	return ensureEmptyDestination(options.Destination)
}

// checkAuthMatches rejects auth that can't be used with remote, eg: SSHAuth for an `https://` URL.
func checkAuthMatches(url string, remote remoteURL, auth Auth) error {
	if auth == nil {
		return nil
	}
	_, isHTTPS := auth.(HTTPSAuth)
	_, isSSH := auth.(SSHAuth)
	if (isHTTPS && remote.kind == remoteHTTP) || (isSSH && remote.kind == remoteSSH) {
		return nil
	}
	return &AuthMismatchError{URL: RedactURL(url), Auth: auth.kind()}
}

func ensureEmptyDestination(path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check clone destination: %w", err)
	}
	if !info.IsDir() {
		return &DestinationNotEmptyError{Path: path}
	}
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("check clone destination: %w", err)
	}
	defer func() { _ = dir.Close() }()
	if _, err := dir.Readdirnames(1); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("check clone destination: %w", err)
		}
		return &DestinationNotEmptyError{Path: path}
	}
	return nil
}

// Path is the clone's working tree.
func (r *ClonedRepo) Path() string { return r.path }

// URL is the URL the repository was cloned from, which is its `origin` remote.
func (r *ClonedRepo) URL() string { return r.url }

// Auth is the credentials the repository was cloned with, reused to reach origin. Nil when there were none.
func (r *ClonedRepo) Auth() Auth { return r.auth }

// Identity is who commits made in this clone's worktrees are attributed to.
func (r *ClonedRepo) Identity() Identity { return r.identity }

func (r ClonedRepo) String() string {
	return fmt.Sprintf("ClonedRepo{Path: %q, URL: %q, Auth: %v}", r.path, RedactURL(r.url), r.auth)
}

func (r ClonedRepo) GoString() string { return r.String() }

func (r ClonedRepo) Format(f fmt.State, verb rune) { formatRedacted(f, verb, r.String()) }

func (r ClonedRepo) LogValue() slog.Value {
	return slog.GroupValue(slog.String("path", r.path), slog.String("url", RedactURL(r.url)))
}

// RemoteHeads asks origin for its default branch & the tip of every one of its branches, like `git ls-remote --symref
// origin HEAD 'refs/heads/*'`, in a single request.
//
// Pass it to BranchStatusIsolated to inspect many branches without asking origin for each one's tip.
//
// Fails with a NoDefaultBranchError when origin's `HEAD` does not point at a branch.
func (r *ClonedRepo) RemoteHeads(ctx context.Context) (RemoteHeads, error) {
	stdout, err := r.runRemote(ctx, lsRemoteHeadsInvocation, nil)
	if err != nil {
		return RemoteHeads{}, err
	}
	heads, ok := parseRemoteHeads(string(stdout))
	if !ok {
		return RemoteHeads{}, &NoDefaultBranchError{URL: RedactURL(r.url)}
	}
	return heads, nil
}

// remoteTips asks origin for its default branch & the tips of it and of branch (unless it is empty), like `git
// ls-remote --symref origin HEAD refs/heads/<branch>`.
func (r *ClonedRepo) remoteTips(ctx context.Context, branch string) (remoteTips, error) {
	build := func(repo *ClonedRepo, agent *sshAgent) (invocation, error) {
		return lsRemoteTipsInvocation(repo, branch, agent)
	}
	stdout, err := r.runRemote(ctx, build, nil)
	if err != nil {
		return remoteTips{}, err
	}
	heads, ok := parseRemoteHeads(string(stdout))
	if !ok {
		return remoteTips{}, &NoDefaultBranchError{URL: RedactURL(r.url)}
	}
	return heads.tips(branch), nil
}

// runRemote runs the invocation build makes to reach origin, through an ssh agent for SSHAuth. A nil classify
// recognises the failures any command reaching origin can have.
func (r *ClonedRepo) runRemote(
	ctx context.Context,
	build func(*ClonedRepo, *sshAgent) (invocation, error),
	classify classifier,
) ([]byte, error) {
	agent, err := newSSHAgentFor(r.auth)
	if err != nil {
		return nil, err
	}
	defer func() { _ = agent.Close() }()
	inv, err := build(r, agent)
	if err != nil {
		return nil, err
	}
	if classify == nil {
		classify = func(stderr string) error { return classifyFailure(r.url, stderr) }
	}
	return run(ctx, inv, classify)
}

// trackingTip is the full hex id of the clone's `refs/remotes/origin/<branch>`, false when there is no such ref,
// without reaching origin.
func (r *ClonedRepo) trackingTip(ctx context.Context, branch string) (string, bool, error) {
	ref := "refs/remotes/origin/" + branch + "^{commit}"
	stdout, err := run(ctx, localInvocation(r, "rev-parse", "--quiet", "--verify", "--end-of-options", ref), nil)
	// `--verify --quiet` exits 1, saying nothing, when the ref does not exist.
	if exitedWith(err, 1) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(trimNewline(stdout)), true, nil
}

// validateBranch checks branch is a name a branch can have, with git's own rules, before using it.
func validateBranch(ctx context.Context, branch string) error {
	if isBlank(branch) {
		return ErrEmptyBranch
	}
	// What `git branch` refuses on top of `git check-ref-format`.
	if branch[0] == '-' || branch == "HEAD" {
		return &InvalidBranchError{Branch: branch}
	}
	_, err := run(ctx, invocation{args: []string{"check-ref-format", "refs/heads/" + branch}}, nil)
	if exitedWith(err, 1) {
		return &InvalidBranchError{Branch: branch}
	}
	return err
}
