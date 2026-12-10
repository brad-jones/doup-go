package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secretURL = "https://u:secret@github.com/a/b.git"

func TestClassifyPushFailure(t *testing.T) {
	cases := []struct {
		stderr string
		check  func(t *testing.T, err error)
	}{
		{
			" ! [rejected]        1111 -> doup/x (stale info)\nerror: failed to push some refs",
			func(t *testing.T, err error) {
				var stale *StaleLeaseError
				require.ErrorAs(t, err, &stale)
				assert.Equal(t, "doup/x", stale.Branch)
			},
		},
		{
			" ! [rejected]        1111 -> doup/x (fetch first)\nerror: failed to push some refs",
			func(t *testing.T, err error) {
				var rejected *PushRejectedError
				require.ErrorAs(t, err, &rejected)
				assert.Equal(t, "fetch first", rejected.Reason)
			},
		},
		{" ! [remote rejected] 1111 -> doup/x (protected branch hook declined)\n", func(t *testing.T, err error) {
			var rejected *PushRejectedError
			require.ErrorAs(t, err, &rejected)
			assert.Equal(t, "protected branch hook declined", rejected.Reason)
		}},
		{"fatal: Authentication failed for 'https://github.com/a/b.git/'", func(t *testing.T, err error) {
			var failed *AuthenticationFailedError
			require.ErrorAs(t, err, &failed)
		}},
	}
	for _, c := range cases {
		err := classifyPushFailure(secretURL, "doup/x")(c.stderr)
		c.check(t, err)
		assert.NotContains(t, err.Error(), "secret")
	}
	assert.NoError(t, classifyPushFailure(secretURL, "doup/x")("fatal: something else"))
}

func TestClassifyFetchBranchFailure(t *testing.T) {
	classify := classifyFetchBranchFailure(secretURL, "x")
	for _, stderr := range []string{
		"fatal: no commits selected for shallow requests\nfatal: the remote end hung up unexpectedly",
		"fatal: error processing shallow info: 4",
	} {
		var noUnique *noUniqueCommitsError
		require.ErrorAs(t, classify(stderr), &noUnique, stderr)
		assert.Equal(t, "x", noUnique.branch)
	}
	var notFound *BranchNotFoundError
	require.ErrorAs(t, classify("fatal: couldn't find remote ref refs/heads/x"), &notFound)
	assert.Equal(t, "x", notFound.Branch)
	var failed *AuthenticationFailedError
	require.ErrorAs(t, classify("fatal: Authentication failed for 'https://github.com/a/b.git/'"), &failed)
	assert.NotContains(t, failed.Error(), "secret")
}

func TestClassifyCloneFailure(t *testing.T) {
	classify := classifyCloneFailure(CloneOptions{URL: secretURL, Destination: "/tmp/b"})
	cases := []struct {
		stderr string
		target any
	}{
		{"fatal: Authentication failed for 'https://github.com/a/b.git/'", new(*AuthenticationFailedError)},
		{
			"fatal: could not read Username for 'https://github.com': terminal prompts disabled",
			new(*AuthenticationFailedError),
		},
		{
			"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.",
			new(*AuthenticationFailedError),
		},
		{"fatal: The requested URL returned error: 403", new(*AuthenticationFailedError)},
		{
			"fatal: destination path '/tmp/b' already exists and is not an empty directory.",
			new(*DestinationNotEmptyError),
		},
		{"fatal: repository 'https://github.com/a/b.git/' not found", new(*RepositoryNotFoundError)},
		{"fatal: '/srv/missing.git' does not appear to be a git repository", new(*RepositoryNotFoundError)},
		{"remote: Repository not found.", new(*RepositoryNotFoundError)},
		{
			"fatal: unable to access 'https://nope.invalid/a.git/': Could not resolve host: nope.invalid",
			new(*RemoteUnreachableError),
		},
	}
	for _, c := range cases {
		err := classify(c.stderr)
		require.ErrorAs(t, err, c.target, c.stderr)
		assert.NotContains(t, err.Error(), "secret", c.stderr)
	}

	var unreachable *RemoteUnreachableError
	require.ErrorAs(t, classify("fatal: unable to access 'x': Could not resolve host: x\n\n"), &unreachable)
	assert.Equal(t, "unable to access 'x': Could not resolve host: x", unreachable.Reason)

	assert.NoError(t, classify("fatal: something else"))
}

func TestClassifyNotARepo(t *testing.T) {
	for _, stderr := range []string{
		"fatal: not a git repository (or any of the parent directories): .git",
		"fatal: this operation must be run in a work tree",
		"fatal: cannot use bare repository '/x' (safe.bareRepository is 'explicit')",
	} {
		var notARepo *NotARepoError
		require.ErrorAs(t, classifyNotARepo("/x")(stderr), &notARepo, stderr)
		assert.Equal(t, "/x", notARepo.Path)
	}
	assert.NoError(t, classifyNotARepo("/x")("fatal: detected dubious ownership"))
}

func TestCommandErrorNamesTheSubcommand(t *testing.T) {
	err := &CommandError{Args: []string{"-c", "core.hooksPath=/h", "commit", "--quiet"}, ExitCode: 1, Stderr: "boom"}
	assert.Equal(t, "git commit failed (exit code 1): boom", err.Error())
}
