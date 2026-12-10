package tests

import (
	"os"
	"path/filepath"
	"testing"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sshRepo(keyPath string) string {
	return botWithRepo(`{"origin": "git@github.com:a/b.git", "auth": {"key_path": "` + keyPath + `"}}`)
}

func TestSSHKeyPathIsReadAndRoundTripsAsAPath(t *testing.T) {
	keyFile := write(t, t.TempDir(), "id_ed25519", key)
	config, err := doupconfig.FromJSON[bot]([]byte(sshRepo(keyFile)))
	require.NoError(t, err)
	assert.Equal(t, &doupconfig.SSHAuth{Key: key, KeyPath: keyFile}, config.Repos[0].Auth.SSH)

	data, err := config.ToJSON()
	require.NoError(t, err)
	assert.Contains(t, string(data), `"key_path": "`+keyFile+`"`)
	assert.NotContains(t, string(data), "OPENSSH")
}

func TestSSHKeyFileWithInvalidContentsIsRejected(t *testing.T) {
	keyFile := write(t, t.TempDir(), "id_ed25519", "not a key")
	_, err := doupconfig.FromJSON[bot]([]byte(sshRepo(keyFile)))
	var invalid *doupconfig.InvalidSSHKeyError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, keyFile, invalid.Path)
}

func TestSSHMissingKeyFileIsRejected(t *testing.T) {
	_, err := doupconfig.FromJSON[bot]([]byte(sshRepo("/does/not/exist")))
	var notFound *doupconfig.SSHKeyNotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, doupconfig.SSHKeyNotFoundError{Path: "/does/not/exist", Searched: []string{"/does/not/exist"}},
		*notFound)
}

// The tests run in this module's dir, so a relative `go.mod` exists in the current dir but is not a key.

func TestSSHRelativeKeyPathResolvesAgainstTheConfigFileDirFirst(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", key)
	write(t, dir, "doupbot.json", sshRepo("go.mod"))
	loaded, err := loadBot(t, dir)
	require.NoError(t, err)
	expected := &doupconfig.SSHAuth{Key: key, KeyPath: "go.mod"}
	assert.Equal(t, expected, loaded.Merged.Repos[0].Auth.SSH)
	assert.Equal(t, expected, loaded.File.Repos[0].Auth.SSH)
}

func TestSSHRelativeKeyPathFallsBackToTheCurrentDir(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", sshRepo("go.mod"))
	_, err := doupconfig.FromFile[bot](file)
	var invalid *doupconfig.InvalidSSHKeyError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, "go.mod", invalid.Path)
}

func TestSSHRelativeKeyPathFoundInNeitherDirListsBoth(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doupbot.json", sshRepo("missing_key"))
	_, err := doupconfig.FromFile[bot](file)
	var notFound *doupconfig.SSHKeyNotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, []string{filepath.Join(dir, "missing_key"), "missing_key"}, notFound.Searched)
}

func TestSSHSharedKeyIsUsedByReposWithoutTheirOwn(t *testing.T) {
	dir := t.TempDir()
	keyFile := write(t, dir, "id_ed25519", key)
	config := `{
		"auth": {"https": {"user": "x-access-token", "pass": "${env:TOKEN}"}, "ssh": {"key_path": "id_ed25519"}},
		"repos": [
			{"origin": "https://github.com/a/b.git"},
			{"origin": "https://github.com/c/d.git", "auth": {"user": "own", "pass": "p"}},
			{"origin": "git@github.com:e/f.git"}
		]
	}`
	file := write(t, dir, "doupbot.json", config)
	loaded, err := loadBot(t, dir, "TOKEN", "abc")
	require.NoError(t, err)

	repos := loaded.Merged.Repos
	assert.Equal(t, &doupconfig.HTTPSAuth{User: "x-access-token", Pass: "abc"}, repos[0].Auth.HTTPS)
	assert.Equal(t, &doupconfig.HTTPSAuth{User: "own", Pass: "p"}, repos[1].Auth.HTTPS)
	assert.Equal(t, &doupconfig.SSHAuth{Key: key, KeyPath: "id_ed25519"}, repos[2].Auth.SSH)
	assert.NotEqual(t, keyFile, repos[2].Auth.SSH.KeyPath, "the path is kept as written")

	// The literal view is left exactly as written, so it can be saved.
	assert.Nil(t, loaded.File.Repos[0].Auth)
	require.NoError(t, loaded.File.Save())
	assert.JSONEq(t, config, read(t, file))
}

func TestSSHKeyPathFromTheEnvResolvesAgainstTheConfigFileDir(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "id_ed25519", key)
	write(t, dir, "doupbot.json", botWithRepo(`{"origin": "git@github.com:a/b.git"}`))
	loaded, err := loadBot(t, dir, "DOUP_BOT_REPOS__0__AUTH__KEY_PATH", "id_ed25519")
	require.NoError(t, err)
	assert.Equal(t, key, loaded.Merged.Repos[0].Auth.SSH.Key)
	assert.Nil(t, loaded.File.Repos[0].Auth)
}

func TestSSHUnreadableKeyFileIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read anything")
	}
	keyFile := write(t, t.TempDir(), "id_ed25519", key)
	require.NoError(t, os.Chmod(keyFile, 0))
	_, err := doupconfig.FromJSON[bot]([]byte(sshRepo(keyFile)))
	assert.ErrorIs(t, err, os.ErrPermission)
}
