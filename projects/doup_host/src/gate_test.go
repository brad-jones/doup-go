package src

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/samyfodil/wazy/sys"
	"github.com/samyfodil/wazy/sysfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWritesAreDiscardedUntilGranted(t *testing.T) {
	gate := &gate{}
	var out bytes.Buffer
	w := &gatedWriter{gate: gate, w: &out}

	n, err := w.Write([]byte("configure"))
	require.NoError(t, err)
	assert.Equal(t, len("configure"), n)
	assert.Empty(t, out.String())

	gate.grant()
	_, err = w.Write([]byte("granted"))
	require.NoError(t, err)
	assert.Equal(t, "granted", out.String())
}

func TestMountsAreClosedUntilGranted(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644))
	gate := &gate{}
	mount := &mountFS{fs: sysfs.DirFS(dir), gate: gate}

	_, errno := mount.OpenFile("file", sys.O_RDONLY, 0)
	assert.Equal(t, sys.EACCES, errno)
	_, errno = mount.OpenFile(".", sys.O_RDONLY|sys.O_DIRECTORY, 0)
	assert.Equal(t, sys.EACCES, errno)
	_, errno = mount.Stat("file")
	assert.Equal(t, sys.EACCES, errno)
	assert.Equal(t, sys.EACCES, mount.Mkdir("new", 0o755))

	gate.grant()
	file, errno := mount.OpenFile("file", sys.O_RDWR, 0)
	require.Zero(t, errno)
	require.Zero(t, file.Close())
	assert.Zero(t, mount.Mkdir("new", 0o755))
}

func TestTheMountItselfIsABareDirUntilGranted(t *testing.T) {
	dir := t.TempDir()
	gate := &gate{}
	mount := &mountFS{fs: sysfs.DirFS(dir), gate: gate}

	for _, path := range []string{".", ""} {
		st, errno := mount.Stat(path)
		require.Zero(t, errno, path)
		assert.Equal(t, sys.Stat_t{Mode: fs.ModeDir | 0o555}, st, path)
		st, errno = mount.Lstat(path)
		require.Zero(t, errno, path)
		assert.Equal(t, sys.Stat_t{Mode: fs.ModeDir | 0o555}, st, path)
	}

	gate.grant()
	st, errno := mount.Stat(".")
	require.Zero(t, errno)
	assert.True(t, st.Mode.IsDir())
	assert.NotZero(t, st.Mtim, "the real dir's stat once granted")
}

func TestReadOnlyMountsRefuseWrites(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o644))
	gate := &gate{}
	gate.grant()
	mount := &mountFS{fs: sysfs.DirFS(dir), gate: gate, readOnly: true}

	file, errno := mount.OpenFile("file", sys.O_RDONLY, 0)
	require.Zero(t, errno)
	require.Zero(t, file.Close())

	for name, flag := range map[string]sys.Oflag{
		"write":    sys.O_WRONLY,
		"rdwr":     sys.O_RDWR,
		"truncate": sys.O_RDONLY | sys.O_TRUNC,
		"create":   sys.O_RDONLY | sys.O_CREAT,
	} {
		path := "file"
		if name == "create" {
			path = "missing"
		}
		_, errno := mount.OpenFile(path, flag, 0o644)
		assert.Equal(t, sys.EROFS, errno, name)
	}
	_, errno = mount.OpenFile("file", sys.O_RDONLY|sys.O_CREAT|sys.O_EXCL, 0o644)
	assert.Equal(t, sys.EEXIST, errno)
	assert.Equal(t, sys.EROFS, mount.Mkdir("new", 0o755))
	assert.Equal(t, sys.EROFS, mount.Unlink("file"))
	assert.Equal(t, sys.EROFS, mount.Rename("file", "other"))
	assert.FileExists(t, filepath.Join(dir, "file"))
}
