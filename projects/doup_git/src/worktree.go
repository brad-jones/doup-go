package src

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Worktree is a linked worktree of a ClonedRepo with one branch checked out, made by ClonedRepo.WorktreeAdd, in which
// to commit changes & push them to origin. It is safe for concurrent use.
//
// Go has no destructors, so always Remove it when done, eg: `defer worktree.Remove(context.WithoutCancel(ctx))`.
type Worktree struct {
	repo   *ClonedRepo
	branch string
	// dir is a temp dir holding the worktree, at `<dir>/worktree`, & an always empty hooks path, at `<dir>/hooks`.
	dir  string
	path string

	mu sync.Mutex
	// lease is what origin's branch was last seen to point at: when the worktree was added, then after each push.
	// Empty when the branch did not exist.
	lease   string
	removed bool
}

// WorktreeAdd checks out branch in a new linked worktree in a temp dir, like `git worktree add --no-track -B <branch>
// <tmp> HEAD`, leaving this clone's own working tree alone, so each update starts clean.
//
// The branch starts at the clone's `HEAD` (the default branch), replacing any local branch of that name. origin's tip
// of branch is recorded first, as the lease for Worktree.PushForce.
//
// Hooks never run in the worktree & its commits are never signed, whatever the user's git config says.
//
// Fails with ErrEmptyBranch or an InvalidBranchError when branch is not a valid name, or another error when origin
// can't be reached or the worktree can't be created, eg: because branch is already checked out in this clone.
func (r *ClonedRepo) WorktreeAdd(ctx context.Context, branch string) (*Worktree, error) {
	if err := validateBranch(ctx, branch); err != nil {
		return nil, err
	}
	tips, err := r.remoteTips(ctx, branch)
	if err != nil {
		return nil, err
	}
	return r.worktreeAddAt(ctx, branch, tips.branchTip)
}

// WorktreeAddAt is WorktreeAdd with the lease given rather than looked up, so origin is not reached:
// Worktree.PushForce only overwrites origin's branch while it is still at lease, or while it still does not exist
// when lease is empty.
//
// Pass the tip the branch was vetted at (eg: by BranchStatusIsolated), so a branch that someone pushed to since is
// never overwritten.
func (r *ClonedRepo) WorktreeAddAt(ctx context.Context, branch, lease string) (*Worktree, error) {
	if err := validateBranch(ctx, branch); err != nil {
		return nil, err
	}
	return r.worktreeAddAt(ctx, branch, lease)
}

func (r *ClonedRepo) worktreeAddAt(ctx context.Context, branch, lease string) (*Worktree, error) {
	dir, err := os.MkdirTemp("", "doup-worktree-")
	if err != nil {
		return nil, fmt.Errorf("create a worktree dir: %w", err)
	}
	worktree := &Worktree{repo: r, branch: branch, dir: dir, path: filepath.Join(dir, "worktree"), lease: lease}
	if _, err := run(ctx, worktreeAddInvocation(worktree), nil); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return worktree, nil
}

// Path is the worktree's working tree.
func (w *Worktree) Path() string { return w.path }

// Branch is the branch checked out in the worktree, & pushed to on origin.
func (w *Worktree) Branch() string { return w.branch }

// Repo is the clone this is a worktree of.
func (w *Worktree) Repo() *ClonedRepo { return w.repo }

func (w *Worktree) String() string {
	return fmt.Sprintf("Worktree{Path: %q, Branch: %q, Repo: %v}", w.path, w.branch, w.repo)
}

func (w *Worktree) GoString() string { return w.String() }

func (w *Worktree) Format(f fmt.State, verb rune) { formatRedacted(f, verb, w.String()) }

func (w *Worktree) LogValue() slog.Value {
	return slog.GroupValue(slog.String("path", w.path), slog.String("branch", w.branch))
}

// hooksPath never holds any hooks, so the user's own (eg: a global `core.hooksPath`) never run in the worktree.
func (w *Worktree) hooksPath() string { return filepath.Join(w.dir, "hooks") }

