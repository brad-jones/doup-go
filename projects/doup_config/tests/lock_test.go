package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLockWritesAndLoadsNextToTheRepoConfig(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doup.yaml", "platform: { use: doup:github@^0.1.0 }\necosystems: [{ use: ./cargo.wasm }]\n")
	config, err := doupconfig.FromFile[repo](file)
	require.NoError(t, err)
	lockPath := config.LockPath()
	assert.Equal(t, filepath.Join(dir, doupconfig.LockFileName), lockPath)

	lock, err := doupconfig.LoadLock(lockPath)
	require.NoError(t, err)
	assert.Nil(t, lock, "a missing lock file is nil")

	lock = &doupconfig.DoupLockFile{}
	for _, plugin := range config.Plugins() {
		ref, err := plugin.Reference()
		require.NoError(t, err)
		if ref.Package == nil {
			continue
		}
		version, err := semver.NewVersion("0.1.3")
		require.NoError(t, err)
		lock.Insert(*ref.Package, doupconfig.LockedVersion{
			Requirement: ref.Package.Requirement, Version: version, Digest: "sha256:" + strings.Repeat("a", 64), Size: 1,
		})
	}
	require.NoError(t, lock.Write(lockPath))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "no temp file is left behind")

	loaded, err := doupconfig.LoadLock(lockPath)
	require.NoError(t, err)
	assert.Equal(t, lock, loaded)
	ref, err := config.Platform.Reference()
	require.NoError(t, err)
	assert.Equal(t, "0.1.3", loaded.Find(*ref.Package).Version.String())
}

func TestLockInvalidFilesNameTheFile(t *testing.T) {
	path := write(t, t.TempDir(), doupconfig.LockFileName, "packages = 1")
	_, err := doupconfig.LoadLock(path)
	var fileErr *doupconfig.FileError
	require.ErrorAs(t, err, &fileErr)
	assert.Equal(t, path, fileErr.Path)
}
