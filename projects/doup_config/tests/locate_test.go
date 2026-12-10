package tests

import (
	"os"
	"path/filepath"
	"testing"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func locateBot(t *testing.T, start string) string {
	t.Helper()
	path, err := doupconfig.LocateFile[doupconfig.DoupBotConfigFile](start)
	require.NoError(t, err)
	return path
}

func locateRepo(t *testing.T, start string) string {
	t.Helper()
	path, err := doupconfig.LocateFile[doupconfig.DoupRepoConfigFile](start)
	require.NoError(t, err)
	return path
}

func TestLocateFileFindsAFileInAParentDir(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", "")
	assert.Equal(t, file, locateBot(t, mkdir(t, dir, "a/b")))
}

func TestLocateFilePrefersTheNearestDir(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doupbot.json", "")
	nearer := write(t, dir, "a/doupbot.yml", "")
	assert.Equal(t, nearer, locateBot(t, mkdir(t, dir, "a/b")))
}

func TestLocateFilePrefersEarlierNamesWithinADir(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"doupbot.json", "doupbot.yaml", "doupbot.yml"} {
		write(t, dir, name, "")
	}
	assert.Equal(t, filepath.Join(dir, "doupbot.json"), locateBot(t, dir))
	require.NoError(t, os.Remove(filepath.Join(dir, "doupbot.json")))
	assert.Equal(t, filepath.Join(dir, "doupbot.yaml"), locateBot(t, dir))
}

func TestLocateFileSkipsDirsWithAConfigName(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", "")
	mkdir(t, dir, "a/doupbot.json")
	assert.Equal(t, file, locateBot(t, filepath.Join(dir, "a")))
}

func TestLocateFileSearchesPastGitRootsForTheBotConfig(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", "")
	mkdir(t, dir, "repo/.git")
	assert.Equal(t, file, locateBot(t, filepath.Join(dir, "repo")))
}

func TestLocateFileStopsAtTheGitRootForTheRepoConfig(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doup.json", "")
	mkdir(t, dir, "repo/.git")
	sub := mkdir(t, dir, "repo/sub")
	assert.Empty(t, locateRepo(t, sub))

	file := write(t, dir, "repo/doup.yaml", "")
	assert.Equal(t, file, locateRepo(t, sub))

	// `.git` is a file in a linked worktree.
	worktree := t.TempDir()
	write(t, worktree, "doup.json", "")
	write(t, worktree, "wt/.git", "gitdir: /somewhere\n")
	assert.Empty(t, locateRepo(t, mkdir(t, worktree, "wt/sub")))
}

func TestLocateFileDefaultsToTheCurrentDir(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.yaml", "")
	t.Chdir(dir)
	assert.Equal(t, file, locateBot(t, ""))
}
