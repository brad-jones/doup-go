package tests

import (
	"path/filepath"
	"testing"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bot = doupconfig.DoupBotConfigFile

type repo = doupconfig.DoupRepoConfigFile

func loadBot(t *testing.T, dir string, kvs ...string) (*doupconfig.Loaded[bot], error) {
	t.Helper()
	return doupconfig.Load[bot](doupconfig.WithStartDir(dir), doupconfig.WithEnviron(env(kvs...)))
}

func TestLoadResolvesReferencesWhileTheFileKeepsThemForSaving(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.yaml", "repos:\n  - origin: https://github.com/${env:REPO}.git\n")

	loaded, err := loadBot(t, dir, "REPO", "a/b")
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/a/b.git", loaded.Merged.Repos[0].Origin)
	assert.Equal(t, "https://github.com/${env:REPO}.git", loaded.File.Repos[0].Origin)
	assert.Equal(t, file, loaded.File.Source())
	assert.Empty(t, loaded.Merged.Source())

	require.NoError(t, loaded.File.Save())
	reread, err := doupconfig.FromFile[bot](file)
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/${env:REPO}.git", reread.Repos[0].Origin)
}

func TestLoadEnvOverridesMayHoldReferences(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/a/b.git"}`))
	loaded, err := loadBot(t, dir, "DOUP_BOT_REPOS__0__ORIGIN", "https://${env:HOST}/c/d.git", "HOST", "example.com")
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/c/d.git", loaded.Merged.Repos[0].Origin)
	assert.Equal(t, "https://github.com/a/b.git", loaded.File.Repos[0].Origin)
}

func TestLoadUnsetReferencesFailToLoadButNotToReadTheFile(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/${env:UNSET}.git"}`))
	_, err := doupconfig.FromFile[bot](file)
	require.NoError(t, err)

	_, err = loadBot(t, dir)
	var unset *doupconfig.UnsetEnvVarError
	require.ErrorAs(t, err, &unset)
	assert.Equal(t, doupconfig.UnsetEnvVarError{Name: "UNSET", Pointer: "/repos/0/origin"}, *unset)
}

func TestLoadMalformedReferencesFailToReadTheFile(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/${env:NAME.git"}`))
	_, err := doupconfig.FromFile[bot](file)
	var fileErr *doupconfig.FileError
	require.ErrorAs(t, err, &fileErr)
	assert.Equal(t, file, fileErr.Path)
	var invalid *doupconfig.InvalidInterpolationError
	assert.ErrorAs(t, err, &invalid)
}

func TestLoadEnvOverridesFileValuesButIsNotSaved(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/a/b.git"}`))
	loaded, err := loadBot(t, dir,
		"DOUP_BOT_REPOS__0__ORIGIN", "https://github.com/c/d.git",
		"DOUP_BOT_REPOS__1__ORIGIN", "https://github.com/e/f.git",
		"DOUP_BOT_CONCURRENCY__GIT_OPERATIONS", "7",
	)
	require.NoError(t, err)
	assert.Equal(t, "https://github.com/c/d.git", loaded.Merged.Repos[0].Origin)
	assert.Len(t, loaded.Merged.Repos, 2)
	assert.Equal(t, 7, loaded.Merged.Concurrency.GitOperations)
	assert.Len(t, loaded.File.Repos, 1)

	assert.ErrorIs(t, loaded.Merged.Save(), doupconfig.ErrNoSource)
	require.NoError(t, loaded.File.Save())
	saved := read(t, file)
	assert.Contains(t, saved, "https://github.com/a/b.git")
	assert.NotContains(t, saved, "c/d.git")
	assert.NotContains(t, saved, "git_operations")
}

func TestLoadEnvCanSupplyPartialOverrides(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/a/b.git"}`))
	loaded, err := loadBot(t, dir, "DOUP_BOT_REPOS__0__AUTH__USER", "u", "DOUP_BOT_REPOS__0__AUTH__PASS", "p")
	require.NoError(t, err)
	assert.Equal(t, &doupconfig.DoupBotRepoAuth{HTTPS: &doupconfig.HTTPSAuth{User: "u", Pass: "p"}},
		loaded.Merged.Repos[0].Auth)
	assert.Nil(t, loaded.File.Repos[0].Auth)
}

func TestLoadInvalidAndUnknownEnvOverridesAreRejected(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doupbot.json", botWithRepo(`{"origin": "https://github.com/a/b.git"}`))
	for _, name := range []string{"DOUP_BOT_LOG", "DOUP_BOT_REPOS__0__ORIGN", "DOUP_BOT_REPOS_0_ORIGIN"} {
		_, err := loadBot(t, dir, name, "x")
		var schemaErr *doupconfig.SchemaError
		assert.ErrorAs(t, err, &schemaErr, name)
	}
	_, err := loadBot(t, dir, "DOUP_BOT__X", "x")
	var invalid *doupconfig.InvalidEnvVarError
	assert.ErrorAs(t, err, &invalid)
}

func TestLoadFromEnvAloneWhenNoFileExists(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, dir, ".git")
	loaded, err := doupconfig.Load[repo](
		doupconfig.WithStartDir(dir),
		doupconfig.WithEnvScope(doupconfig.RepoEnvPrefix(0)),
		doupconfig.WithEnviron(env(
			"DOUP_REPO_0_PLATFORM__USE", "doup:github@^1",
			"DOUP_REPO_0_ECOSYSTEMS__0__USE", "doup:npm@1.2.3",
		)),
	)
	require.NoError(t, err)
	assert.Nil(t, loaded.File)
	assert.Equal(t, "doup:github@^1", loaded.Merged.Platform.Use)
	assert.Equal(t, "doup:npm@1.2.3", loaded.Merged.Ecosystems[0].Use)

	_, err = doupconfig.Load[repo](doupconfig.WithStartDir(dir), doupconfig.WithEnviron(nil))
	var schemaErr *doupconfig.SchemaError
	assert.ErrorAs(t, err, &schemaErr, "no file & an incomplete env is rejected")
}

func TestLoadAnotherReposScopedEnvAloneLeavesTheFileIntact(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doup.json", `{"platform": {"use": "doup:github@^1"}, "ecosystems": [{"use": "doup:doup@^0.1.0"}]}`)
	loaded, err := doupconfig.Load[repo](
		doupconfig.WithStartDir(dir),
		doupconfig.WithEnvScope(doupconfig.RepoEnvPrefix(1)),
		doupconfig.WithEnviron(env("DOUP_REPO_0_PLATFORM__USE", "doup:bitbucket@^3")),
	)
	require.NoError(t, err)
	assert.Equal(t, loaded.File.Platform, loaded.Merged.Platform)
	assert.Equal(t, loaded.File.Ecosystems, loaded.Merged.Ecosystems)
	assert.Equal(t, filepath.Join(dir, "doup.lock"), loaded.File.LockPath())
}

func TestLoadAllowingOnlyReadsAllowedVars(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "doup.yaml", `
with:
  token: ${env:GITHUB_TOKEN}
  region: ${env:AWS_REGION:-us-east-1}
platform: { use: doup:github }
ecosystems: [{ use: doup:cargo }]
`)
	allow := doupconfig.RepoEnv{Names: []string{"GITHUB_TOKEN"}}
	vars := env("GITHUB_TOKEN", "ghp_x", "AWS_REGION", "ap-southeast-2")
	loaded, err := doupconfig.Load[repo](
		doupconfig.WithStartDir(dir), doupconfig.WithEnviron(vars), doupconfig.WithEnvAllow(allow.Allows))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"token": "ghp_x", "region": "us-east-1"}, loaded.Merged.Platform.With)

	_, err = doupconfig.Load[repo](doupconfig.WithStartDir(dir), doupconfig.WithEnviron(vars),
		doupconfig.WithEnvAllow(doupconfig.RepoEnv{}.Allows))
	var notAllowed *doupconfig.EnvVarNotAllowedError
	require.ErrorAs(t, err, &notAllowed)
	assert.Equal(t, "GITHUB_TOKEN", notAllowed.Name)
}

