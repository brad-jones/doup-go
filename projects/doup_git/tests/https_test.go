package tests

import (
	"context"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

// serveHTTP serves the fixture's origin over smart HTTP with `git http-backend`, only to requests with basic auth
// user:pass, returning its URL.
func serveHTTP(t *testing.T, f *fixture, user, pass string) string {
	t.Helper()
	execPath := git(t, f.dir, "", "--exec-path")
	f.remoteGit("config", "http.receivepack", "true")
	backend := &cgi.Handler{
		Path:       filepath.Join(execPath, "git-http-backend"),
		Env:        []string{"GIT_PROJECT_ROOT=" + f.dir, "GIT_HTTP_EXPORT_ALL=1"},
		InheritEnv: []string{"PATH", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "SYSTEMROOT"},
		// The server's own complaints, eg: a shallow-exclude fetch selecting nothing, are expected.
		Stderr: io.Discard,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/origin.git"
}

func TestWorksOverHTTPSWithBasicAuth(t *testing.T) {
	f := newFixture(t)
	f.addBranch("merged")
	f.commit("feature", "amy@example.com", "more")
	f.commit("main", "late@example.com", "late")
	url := serveHTTP(t, f, "x-access-token", "hunter2")
	auth := doupgit.HTTPSAuth{User: "x-access-token", Pass: "hunter2"}

	repo, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
		URL: url, Destination: f.path("clone"), Depth: 1, Auth: auth,
	})
	require.NoError(t, err)
	assert.Equal(t, auth, repo.Auth())
	config := git(t, repo.Path(), "", "config", "--list", "--local")
	assert.NotContains(t, config, "hunter2", "credentials never reach the clone's config")

	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"feature", "main", "merged"}, heads.Branches())

	// The blobless, shallow-exclude fetch over smart HTTP.
	assert.Equal(t, doupgit.BranchStatus{Authors: []string{"amy@example.com", "doup@example.com"}, Behind: true},
		status(t, repo, "feature"))
	assert.Equal(t, doupgit.BranchStatus{Behind: true}, status(t, repo, "merged"))
	isolated, err := repo.BranchStatusIsolated(context.Background(), "feature", heads)
	require.NoError(t, err)
	assert.Equal(t, status(t, repo, "feature"), isolated)

	worktree := addWorktree(t, repo, branch)
	write(t, worktree, "README", "three\n")
	id := commit(t, worktree, "x")
	require.NoError(t, worktree.PushForce(context.Background()))
	assert.Equal(t, id, f.tip(branch))
	require.NoError(t, repo.DeleteRemoteBranch(context.Background(), branch))
	assert.Empty(t, f.tip(branch))
}

func TestReportsBadHTTPSCredentials(t *testing.T) {
	f := newFixture(t)
	url := serveHTTP(t, f, "x-access-token", "hunter2")
	asked := neverAsk(t)
	for _, auth := range []doupgit.Auth{nil, doupgit.HTTPSAuth{User: "x-access-token", Pass: "wrong"}} {
		dest := filepath.Join(t.TempDir(), "clone")
		_, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{URL: url, Destination: dest, Auth: auth})
		var failed *doupgit.AuthenticationFailedError
		require.ErrorAs(t, err, &failed, "%v", auth)
		assert.NotContains(t, err.Error(), "wrong")
		assert.False(t, exists(dest))
	}
	assert.False(t, exists(asked), "an askpass program was run")
}

// neverAsk installs an askpass program everywhere git & ssh look for one (eg: VS Code sets GIT_ASKPASS) that would
// answer with the right credentials, returning the file it creates when it is run.
func neverAsk(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("askpass is a shell script")
	}
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	askpass := filepath.Join(dir, "askpass")
	script := "#!/bin/sh\ntouch '" + asked + "'\n" +
		"case \"$1\" in Username*) echo x-access-token ;; *) echo hunter2 ;; esac\n"
	require.NoError(t, os.WriteFile(askpass, []byte(script), 0o755))
	global := filepath.Join(dir, "gitconfig")
	writeFile(t, global, "[core]\n\taskPass = "+askpass+"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_ASKPASS", askpass)
	t.Setenv("SSH_ASKPASS", askpass)
	t.Setenv("SSH_ASKPASS_REQUIRE", "force")
	return asked
}

func TestClonesAPublicRepositoryFromGitHub(t *testing.T) {
	if testing.Short() {
		t.Skip("needs network access")
	}
	dest := filepath.Join(t.TempDir(), "clone")
	repo, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
		URL: "https://github.com/octocat/Hello-World.git", Destination: dest, Depth: 1,
	})
	require.NoError(t, err)
	assert.True(t, exists(filepath.Join(dest, "README")))
	heads, err := repo.RemoteHeads(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "master", heads.DefaultBranch)
	assert.True(t, slices.Contains(heads.Branches(), "master"))
	assert.Equal(t, doupgit.BranchStatus{}, status(t, repo, "master"))
	// `test` has commits of its own, which only a shallow-exclude fetch over HTTPS can find here.
	assert.NotEmpty(t, status(t, repo, "test").Authors)
}
