package src

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewLocalRepoResolvesRelativeLocalOriginsAgainstTheRoot(t *testing.T) {
	root := filepath.FromSlash("/work/repo")
	assert.Equal(t, filepath.FromSlash("/work/origin.git"), newLocalRepo(root, "../origin.git").Origin)
	for _, url := range []string{
		"file:///srv/origin.git",
		"git@github.com:a/b.git",
		"https://github.com/a/b.git",
		filepath.Join(root, "abs.git"),
	} {
		assert.Equal(t, url, newLocalRepo(root, url).Origin, url)
	}
}

func TestParseAdminDirOnlyTrustsDirsUnderWorktrees(t *testing.T) {
	path := filepath.FromSlash("/w/worktree")
	admin, ok := parseAdminDir(path, "gitdir: "+filepath.FromSlash("/repo/.git/worktrees/x")+"\n")
	assert.True(t, ok)
	assert.Equal(t, filepath.FromSlash("/repo/.git/worktrees/x"), admin)

	admin, ok = parseAdminDir(path, "gitdir: ../repo/.git/worktrees/x")
	assert.True(t, ok)
	assert.Equal(t, filepath.FromSlash("/w/repo/.git/worktrees/x"), admin)

	for _, bad := range []string{"gitdir: /repo/.git", "gitdir: /", "gitdir: /home/me", "nonsense", ""} {
		_, ok := parseAdminDir(path, filepath.FromSlash(bad))
		assert.False(t, ok, bad)
	}
}
