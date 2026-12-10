package tests

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

func TestDeletesAFetchedBranch(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, ourEmail, "ours")
	repo := shallowClone(t, f)
	// Vetting fetches the branch, so it becomes the lease.
	status(t, repo, branch)
	assert.Equal(t, f.tip(branch), trackingTip(repo, branch))

	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), branch))
	assert.Empty(t, f.tip(branch))
	assert.Empty(t, trackingTip(repo, branch))
}

func TestDeletesABranchThatWasNeverFetched(t *testing.T) {
	f := newFixture(t)
	f.addBranch(branch)
	repo := clone(t, f, 0)
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), "feature"))
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), branch))
	assert.Empty(t, f.tip("feature"))
	assert.Empty(t, f.tip(branch))
	assert.Empty(t, trackingTip(repo, "feature"), "a full clone's tracking ref is deleted too")
}

func TestRefusesToDeleteABranchMovedSinceItWasFetched(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, ourEmail, "ours")
	repo := shallowClone(t, f)
	status(t, repo, branch)
	f.commit(branch, "someone@example.com", "theirs")
	moved := f.tip(branch)

	err := repo.DeleteRemoteBranch(context.Background(), branch)
	var stale *doupgit.StaleLeaseError
	require.ErrorAs(t, err, &stale)
	assert.Equal(t, branch, stale.Branch)
	assert.Equal(t, moved, f.tip(branch))
}

func TestDeletingAMissingBranchIsNotAnError(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, ourEmail, "ours")
	repo := shallowClone(t, f)
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), "doup/never/existed"))

	// Fetched, then deleted by someone else.
	status(t, repo, branch)
	other, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: f.url, Destination: f.path("other")})
	require.NoError(t, err)
	require.NoError(t, other.DeleteRemoteBranch(context.Background(), branch))
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), branch))
	assert.Empty(t, f.tip(branch))
}

func TestRefusesToDeleteTheDefaultBranch(t *testing.T) {
	f := newFixture(t)
	main := f.tip("main")
	repo := shallowClone(t, f)
	err := repo.DeleteRemoteBranch(context.Background(), "main")
	var refused *doupgit.DeleteDefaultBranchError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "main", refused.Branch)
	assert.Equal(t, main, f.tip("main"))
}

func TestRefusesToDeleteInvalidBranchNames(t *testing.T) {
	f := newFixture(t)
	repo := shallowClone(t, f)
	assert.ErrorIs(t, repo.DeleteRemoteBranch(context.Background(), " "), doupgit.ErrEmptyBranch)
	assert.ErrorIs(t, repo.DeleteRemoteBranchAt(context.Background(), "", "x"), doupgit.ErrEmptyBranch)
	var invalid *doupgit.InvalidBranchError
	assert.ErrorAs(t, repo.DeleteRemoteBranch(context.Background(), "a..b"), &invalid)
	assert.ErrorAs(t, repo.DeleteRemoteBranchAt(context.Background(), "a..b", f.tip("main")), &invalid)
}

func TestDeletesABranchAtAGivenLease(t *testing.T) {
	f := newFixture(t)
	f.commit(branch, ourEmail, "ours")
	vetted := f.tip(branch)
	repo := shallowClone(t, f)
	f.commit(branch, "someone@example.com", "theirs")
	moved := f.tip(branch)

	var stale *doupgit.StaleLeaseError
	require.ErrorAs(t, repo.DeleteRemoteBranchAt(context.Background(), branch, vetted), &stale)
	assert.Equal(t, moved, f.tip(branch))

	require.NoError(t, repo.DeleteRemoteBranchAt(context.Background(), branch, moved))
	assert.Empty(t, f.tip(branch))
	// Already gone is what was wanted.
	require.NoError(t, repo.DeleteRemoteBranchAt(context.Background(), branch, moved))
}

func TestUpdateBranchNamesAreAlwaysValid(t *testing.T) {
	values := []string{
		"serde", "github.com/foo/bar/v2", "ns:pkg", "..", ".hidden", "trailing.", "x.lock", "a..b", "@", "@{u}", "*",
		"", "/", `a\b`, "ü?", "a b~c^d[e", "-leading", "HEAD", "tab\there", string(make([]byte, 300)),
	}
	for _, value := range values {
		for _, latest := range []bool{false, true} {
			name := doupgit.UpdateBranch{Plugin: value, Dependency: value, Registry: value, Latest: latest}.String()
			_, err := gitOutput(t.TempDir(), "", "check-ref-format", "--branch", name)
			assert.NoError(t, err, "%q gave %q", value, name)
		}
	}
}
