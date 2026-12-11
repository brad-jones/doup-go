package src

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func digestOf(content string) digest {
	sum := sha256.Sum256([]byte(content))
	return digest{hex: hex.EncodeToString(sum[:])}
}

func TestCachesContentByDigestAndDiscardsCorruptEntries(t *testing.T) {
	cache := &packageCache{root: t.TempDir(), logger: slog.New(slog.DiscardHandler)}
	d := digestOf("hello")
	_, _, ok, err := cache.get(d)
	require.NoError(t, err)
	assert.False(t, ok)

	writer, err := cache.writer(d)
	require.NoError(t, err)
	_, err = writer.Write([]byte("hel"))
	require.NoError(t, err)
	_, err = writer.Write([]byte("lo"))
	require.NoError(t, err)
	_, _, ok, err = cache.get(d)
	require.NoError(t, err)
	assert.False(t, ok, "unfinished content must not be visible")
	assert.Equal(t, d, writer.digest())
	path, err := writer.finish()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(cache.root, "sha256", d.hex+".wasm"), path)

	got, size, ok, err := cache.get(d)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, path, got)
	assert.Equal(t, uint64(5), size)
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file is left behind")

	require.NoError(t, os.WriteFile(path, []byte("tampered"), 0o644))
	_, _, ok, err = cache.get(d)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.NoFileExists(t, path)
}

func TestAbortedWritesLeaveNothingBehind(t *testing.T) {
	cache := &packageCache{root: t.TempDir(), logger: slog.New(slog.DiscardHandler)}
	d := digestOf("hello")
	writer, err := cache.writer(d)
	require.NoError(t, err)
	_, err = writer.Write([]byte("hel"))
	require.NoError(t, err)
	writer.abort()
	entries, err := os.ReadDir(filepath.Join(cache.root, "sha256"))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestFinishingWhatAnotherWriterCachedFirstIsFine(t *testing.T) {
	cache := &packageCache{root: t.TempDir(), logger: slog.New(slog.DiscardHandler)}
	d := digestOf("hello")
	first, err := cache.writer(d)
	require.NoError(t, err)
	second, err := cache.writer(d)
	require.NoError(t, err)
	for _, writer := range []*cacheWriter{first, second} {
		_, err = writer.Write([]byte("hello"))
		require.NoError(t, err)
		_, err := writer.finish()
		require.NoError(t, err)
	}
	_, size, ok, err := cache.get(d)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, uint64(5), size)
}

func TestDefaultCacheDirIsInDoupsCacheDir(t *testing.T) {
	t.Setenv(CacheDirEnv, filepath.Join("some", "dir"))
	dir, err := DefaultCacheDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("some", "dir", "plugins"), dir)

	t.Setenv(CacheDirEnv, "")
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skip(err)
	}
	dir, err = DefaultCacheDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(base, "doup", "plugins"), dir)
}
