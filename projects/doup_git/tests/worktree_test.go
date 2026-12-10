package tests

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

const branch = "doup/cargo/serde"

func addWorktree(t *testing.T, repo *doupgit.ClonedRepo, branch string) *doupgit.Worktree {
	t.Helper()
	worktree, err := repo.WorktreeAdd(context.Background(), branch)
	require.NoError(t, err)
	t.Cleanup(func() { _ = worktree.Remove(context.Background()) })
	return worktree
}

func addWorktreeAt(t *testing.T, repo *doupgit.ClonedRepo, branch, lease string) *doupgit.Worktree {
	t.Helper()
	worktree, err := repo.WorktreeAddAt(context.Background(), branch, lease)
	require.NoError(t, err)
	t.Cleanup(func() { _ = worktree.Remove(context.Background()) })
	return worktree
}

func write(t *testing.T, worktree *doupgit.Worktree, name, contents string) {
	t.Helper()
	writeFile(t, filepath.Join(worktree.Path(), name), contents)
}

func commit(t *testing.T, worktree *doupgit.Worktree, message string) string {
	t.Helper()
	id, err := worktree.Commit(context.Background(), message)
	require.NoError(t, err)
	return id
}

func TestAddsAWorktreeOnANewBranchAtTheClonesHead(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	tmp := isolateTempDir(t)
	worktree := addWorktree(t, repo, branch)
	assert.NotEqual(t, repo.Path(), worktree.Path())
	assert.Equal(t, branch, worktree.Branch())
	assert.Same(t, repo, worktree.Repo())
	assert.Equal(t, branch, headBranch(t, worktree.Path()))
	assert.Equal(t, "two\n", readFile(t, filepath.Join(worktree.Path(), "README")))
	assert.False(t, exists(filepath.Join(worktree.Path(), "feature.txt")))
	assert.Equal(t, "main", headBranch(t, repo.Path()))
	assert.Equal(t, 2, worktreeCount(t, repo.Path()))

	require.NoError(t, worktree.Remove(context.Background()))
	assert.False(t, exists(worktree.Path()))
	assertEmptyDir(t, tmp)
	assert.Equal(t, 1, worktreeCount(t, repo.Path()))
	assert.Empty(t, f.tip(branch), "nothing is pushed until asked")
	require.NoError(t, worktree.Remove(context.Background()), "removing twice does nothing")

	// The branch is no longer checked out anywhere, so can be again.
	addWorktree(t, repo, branch)
}

func TestCommitsEveryChangeAndPushesANewBranch(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	write(t, worktree, "README", "three\n")
	write(t, worktree, "new.txt", "new\n")

	id := commit(t, worktree, "chore(doup): update serde")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, id, f.tip(branch))
	assert.Equal(t, map[string]string{"README": "three", "new.txt": "new"}, f.files(id))
	assert.Equal(t,
		fmt.Sprintf("doup[bot] <%s>\ndoup[bot] <%s>\n%s\nchore(doup): update serde", ourEmail, ourEmail, f.tip("main")),
		f.show(id, "%an <%ae>%n%cn <%ce>%n%P%n%B"),
	)

	// Deletions are committed too.
	require.NoError(t, os.Remove(filepath.Join(worktree.Path(), "new.txt")))
	id = commit(t, worktree, "remove")
	assert.NotEqual(t, id, f.tip(branch), "not pushed yet")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, map[string]string{"README": "three"}, f.files(id))
}

func TestRefusesToCommitNothing(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	_, err := worktree.Commit(context.Background(), "x")
	assert.ErrorIs(t, err, doupgit.ErrNothingToCommit)
	write(t, worktree, "README", "three\n")
	_, err = worktree.Commit(context.Background(), " \n")
	assert.ErrorIs(t, err, doupgit.ErrEmptyCommitMessage)
}

func TestRejectsInvalidBranchNames(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	_, err := repo.WorktreeAdd(context.Background(), " ")
	assert.ErrorIs(t, err, doupgit.ErrEmptyBranch)
	for _, name := range []string{"a..b", "-x", "a b", "x.lock", "HEAD", "a@{b", "a/", "~x"} {
		for _, add := range []func() (*doupgit.Worktree, error){
			func() (*doupgit.Worktree, error) { return repo.WorktreeAdd(context.Background(), name) },
			func() (*doupgit.Worktree, error) { return repo.WorktreeAddAt(context.Background(), name, "") },
		} {
			_, err := add()
			var invalid *doupgit.InvalidBranchError
			require.ErrorAs(t, err, &invalid, name)
			assert.Equal(t, name, invalid.Branch)
		}
	}
}

func TestPushForceOverwritesTheBranchItWasAddedAt(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, "someone@example.com", "theirs")
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	write(t, worktree, "README", "three\n")
	id := commit(t, worktree, "ours")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, id, f.tip(branch))
}

func TestPushForceRefusesABranchMovedSinceTheWorktreeWasAdded(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, "someone@example.com", "theirs")
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	f.commit(branch, "someone@example.com", "moved")
	moved := f.tip(branch)
	write(t, worktree, "README", "three\n")
	commit(t, worktree, "ours")
	err := worktree.PushForce(context.Background())
	var stale *doupgit.StaleLeaseError
	require.ErrorAs(t, err, &stale)
	assert.Equal(t, branch, stale.Branch)
	assert.Equal(t, moved, f.tip(branch))
}

