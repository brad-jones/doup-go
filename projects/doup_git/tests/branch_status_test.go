package tests

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

func status(t *testing.T, repo *doupgit.ClonedRepo, branch string) doupgit.BranchStatus {
	t.Helper()
	status, err := repo.BranchStatus(context.Background(), branch)
	require.NoError(t, err, branch)
	return status
}

func TestListsEveryRemoteHeadAtOnce(t *testing.T) {
	f := newFixture(t)
	f.addBranch("doup/same")
	repo := shallowClone(t, f)
	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "main", heads.DefaultBranch)
	assert.Equal(t, f.tip("main"), heads.DefaultTip)
	assert.Equal(t, []string{"doup/same", "feature", "main"}, heads.Branches())
	assert.Equal(t, f.tip("feature"), heads.BranchTips["feature"])
	assert.Equal(t, heads.DefaultTip, heads.BranchTips["doup/same"])

	// Asks origin, not the shallow, single-branch clone's tracking refs.
	f.addBranch("later")
	heads, err = repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"doup/same", "feature", "later", "main"}, heads.Branches())
}

func TestReportsARemoteThatHasGoneAway(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	require.NoError(t, os.RemoveAll(f.path("origin.git")))
	_, err := repo.RemoteHeads(context.Background())
	var notFound *doupgit.RepositoryNotFoundError
	assert.ErrorAs(t, err, &notFound)
}

func TestListsOnlyABranchsOwnAuthorsFromAShallowClone(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	assert.Equal(t, doupgit.BranchStatus{Authors: []string{"doup@example.com"}}, status(t, repo, "feature"))
}

func TestListsOnlyABranchsOwnAuthorsFromAFullClone(t *testing.T) {
	f := newFixture(t)
	repo := clone(t, f, 0)
	f.commit("feature", "amy@example.com", "more")
	assert.Equal(t, []string{"amy@example.com", "doup@example.com"}, status(t, repo, "feature").Authors)
	// The default branch's own history must not be cut short.
	assert.Equal(t, "2", commitCount(t, repo.Path()))
}

func TestListsAuthorsSortedAndDeduplicated(t *testing.T) {
	f := newFixture(t)
	f.commit("feature", "zed@example.com", "z1")
	f.commit("feature", "amy@example.com", "a1")
	f.commit("feature", "zed@example.com", "z2")
	repo := shallowClone(t, f)
	assert.Equal(t,
		[]string{"amy@example.com", "doup@example.com", "zed@example.com"},
		status(t, repo, "feature").Authors,
	)
}

func TestIgnoresCommitsAddedToTheDefaultBranchLater(t *testing.T) {
	f := newFixture(t)
	f.commit("main", "late@example.com", "late")
	repo := shallowClone(t, f)
	assert.Equal(t, doupgit.BranchStatus{Authors: []string{"doup@example.com"}, Behind: true}, status(t, repo, "feature"))
}

func TestFetchesBranchesCreatedOrMovedAfterCloning(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	assert.Equal(t, []string{"doup@example.com"}, status(t, repo, "feature").Authors)
	f.commit("feature", "amy@example.com", "moved")
	f.commit("later", "bob@example.com", "created")
	assert.Equal(t, []string{"amy@example.com", "doup@example.com"}, status(t, repo, "feature").Authors)
	assert.Equal(t, []string{"bob@example.com"}, status(t, repo, "later").Authors)
}

func TestStopsAtAMergeFromTheDefaultBranch(t *testing.T) {
	f := newFixture(t)
	f.commit("main", "late@example.com", "late")
	f.mergeMainInto("feature", "merger@example.com")
	f.commit("feature", "amy@example.com", "after")
	repo := shallowClone(t, f)
	// doup@example.com authored `feature`, behind the merge, so is not listed.
	assert.Equal(t, doupgit.BranchStatus{Authors: []string{"amy@example.com", "merger@example.com"}},
		status(t, repo, "feature"))
	assert.Equal(t, f.tip("feature"), trackingTip(repo, "feature"), "fetched into the clone")
}

func TestABranchAtTheDefaultBranchsTipHasNoAuthorsAndIsNotBehind(t *testing.T) {
	f := newFixture(t)
	f.addBranch("same")
	repo := shallowClone(t, f)
	for _, branch := range []string{"main", "same"} {
		assert.Equal(t, doupgit.BranchStatus{}, status(t, repo, branch), branch)
	}
	assert.Empty(t, trackingTip(repo, "same"), "nothing is fetched")
}

func TestABranchBehindTheDefaultBranchHasNoAuthors(t *testing.T) {
	f := newFixture(t)
	f.addBranch("merged")
	f.commit("main", "late@example.com", "late")
	repo := shallowClone(t, f)
	assert.Equal(t, doupgit.BranchStatus{Behind: true}, status(t, repo, "merged"))
	assert.True(t, status(t, repo, "feature").Behind)
}

func TestABranchWithTheDefaultBranchMergedInIsNotBehind(t *testing.T) {
	f := newFixture(t)
	f.commit("main", "late@example.com", "late")
	f.mergeMainInto("feature", "merger@example.com")
	f.commit("feature", "amy@example.com", "after")
	repo := shallowClone(t, f)
	assert.False(t, status(t, repo, "feature").Behind)
	f.commit("main", "later@example.com", "later")
	assert.True(t, status(t, repo, "feature").Behind)
}

func TestReportsUnknownAndBlankBranches(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	_, err := repo.BranchStatus(context.Background(), "nope")
	var notFound *doupgit.BranchNotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, "nope", notFound.Branch)
	_, err = repo.BranchStatus(context.Background(), " ")
	assert.ErrorIs(t, err, doupgit.ErrEmptyBranch)
}

func TestReportsABranchsStatusWithoutTouchingTheClone(t *testing.T) {
	f := newFixture(t)
	f.addBranch("merged")
	f.addBranch("same-as-main")
	f.commit("feature", "amy@example.com", "more")
	f.commit("main", "late@example.com", "late")
	f.mergeMainInto("merging", "merger@example.com")
	repo := shallowClone(t, f)
	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	tmp := isolateTempDir(t)

	// All at once, as nothing is shared.
	branches := []string{"feature", "merged", "main", "merging", "same-as-main"}
	isolated := make([]doupgit.BranchStatus, len(branches))
	var wg sync.WaitGroup
	for i, branch := range branches {
		wg.Go(func() {
			var err error
			isolated[i], err = repo.BranchStatusIsolated(context.Background(), branch, heads)
			assert.NoError(t, err, branch)
		})
	}
	wg.Wait()
	assertEmptyDir(t, tmp)
	refs := git(t, repo.Path(), "doup@example.com", "for-each-ref", "refs/remotes/origin/")
	assert.NotContains(t, refs, "feature")
	assert.False(t, strings.Contains(git(t, repo.Path(), "", "config", "--list"), "promisor"), "still not partial")

	for i, branch := range branches {
		assert.Equal(t, status(t, repo, branch), isolated[i], branch)
	}

	_, err = repo.BranchStatusIsolated(context.Background(), "nope", heads)
	var notFound *doupgit.BranchNotFoundError
	assert.ErrorAs(t, err, &notFound)
	_, err = repo.BranchStatusIsolated(context.Background(), " ", heads)
	assert.ErrorIs(t, err, doupgit.ErrEmptyBranch)

	// Deleted since it was listed, so the fetch finds nothing.
	f.commit("gone", "amy@example.com", "gone")
	heads, err = repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), "gone"))
	_, err = repo.BranchStatusIsolated(context.Background(), "gone", heads)
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, "gone", notFound.Branch)
	assertEmptyDir(t, tmp)
}
