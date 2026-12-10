package src

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// LocalRepo is a repository already checked out on this machine, found by DiscoverLocal. Only its location & origin
// are read; doup never changes it.
type LocalRepo struct {
	// Root is the top of the working tree, like `git rev-parse --show-toplevel`.
	Root string

	// Origin is the URL of the `origin` remote, as configured (`insteadOf` rewrites are not applied). A relative local
	// path is made absolute against Root, as that is what git resolves it against, so it works from anywhere.
	Origin string
}

func (r LocalRepo) String() string {
	return fmt.Sprintf("LocalRepo{Root: %q, Origin: %q}", r.Root, RedactURL(r.Origin))
}

func (r LocalRepo) GoString() string { return r.String() }

func (r LocalRepo) Format(f fmt.State, verb rune) { formatRedacted(f, verb, r.String()) }

func (r LocalRepo) LogValue() slog.Value {
	return slog.GroupValue(slog.String("root", r.Root), slog.String("origin", RedactURL(r.Origin)))
}

// DiscoverLocal finds the git repository checked out at, or above, dir & reads its `origin` remote, without changing
// it, like `git -C <dir> rev-parse --show-toplevel` then `git config --get remote.origin.url`. A relative dir is taken
// from the current dir. Works from a subdir of the working tree, & in a linked worktree.
//
// Fails with a NotARepoError when dir is not inside a working tree (bare repositories included), or a NoOriginError
// when the repository has no `origin` remote.
func DiscoverLocal(ctx context.Context, dir string) (*LocalRepo, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", dir, err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("discover a git repository: %w", err)
	}
	if !info.IsDir() {
		return nil, &NotARepoError{Path: dir}
	}

	stdout, err := run(ctx, invocation{args: []string{"rev-parse", "--show-toplevel"}, dir: dir}, classifyNotARepo(dir))
	if err != nil {
		return nil, err
	}
	// Empty, rather than an error, inside a bare repository's dir on some versions of git.
	root := string(trimNewline(stdout))
	if root == "" {
		return nil, &NotARepoError{Path: dir}
	}
	root = filepath.Clean(root)

	stdout, err = run(ctx, invocation{args: []string{"config", "--get", "remote.origin.url"}, dir: root}, nil)
	// `--get` exits 1, saying nothing, when the key is not set.
	if err != nil && !exitedWith(err, 1) {
		return nil, err
	}
	origin := string(trimNewline(stdout))
	if strings.TrimSpace(origin) == "" {
		return nil, &NoOriginError{Path: root}
	}
	return newLocalRepo(root, origin), nil
}

func newLocalRepo(root, origin string) *LocalRepo {
	if isLocalRelative(origin, filepath.IsAbs) {
		origin = filepath.Join(root, origin)
	}
	return &LocalRepo{Root: root, Origin: origin}
}