func TestLoadInvalidFileErrorsNameTheFile(t *testing.T) {
	dir := t.TempDir()
	yamlFile := write(t, dir, "doup.yaml", "platform: [unclosed")
	_, err := doupconfig.FromFile[repo](yamlFile)
	var fileErr *doupconfig.FileError
	require.ErrorAs(t, err, &fileErr)
	assert.Equal(t, yamlFile, fileErr.Path)
	assert.ErrorContains(t, err, "parse config as YAML")

	jsonFile := write(t, dir, "doup.json", `{"platform": {}}`)
	_, err = doupconfig.FromFile[repo](jsonFile)
	require.ErrorAs(t, err, &fileErr)
	assert.Equal(t, jsonFile, fileErr.Path)
	var schemaErr *doupconfig.SchemaError
	assert.ErrorAs(t, err, &schemaErr)
}

func TestLoadUnsupportedExtensionIsRejected(t *testing.T) {
	file := write(t, t.TempDir(), "doup.toml", "")
	_, err := doupconfig.FromFile[repo](file)
	var unsupported *doupconfig.UnsupportedExtensionError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, file, unsupported.Path)
}

func TestLoadBotOrDefaultNeedsNoFileOrRepos(t *testing.T) {
	dir := t.TempDir()
	loadOrDefault := func(kvs ...string) (*doupconfig.Loaded[bot], error) {
		return doupconfig.LoadBotOrDefault(doupconfig.WithStartDir(dir), doupconfig.WithEnviron(env(kvs...)))
	}
	loaded, err := loadOrDefault("DOUP_BOT_CONCURRENCY__GIT_OPERATIONS", "7")
	require.NoError(t, err)
	assert.Nil(t, loaded.File)
	assert.Empty(t, loaded.Merged.Repos)
	assert.Equal(t, 7, loaded.Merged.Concurrency.GitOperations)

	_, err = loadOrDefault("DOUP_BOT_NOPE", "x")
	var schemaErr *doupconfig.SchemaError
	assert.ErrorAs(t, err, &schemaErr, "the env is still validated")

	loaded, err = loadOrDefault("DOUP_BOT_REPOS__0__ORIGIN", "https://github.com/c/d.git")
	require.NoError(t, err)
	assert.Len(t, loaded.Merged.Repos, 1)

	write(t, dir, "doupbot.yaml", "repos: []\n")
	_, err = loadOrDefault()
	var fileErr *doupconfig.FileError
	assert.ErrorAs(t, err, &fileErr, "as is a file, when one is found")
}
