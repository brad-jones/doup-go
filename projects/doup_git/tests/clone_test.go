package tests

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

func TestClonesTheDefaultBranchWithFullHistory(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	assert.Equal(t, f.path("clone"), repo.Path())
	assert.Equal(t, f.url, repo.URL())
	assert.Nil(t, repo.Auth())
	assert.Equal(t, doupgit.DefaultIdentity(), repo.Identity())
	assert.Equal(t, "two\n", readFile(t, filepath.Join(repo.Path(), "README")))
	assert.Equal(t, "main", headBranch(t, repo.Path()))
	assert.False(t, exists(filepath.Join(repo.Path(), "feature.txt")))
	assert.Equal(t, "2", commitCount(t, repo.Path()))
}

func TestMakesAShallowClone(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	assert.True(t, exists(filepath.Join(repo.Path(), ".git", "shallow")))
	assert.Equal(t, "1", commitCount(t, repo.Path()))
}

func TestClonesIntoAnExistingEmptyDir(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, os.Mkdir(f.path("clone"), 0o755))
	repo := clone(t, f, 0)
	assert.Equal(t, "main", headBranch(t, repo.Path()))
}

func TestClonesIntoARelativeDestination(t *testing.T) {
	f := newFixture(t)
	t.Chdir(f.dir)
	repo, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: f.url, Destination: "clone"})
	require.NoError(t, err)
	assert.True(t, filepath.IsAbs(repo.Path()), repo.Path())
	assert.True(t, exists(filepath.Join(f.path("clone"), "README")))
}

func TestRefusesADestinationThatIsNotEmpty(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, os.Mkdir(f.path("full"), 0o755))
	writeFile(t, filepath.Join(f.path("full"), "file"), "x")
	writeFile(t, f.path("file"), "x")
	for _, dest := range []string{f.path("full"), f.path("file")} {
		_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: f.url, Destination: dest})
		var notEmpty *doupgit.DestinationNotEmptyError
		require.ErrorAs(t, err, &notEmpty, dest)
		assert.Equal(t, dest, notEmpty.Path)
	}
}

func TestReportsAMissingRepositoryAndCleansUp(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, os.Mkdir(f.path("empty"), 0o755))
	for _, dest := range []string{f.path("clone"), f.path("empty")} {
		_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
			URL:         fileURL(f.path("missing.git")),
			Destination: dest,
		})
		var notFound *doupgit.RepositoryNotFoundError
		require.ErrorAs(t, err, &notFound, dest)
	}
	assert.False(t, exists(f.path("clone")))
	entries, err := os.ReadDir(f.path("empty"))
	require.NoError(t, err)
	assert.Empty(t, entries, "an existing destination is left empty")
}

func TestRejectsBadCloneOptionsUpFront(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "never")
	https := doupgit.HTTPSAuth{User: "u", Pass: "p"}
	ssh := doupgit.SSHAuth{Key: "k"}
	for _, c := range []struct {
		url  string
		auth doupgit.Auth
	}{
		{"git@github.com:a/b.git", https},
		{"file:///srv/repo.git", &https},
		{"https://github.com/a/b.git", ssh},
		{"/srv/repo.git", &ssh},
	} {
		_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: c.url, Destination: dest, Auth: c.auth})
		var mismatch *doupgit.AuthMismatchError
		assert.ErrorAs(t, err, &mismatch, c.url)
	}

	_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: "", Destination: dest})
	var invalid *doupgit.InvalidURLError
	assert.ErrorAs(t, err, &invalid)

	_, err = doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: "/srv/repo.git", Destination: dest, Depth: -1})
	assert.Error(t, err)
	assert.False(t, exists(dest))
}

func TestReportsAMissingGit(t *testing.T) {
	f := newFixture(t)
	t.Setenv("PATH", "")
	_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: f.url, Destination: f.path("clone")})
	assert.ErrorIs(t, err, doupgit.ErrGitNotInstalled)
}

func TestHonoursCancellation(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := doupgit.Clone(ctx, doupgit.CloneOptions{URL: f.url, Destination: f.path("clone")})
	assert.ErrorIs(t, err, context.Canceled)
}

func TestDiscoversALocalRepoFromASubdir(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	sub := filepath.Join(repo.Path(), "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	for _, dir := range []string{repo.Path(), sub} {
		local, err := doupgit.DiscoverLocal(context.Background(), dir)
		require.NoError(t, err, dir)
		assert.Equal(t, canonical(t, repo.Path()), canonical(t, local.Root), dir)
		assert.Equal(t, f.url, local.Origin, dir)
	}
}

func TestDiscoversALinkedWorktree(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	git(t, repo.Path(), "doup@example.com", "worktree", "add", "-q", "--detach", "../linked")
	local, err := doupgit.DiscoverLocal(context.Background(), f.path("linked"))
	require.NoError(t, err)
	assert.Equal(t, canonical(t, f.path("linked")), canonical(t, local.Root))
	assert.Equal(t, f.url, local.Origin)
}

func TestDiscoverResolvesARelativeLocalOrigin(t *testing.T) {
	f := newFixture(t)
	git(t, f.path("src"), "doup@example.com", "remote", "add", "origin", "../origin.git")
	local, err := doupgit.DiscoverLocal(context.Background(), f.path("src"))
	require.NoError(t, err)
	assert.Equal(t, canonical(t, f.path("origin.git")), canonical(t, local.Origin))
}

func TestDiscoverReportsARepoWithoutAnOrigin(t *testing.T) {
	f := newFixture(t)
	_, err := doupgit.DiscoverLocal(context.Background(), f.path("src"))
	var noOrigin *doupgit.NoOriginError
	require.ErrorAs(t, err, &noOrigin)
	assert.Equal(t, canonical(t, f.path("src")), canonical(t, noOrigin.Path))
}

func TestDiscoverReportsADirOutsideAnyWorkingTree(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.path("file"), "x")
	for _, dir := range []string{f.path("origin.git"), f.path("file")} {
		_, err := doupgit.DiscoverLocal(context.Background(), dir)
		var notARepo *doupgit.NotARepoError
		assert.ErrorAs(t, err, &notARepo, dir)
	}
	_, err := doupgit.DiscoverLocal(context.Background(), f.path("missing"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	return resolved
}
