package tests

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	doupgit "github.com/brad-jones/doup-go/projects/doup_git"
)

const ourEmail = "doup[bot]@users.noreply.github.com"

// TestMain isolates every git, the module's included, from the developer's & the system's git config (eg: commit
// signing, credential helpers, url rewrites).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "doup-git-tests-")
	if err != nil {
		panic(err)
	}
	global := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		panic(err)
	}
	_ = os.Setenv("GIT_CONFIG_GLOBAL", global)
	_ = os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// git runs git in dir as `doup <email>` & returns its trimmed stdout, failing the test if git fails.
func git(t *testing.T, dir, email string, args ...string) string {
	t.Helper()
	out, err := gitOutput(dir, email, args...)
	require.NoError(t, err, "git %v: %s", args, out)
	return out
}

func gitOutput(dir, email string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=doup", "GIT_AUTHOR_EMAIL="+email,
		"GIT_COMMITTER_NAME=doup", "GIT_COMMITTER_EMAIL=doup@example.com",
	)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// fixture is a bare repository on disk to clone from, served over `file://` so `--depth` is honoured.
//
// `main` has two commits (README is "two"); `feature` adds `feature.txt` on top.
type fixture struct {
	t   *testing.T
	dir string
	url string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, dir: dir, url: fileURL(filepath.Join(dir, "origin.git"))}
	src := f.path("src")
	require.NoError(t, os.Mkdir(src, 0o755))
	git(t, src, "doup@example.com", "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(src, "README"), "one\n")
	git(t, src, "doup@example.com", "add", ".")
	git(t, src, "doup@example.com", "commit", "-q", "-m", "one")
	writeFile(t, filepath.Join(src, "README"), "two\n")
	git(t, src, "doup@example.com", "commit", "-q", "-am", "two")
	git(t, src, "doup@example.com", "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(src, "feature.txt"), "feature\n")
	git(t, src, "doup@example.com", "add", ".")
	git(t, src, "doup@example.com", "commit", "-q", "-m", "feature")
	git(t, src, "doup@example.com", "checkout", "-q", "main")
	git(t, dir, "doup@example.com", "clone", "-q", "--bare", "src", "origin.git")
	f.remoteGit("config", "uploadpack.allowFilter", "true")
	return f
}

func (f *fixture) path(name string) string { return filepath.Join(f.dir, name) }

func (f *fixture) remoteGit(args ...string) string {
	f.t.Helper()
	return git(f.t, f.dir, "doup@example.com", append([]string{"--git-dir=" + f.path("origin.git")}, args...)...)
}

// addBranch creates branch on the remote, pointing at main.
func (f *fixture) addBranch(branch string) {
	f.t.Helper()
	f.remoteGit("branch", branch, "main")
}

// commit commits on top of branch on the remote as author, creating branch from main if needed.
func (f *fixture) commit(branch, author, message string) {
	f.t.Helper()
	f.inSrc(branch, author, "commit", "-q", "--allow-empty", "-m", message)
}

// mergeMainInto merges main into branch on the remote as author.
func (f *fixture) mergeMainInto(branch, author string) {
	f.t.Helper()
	f.inSrc(branch, author, "merge", "-q", "--no-ff", "--no-edit", "main")
}

// tip is the full id branch points at on the remote, empty if it does not exist.
func (f *fixture) tip(branch string) string {
	f.t.Helper()
	out, err := gitOutput(
		f.dir,
		"",
		"--git-dir="+f.path("origin.git"),
		"rev-parse",
		"-q",
		"--verify",
		"refs/heads/"+branch,
	)
	if err != nil {
		return ""
	}
	return out
}

// show is `git show -s --format=<format> <rev>` on the remote.
func (f *fixture) show(rev, format string) string {
	f.t.Helper()
	return f.remoteGit("show", "-s", "--format="+format, rev)
}

// files is every file in rev's tree on the remote, with its contents.
func (f *fixture) files(rev string) map[string]string {
	f.t.Helper()
	files := map[string]string{}
	for name := range strings.Lines(f.remoteGit("ls-tree", "-r", "--name-only", rev)) {
		name = strings.TrimSpace(name)
		files[name] = f.remoteGit("cat-file", "blob", rev+":"+name)
	}
	return files
}

// inSrc runs args in the source repo on branch, then pushes it to the remote.
func (f *fixture) inSrc(branch, author string, args ...string) {
	f.t.Helper()
	src, origin := f.path("src"), f.path("origin.git")
	git(f.t, src, author, "checkout", "-q", "--detach")
	git(f.t, src, author, "fetch", "-q", "--prune", origin, "+refs/heads/*:refs/heads/*")
	start := "refs/heads/main"
	if _, err := gitOutput(src, author, "rev-parse", "-q", "--verify", "refs/heads/"+branch); err == nil {
		start = "refs/heads/" + branch
	}
	git(f.t, src, author, "checkout", "-q", "-B", branch, start)
	git(f.t, src, author, args...)
	git(f.t, src, author, "push", "-q", origin, "+"+branch+":"+branch)
}

func fileURL(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// clone clones the fixture into its `clone` dir.
func clone(t *testing.T, f *fixture, depth int) *doupgit.ClonedRepo {
	t.Helper()
	repo, err := doupgit.Clone(context.Background(), doupgit.CloneOptions{
		URL:         f.url,
		Destination: f.path("clone"),
		Depth:       depth,
	})
	require.NoError(t, err)
	return repo
}

func shallowClone(t *testing.T, f *fixture) *doupgit.ClonedRepo {
	t.Helper()
	return clone(t, f, 1)
}

// headBranch is the branch a clone has checked out.
func headBranch(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "doup@example.com", "symbolic-ref", "--short", "HEAD")
}

func commitCount(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "doup@example.com", "rev-list", "--count", "HEAD")
}

// worktreeCount is the number of worktrees registered in the clone at dir, its own included.
func worktreeCount(t *testing.T, dir string) int {
	t.Helper()
	return strings.Count(git(t, dir, "doup@example.com", "worktree", "list", "--porcelain"), "worktree ")
}

// trackingTip is the clone's `refs/remotes/origin/<branch>`, empty when it has none.
func trackingTip(repo *doupgit.ClonedRepo, branch string) string {
	out, err := gitOutput(repo.Path(), "", "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch)
	if err != nil {
		return ""
	}
	return out
}

// isolateTempDir points the module's temp dirs at a fresh dir, returned to check what's left in it.
func isolateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	return dir
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	require.Empty(t, names, "left behind in %s", dir)
}