func TestPushForceRefusesABranchCreatedSinceTheWorktreeWasAdded(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	f.commit(branch, "someone@example.com", "created")
	created := f.tip(branch)
	write(t, worktree, "README", "three\n")
	commit(t, worktree, "ours")
	var stale *doupgit.StaleLeaseError
	require.ErrorAs(t, worktree.PushForce(context.Background()), &stale)
	assert.Equal(t, created, f.tip(branch))
}

func TestTheLeaseFollowsEachPush(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	worktree := addWorktree(t, repo, branch)
	write(t, worktree, "README", "three\n")
	commit(t, worktree, "first")
	require.NoError(t, worktree.PushForce(context.Background()))
	write(t, worktree, "README", "four\n")
	second := commit(t, worktree, "second")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, second, f.tip(branch))
	require.NoError(t, worktree.Remove(context.Background()))

	// A new worktree resets the branch to HEAD, so this is the doup update case.
	worktree = addWorktree(t, repo, branch)
	assert.Equal(t, "two\n", readFile(t, filepath.Join(worktree.Path(), "README")))
	write(t, worktree, "README", "five\n")
	third := commit(t, worktree, "third")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, third, f.tip(branch))
	assert.Equal(t, f.tip("main"), f.show(branch, "%P"))
	// Commits doup pushed are recognised as doup's own.
	assert.Equal(t, []string{repo.Identity().Email}, status(t, repo, branch).Authors)
}

func TestPushForceHonoursAGivenLease(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, "someone@example.com", "theirs")
	vetted := f.tip(branch)
	repo := shallowClone(t, f)

	worktree := addWorktreeAt(t, repo, branch, vetted)
	write(t, worktree, "README", "three\n")
	ours := commit(t, worktree, "ours")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, ours, f.tip(branch))
	require.NoError(t, worktree.Remove(context.Background()))

	// The branch has moved on from what was vetted, or was vetted as not existing.
	for _, lease := range []string{vetted, ""} {
		worktree := addWorktreeAt(t, repo, branch, lease)
		write(t, worktree, "README", "four\n")
		commit(t, worktree, "again")
		var stale *doupgit.StaleLeaseError
		require.ErrorAs(t, worktree.PushForce(context.Background()), &stale, lease)
		assert.Equal(t, ours, f.tip(branch))
		require.NoError(t, worktree.Remove(context.Background()))
	}
}

func TestNeverRunsHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks are shell scripts")
	}
	f := newFixture(t)
	repo := shallowClone(t, f)
	ran := f.path("hook-ran")
	hooks := filepath.Join(f.dir, "global-hooks")
	require.NoError(t, os.Mkdir(hooks, 0o755))
	global := f.path("gitconfig-with-hooks")
	writeFile(t, global, fmt.Sprintf("[core]\n\thooksPath = %s\n", hooks))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	// A file:// origin's receive-pack runs here too, but its hooks are the server's, not doup's.
	require.NoError(t, os.Mkdir(f.path("origin-hooks"), 0o755))
	f.remoteGit("config", "core.hooksPath", f.path("origin-hooks"))
	for _, dir := range []string{filepath.Join(repo.Path(), ".git", "hooks"), hooks} {
		for _, hook := range []string{
			"post-checkout", "pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-push",
			"reference-transaction",
		} {
			path := filepath.Join(dir, hook)
			script := fmt.Sprintf("#!/bin/sh\necho %s >> '%s'\nexit 1\n", hook, ran)
			require.NoError(t, os.WriteFile(path, []byte(script), 0o755))
		}
	}

	worktree := addWorktree(t, repo, branch)
	write(t, worktree, "README", "three\n")
	commit(t, worktree, "x")
	require.NoError(t, worktree.PushForce(context.Background()))
	require.NoError(t, worktree.Remove(context.Background()))
	assert.False(t, exists(ran), "hooks ran")
}

func TestPushesAndDeletesBranchesConcurrently(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	branches := []string{"doup/c0", "doup/c1", "doup/c2", "doup/c3"}
	var worktrees []*doupgit.Worktree
	for _, branch := range branches {
		worktree := addWorktreeAt(t, repo, branch, "")
		write(t, worktree, "README", branch+"\n")
		commit(t, worktree, branch)
		worktrees = append(worktrees, worktree)
	}

	var wg sync.WaitGroup
	for _, worktree := range worktrees {
		wg.Go(func() { assert.NoError(t, worktree.PushForce(context.Background())) })
	}
	wg.Wait()
	for _, worktree := range worktrees {
		require.NoError(t, worktree.Remove(context.Background()))
	}

	for _, branch := range branches {
		tip := f.tip(branch)
		require.NotEmpty(t, tip)
		wg.Go(func() { assert.NoError(t, repo.DeleteRemoteBranchAt(context.Background(), branch, tip)) })
	}
	wg.Wait()
	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"feature", "main"}, heads.Branches())
}
