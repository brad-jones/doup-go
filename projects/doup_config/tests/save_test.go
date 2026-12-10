package tests

import (
	"path/filepath"
	"testing"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const commentedRepoYAML = `# The repo's config.
$schema: ./schema.json

platform:
  use: doup:github # the platform

ecosystems:
  # Rust
  - use: doup:cargo@^1
`

func TestSaveKeepsTheCommentsOfAYAMLFile(t *testing.T) {
	file := write(t, t.TempDir(), "doup.yaml", commentedRepoYAML)
	config, err := doupconfig.FromFile[repo](file)
	require.NoError(t, err)

	config.Platform.Use = "doup:gitlab"
	config.Ecosystems = append(config.Ecosystems, doupconfig.DoupRepoPlugin{
		Use: "doup:npm@^2", Registry: "ghcr.io/acme", With: map[string]any{"a": "${secret:b}"},
	})
	require.NoError(t, config.Save())

	assert.Equal(t, `# The repo's config.
$schema: ./schema.json
platform:
  use: doup:gitlab # the platform
ecosystems:
  # Rust
  - use: doup:cargo@^1
  - use: doup:npm@^2
    registry: ghcr.io/acme
    with:
      a: ${secret:b}
`, read(t, file))

	reread, err := doupconfig.FromFile[repo](file)
	require.NoError(t, err)
	assert.Equal(t, config, reread)
}

func TestSaveWritesYAMLBackToAYAMLFileAndJSONToAJSONFile(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"doup.yml":  "platform:\n  use: doup:github\necosystems:\n  - use: doup:cargo\n",
		"doup.json": `{"platform": {"use": "doup:github"}, "ecosystems": [{"use": "doup:cargo"}]}`,
	} {
		file := write(t, dir, name, content)
		config, err := doupconfig.FromFile[repo](file)
		require.NoError(t, err)
		config.Platform.Use = "doup:gitlab"
		require.NoError(t, config.Save())

		saved := read(t, file)
		if name == "doup.json" {
			assert.JSONEq(t, `{"platform": {"use": "doup:gitlab"}, "ecosystems": [{"use": "doup:cargo"}]}`, saved)
		} else {
			assert.Equal(t, "platform:\n  use: doup:gitlab\necosystems:\n  - use: doup:cargo\n", saved)
		}
		reread, err := doupconfig.FromFile[repo](file)
		require.NoError(t, err)
		assert.Equal(t, config, reread)
	}
}

func TestToFileWritesAFreshFile(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "doup.yaml", commentedRepoYAML)
	config, err := doupconfig.FromFile[repo](file)
	require.NoError(t, err)
	require.NoError(t, config.ToFile(filepath.Join(dir, "copy.yaml")))
	assert.Equal(t, "$schema: ./schema.json\nplatform:\n  use: doup:github\necosystems:\n  - use: doup:cargo@^1\n",
		read(t, filepath.Join(dir, "copy.yaml")))
}

func TestToFileRejectsAnUnsupportedExtension(t *testing.T) {
	config, err := doupconfig.FromYAML[repo]([]byte(commentedRepoYAML))
	require.NoError(t, err)
	err = config.ToFile(filepath.Join(t.TempDir(), "doup.toml"))
	var unsupported *doupconfig.UnsupportedExtensionError
	assert.ErrorAs(t, err, &unsupported)
	assert.ErrorIs(t, config.Save(), doupconfig.ErrNoSource)
}
