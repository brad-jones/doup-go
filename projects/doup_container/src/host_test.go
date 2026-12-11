package src

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dockerConfig points the docker config at a temp dir holding config.json & the given contexts (name → host).
func dockerConfig(t *testing.T, config string, contexts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600))
	for name, host := range contexts {
		digest := sha256.Sum256([]byte(name))
		meta := filepath.Join(dir, "contexts", "meta", hex.EncodeToString(digest[:]))
		require.NoError(t, os.MkdirAll(meta, 0o700))
		content, err := json.Marshal(map[string]any{
			"Name":      name,
			"Metadata":  map[string]any{},
			"Endpoints": map[string]any{"docker": map[string]any{"Host": host}},
		})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(meta, "meta.json"), content, 0o600))
	}
}

func TestContextHost(t *testing.T) {
	contexts := map[string]string{"desktop": "unix:///desktop.sock", "remote": "tcp://remote:2375"}

	t.Run("the current context", func(t *testing.T) {
		dockerConfig(t, `{"currentContext":"desktop"}`, contexts)
		host, err := contextHost()
		require.NoError(t, err)
		assert.Equal(t, "unix:///desktop.sock", host)
	})

	t.Run("DOCKER_CONTEXT wins over the current context", func(t *testing.T) {
		dockerConfig(t, `{"currentContext":"desktop"}`, contexts)
		t.Setenv("DOCKER_CONTEXT", "remote")
		host, err := contextHost()
		require.NoError(t, err)
		assert.Equal(t, "tcp://remote:2375", host)
	})

	t.Run("DOCKER_HOST wins over any context, leaving it to the client", func(t *testing.T) {
		dockerConfig(t, `{"currentContext":"desktop"}`, contexts)
		t.Setenv("DOCKER_HOST", "unix:///env.sock")
		host, err := contextHost()
		require.NoError(t, err)
		assert.Empty(t, host)
	})

	t.Run("the default context leaves it to the client", func(t *testing.T) {
		dockerConfig(t, `{}`, contexts)
		host, err := contextHost()
		require.NoError(t, err)
		assert.Empty(t, host)
	})

	t.Run("a missing context is an error", func(t *testing.T) {
		dockerConfig(t, `{"currentContext":"gone"}`, contexts)
		_, err := contextHost()
		assert.ErrorContains(t, err, `"gone"`)
	})
}