// Commit stages every change in the worktree (new, modified & deleted files) & commits it to the branch as the clone's
// Identity, like `git add --all && git commit --no-verify`, returning the new commit's full hex id.
//
// Fails with ErrEmptyCommitMessage for a blank message, or ErrNothingToCommit when the worktree has no changes.
func (w *Worktree) Commit(ctx context.Context, message string) (string, error) {
	if isBlank(message) {
		return "", ErrEmptyCommitMessage
	}
	if _, err := run(ctx, worktreeInvocation(w, "add", "--all"), nil); err != nil {
		return "", err
	}
	// Exits 1 when something is staged.
	_, err := run(ctx, worktreeInvocation(w, "diff", "--cached", "--quiet"), nil)
	if err == nil {
		return "", ErrNothingToCommit
	}
	if !exitedWith(err, 1) {
		return "", err
	}
	if _, err := run(ctx, commitInvocation(w, message), nil); err != nil {
		return "", err
	}
	return w.tip(ctx)
}

// PushForce overwrites the branch on origin with the worktree's, creating it if needed, like `git push
// --force-with-lease=refs/heads/<branch>:<lease> origin <branch>`.
//
// The lease is origin's tip when the worktree was added (or that it did not exist then), or the one given to
// WorktreeAddAt, then whatever this worktree last pushed. So a branch someone else has pushed to or created since is
// never overwritten: that fails with a StaleLeaseError. A PushRejectedError means origin refused the update for
// another reason.
func (w *Worktree) PushForce(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Pushing this exact id means the lease is what was pushed.
	id, err := w.tip(ctx)
	if err != nil {
		return err
	}
	agent, err := newSSHAgentFor(w.repo.auth)
	if err != nil {
		return err
	}
	defer func() { _ = agent.Close() }()
	inv, err := pushInvocation(w, id, w.lease, agent)
	if err != nil {
		return err
	}
	if _, err := run(ctx, inv, classifyPushFailure(w.repo.url, w.branch)); err != nil {
		return err
	}
	w.lease = id
	return nil
}

// tip is the full hex id the worktree's branch points at.
func (w *Worktree) tip(ctx context.Context) (string, error) {
	inv := worktreeInvocation(w, "rev-parse", "--verify", "--end-of-options", "refs/heads/"+w.branch)
	stdout, err := run(ctx, inv, nil)
	if err != nil {
		return "", err
	}
	return string(trimNewline(stdout)), nil
}

// Remove deletes the worktree & unregisters it from its clone, like `git worktree remove --force`, discarding anything
// not pushed. The branch itself is left in the clone, which may check it out again. Calling it again does nothing.
//
// Should git fail, the worktree is still removed on disk (its admin dir in the clone, then the worktree), & git's
// error is returned.
func (w *Worktree) Remove(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.removed {
		return nil
	}
	w.removed = true
	_, err := run(ctx, worktreeRemoveInvocation(w), nil)
	if err != nil {
		if admin, ok := adminDir(w.path); ok {
			_ = os.RemoveAll(admin)
		}
	}
	return errors.Join(err, os.RemoveAll(w.dir))
}

// adminDir is the admin dir that the linked worktree at path is registered under (`<clone>/.git/worktrees/<id>`),
// read from its `.git` file.
//
// Only a dir directly under a `worktrees` dir is returned, so a damaged `.git` file can never point the caller at
// anything else to delete.
func adminDir(path string) (string, bool) {
	contents, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return "", false
	}
	return parseAdminDir(path, string(contents))
}

// parseAdminDir reads the admin dir from the contents of the `.git` file of the linked worktree at path.
func parseAdminDir(path, gitFile string) (string, bool) {
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(gitFile), "gitdir:")
	if !ok {
		return "", false
	}
	admin := strings.TrimSpace(gitdir)
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(path, admin)
	}
	admin = filepath.Clean(admin)
	parent := filepath.Dir(admin)
	if filepath.Base(parent) != "worktrees" || parent == admin {
		return "", false
	}
	return admin, true
}
