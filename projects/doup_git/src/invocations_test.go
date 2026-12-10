package src

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// envValue is the value of key in inv's env, the last one winning as it does for os/exec.
func envValue(inv invocation, key string) (string, bool) {
	value, found := "", false
	for _, entry := range inv.env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			value, found = v, true
		}
	}
	return value, found
}

func assertNoSecretInArgs(t *testing.T, inv invocation) {
	t.Helper()
	for _, arg := range inv.args {
		assert.NotContains(t, arg, "hunter2")
	}
}

func httpsRepo() *ClonedRepo {
	return &ClonedRepo{
		path:     "/tmp/b",
		url:      "https://github.com/a/b.git",
		auth:     HTTPSAuth{User: "user", Pass: "hunter2"},
		identity: DefaultIdentity(),
	}
}

func testWorktree() *Worktree {
	return &Worktree{repo: httpsRepo(), branch: "doup/x", dir: "/tmp/wt", path: "/tmp/wt/worktree"}
}

func TestCloneInvocationOfAPlainClone(t *testing.T) {
	inv, err := cloneInvocation(CloneOptions{URL: "https://github.com/a/b.git", Destination: "/tmp/b"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"clone", "--quiet", "--", "https://github.com/a/b.git", "/tmp/b"}, inv.args)
	assert.Empty(t, inv.env)
	assert.Empty(t, inv.dir)
}

func TestCloneInvocationPassesTheDepthAsASingleArg(t *testing.T) {
	inv, err := cloneInvocation(CloneOptions{URL: "-u", Destination: "/tmp/b", Depth: 3}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"clone", "--quiet", "--depth=3", "--", "-u", "/tmp/b"}, inv.args)
}

func TestHTTPSAuthGoesInAnExtraHeaderNotTheArgs(t *testing.T) {
	options := CloneOptions{
		URL:         "https://github.com/a/b.git",
		Destination: "/tmp/b",
		Auth:        HTTPSAuth{User: "user", Pass: "hunter2"},
	}
	inv, err := cloneInvocation(options, nil)
	require.NoError(t, err)
	assertNoSecretInArgs(t, inv)
	assert.Equal(t, []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=" + basicAuthHeader("user", "hunter2"),
	}, inv.env)
}

func TestHTTPSAuthNeedsAnHTTPURL(t *testing.T) {
	_, err := authEnv("git@github.com:a/b.git", HTTPSAuth{User: "u", Pass: "p"}, nil)
	var invalid *InvalidURLError
	assert.ErrorAs(t, err, &invalid)
}

func TestLsRemoteInvocationsRunInTheCloneAgainstOrigin(t *testing.T) {
	repo := httpsRepo()
	inv, err := lsRemoteTipsInvocation(repo, "doup/x", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"ls-remote", "--symref", "origin", "HEAD", "refs/heads/doup/x"}, inv.args)
	assert.Equal(t, "/tmp/b", inv.dir)
	header, _ := envValue(inv, "GIT_CONFIG_VALUE_0")
	assert.Equal(t, basicAuthHeader("user", "hunter2"), header)

	inv, err = lsRemoteTipsInvocation(repo, "", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"ls-remote", "--symref", "origin", "HEAD"}, inv.args)

	inv, err = lsRemoteHeadsInvocation(repo, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"ls-remote", "--symref", "origin", "HEAD", "refs/heads/*"}, inv.args)
	assertNoSecretInArgs(t, inv)
}

func TestFetchBranchInvocationIsBloblessAndExcludesTheDefaultBranch(t *testing.T) {
	inv, err := fetchBranchInvocation(httpsRepo(), "-x", "main", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"fetch",
		"--quiet",
		"--no-tags",
		"--filter=blob:none",
		"--shallow-exclude=refs/heads/main",
		"origin",
		"+refs/heads/-x:refs/remotes/origin/-x",
	}, inv.args)
	assert.Equal(t, "/tmp/b", inv.dir)
	assertNoSecretInArgs(t, inv)
}

func TestDeleteInvocationIsLeasedAndSkipsHooks(t *testing.T) {
	inv, err := deleteInvocation(httpsRepo(), "doup/x", "2222", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"push", "--quiet", "--no-verify", "--force-with-lease=refs/heads/doup/x:2222", "origin", ":refs/heads/doup/x",
	}, inv.args)
	assert.Equal(t, "/tmp/b", inv.dir)
	header, _ := envValue(inv, "GIT_CONFIG_VALUE_0")
	assert.Equal(t, basicAuthHeader("user", "hunter2"), header)
}

func TestWorktreeInvocationsDisableHooksAndCommitAsTheIdentity(t *testing.T) {
	worktree := testWorktree()
	hooks := "core.hooksPath=/tmp/wt/hooks"

	inv := commitInvocation(worktree, "-m msg")
	assert.Equal(t, []string{
		"-c", hooks, "-c", "commit.gpgsign=false", "commit", "--quiet", "--no-verify", "--message=-m msg",
	}, inv.args)
	assert.Equal(t, "/tmp/wt/worktree", inv.dir)
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "doup[bot]",
		"GIT_AUTHOR_EMAIL":    "doup[bot]@users.noreply.github.com",
		"GIT_COMMITTER_NAME":  "doup[bot]",
		"GIT_COMMITTER_EMAIL": "doup[bot]@users.noreply.github.com",
	} {
		value, _ := envValue(inv, key)
		assert.Equal(t, want, value, key)
	}

	inv = worktreeAddInvocation(worktree)
	assert.Equal(t, []string{
		"-c", hooks, "worktree", "add", "--quiet", "--no-track", "-B", "doup/x", "/tmp/wt/worktree", "HEAD",
	}, inv.args)
	assert.Equal(t, "/tmp/b", inv.dir)

	inv = worktreeRemoveInvocation(worktree)
	assert.Equal(t, []string{"-c", hooks, "worktree", "remove", "--force", "/tmp/wt/worktree"}, inv.args)
	assert.Equal(t, "/tmp/b", inv.dir)
}

func TestPushInvocationPushesAnExactIDWithALease(t *testing.T) {
	worktree := testWorktree()
	inv, err := pushInvocation(worktree, "1111", "2222", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"push", "--quiet", "--no-verify", "--force-with-lease=refs/heads/doup/x:2222", "origin", "1111:refs/heads/doup/x",
	}, inv.args[2:])
	assertNoSecretInArgs(t, inv)
	header, _ := envValue(inv, "GIT_CONFIG_VALUE_0")
	assert.Equal(t, basicAuthHeader("user", "hunter2"), header)
	email, _ := envValue(inv, "GIT_AUTHOR_EMAIL")
	assert.Equal(t, "doup[bot]@users.noreply.github.com", email)

	inv, err = pushInvocation(worktree, "1111", "", nil)
	require.NoError(t, err)
	assert.Equal(t, "--force-with-lease=refs/heads/doup/x:", inv.args[5])
}
