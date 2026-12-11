package tests

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// TestARealPluginFromGHCR locks & fetches an official plugin from ghcr.io, with the default config. It needs the
// network, so it only runs with DOUP_TEST_NETWORK=1.
func TestARealPluginFromGHCR(t *testing.T) {
	if os.Getenv("DOUP_TEST_NETWORK") != "1" {
		t.Skip("set DOUP_TEST_NETWORK=1 to test against ghcr.io")
	}
	cache := t.TempDir()
	pkg := doupwkg.Package{Name: "doup:ecosystem-plugin-cargo", Requirement: requirement(t, "~0.1")}
	release, err := doupwkg.NewClient(doupwkg.Options{CacheDir: cache}).Lock(t.Context(), pkg)
	require.NoError(t, err)
	assert.Equal(t, uint64(0), release.Version.Major())
	assert.Equal(t, uint64(1), release.Version.Minor())
	assert.NotZero(t, release.Size)

	path, err := doupwkg.NewClient(doupwkg.Options{CacheDir: cache}).Fetch(t.Context(), pkg, release)
	require.NoError(t, err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, release.Digest, digestOf(content))
	assert.Equal(t, []byte("\x00asm"), content[:4])
}
