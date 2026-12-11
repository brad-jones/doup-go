package src

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
)

func plugin(use string) doupconfig.DoupRepoPlugin {
	return doupconfig.DoupRepoPlugin{Use: use}
}

func TestMissingModulesReportEverywhereSearched(t *testing.T) {
	dir := t.TempDir()
	_, err := NewModuleResolver(nil, dir).Resolve(t.Context(), plugin("missing.wasm"))
	var notFound *NotFoundError
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, "missing.wasm", notFound.Plugin)
	assert.Equal(t, filepath.Join(dir, "missing.wasm"), notFound.Searched[len(notFound.Searched)-1])

	_, err = NewModuleResolver(nil).Resolve(t.Context(), plugin(filepath.Join(dir, "absolute.wasm")))
	require.ErrorAs(t, err, &notFound)
	assert.Equal(t, []string{filepath.Join(dir, "absolute.wasm")}, notFound.Searched)
}

func TestModulesAreFoundInTheSearchDirs(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "found.wasm"), []byte("hello"), 0o644))
	module, err := NewModuleResolver(nil, t.TempDir(), dir).Resolve(t.Context(), plugin("found.wasm"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "found.wasm"), module.Path)
	// `sha256sum` of "hello".
	assert.Equal(t, "sha256:2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", module.Digest)
}

func TestPackagesMustBeLocked(t *testing.T) {
	resolver := NewModuleResolver(nil)
	_, err := resolver.Resolve(t.Context(), plugin("test:plugin@0.1.0"))
	var notLocked *NotLockedError
	require.ErrorAs(t, err, &notLocked)
	assert.Equal(t, "test:plugin@0.1.0", notLocked.Plugin)
	assert.Equal(t, doupconfig.LockFileName, notLocked.LockFile)

	lock, err := doupconfig.ParseLock([]byte("version = 1\n"))
	require.NoError(t, err)
	_, err = resolver.WithLock(lock, "/repo/doup.lock").Resolve(t.Context(), plugin("test:plugin@0.1.0"))
	require.ErrorAs(t, err, &notLocked)
	assert.Equal(t, "/repo/doup.lock", notLocked.LockFile)
}

func TestInvalidReferencesAreRejected(t *testing.T) {
	_, err := NewModuleResolver(nil).Resolve(t.Context(), plugin("test:plugin@not a version"))
	var invalid *InvalidReferenceError
	require.ErrorAs(t, err, &invalid)
}

func TestOnlyComponentsArePlugins(t *testing.T) {
	_, _, err := detectFlavour([]byte("\x00asm\x01\x00\x00\x00"), ecosystemWorld)
	require.ErrorContains(t, err, "not a WebAssembly component")
}
