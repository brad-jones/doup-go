package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func patched(t *testing.T, original, updated string) string {
	t.Helper()
	out, ok := patchYAML([]byte(original), []byte(updated))
	require.True(t, ok, "patch failed")
	readBack, err := decodeYAML(out)
	require.NoError(t, err)
	want, err := decodeYAML([]byte(updated))
	require.NoError(t, err)
	assert.Equal(t, want, readBack, string(out))
	return string(out)
}

func TestPatchYAMLKeepsCommentsWhileEditingAScalar(t *testing.T) {
	assert.Equal(t, "# A comment.\nname: b # the name\n", patched(t, "# A comment.\nname: a # the name\n", "name: b\n"))
}

func TestPatchYAMLAppendsToASequenceKeepingCommentsAndTheNewKeyOrder(t *testing.T) {
	original := "# The repo's config.\n$schema: ./schema.json\n\nplatform:\n  use: doup:github # the platform\n\n" +
		"ecosystems:\n  # Rust\n  - use: doup:cargo@1\n"
	updated := "$schema: ./schema.json\nplatform:\n  use: doup:github\necosystems:\n- use: doup:cargo@1\n" +
		"- use: doup:npm@2\n  registry: ghcr.io/acme\n  with:\n    a: ${secret:b}\n"
	assert.Equal(t,
		"# The repo's config.\n$schema: ./schema.json\nplatform:\n  use: doup:github # the platform\n"+
			"ecosystems:\n  # Rust\n  - use: doup:cargo@1\n  - use: doup:npm@2\n    registry: ghcr.io/acme\n"+
			"    with:\n      a: ${secret:b}\n",
		patched(t, original, updated),
	)
}

func TestPatchYAMLAppendsToAFlowSequence(t *testing.T) {
	// Flow style is kept, a `:` within a flow scalar is quoted to be safe.
	assert.Equal(t,
		"platform: {use: 'doup:github'}\necosystems: [{use: 'doup:cargo'}, {use: 'doup:npm'}]\n",
		patched(t,
			"platform: { use: doup:github }\necosystems: [{ use: doup:cargo }]\n",
			"platform:\n  use: doup:github\necosystems:\n- use: doup:cargo\n- use: doup:npm\n",
		),
	)
}

func TestPatchYAMLEditsRemovesAndAddsValues(t *testing.T) {
	out := patched(t,
		"a: 1 # one\nb:\n  c: x # see\n  d: [1, 2]\ne: gone\nl:\n  - 1\n  - 2\n",
		"a: 2\nb:\n  c: y\n  d: [1]\nf: true\nl: [1]\n",
	)
	assert.Contains(t, out, "# one")
	assert.Contains(t, out, "# see")
	assert.NotContains(t, out, "gone")
}

func TestPatchYAMLKeepsQuotingAndQuotesWhatNeedsIt(t *testing.T) {
	assert.Equal(t, "a: 'x' # q\nb: 'true'\n", patched(t, "a: 'y' # q\nb: x\n", "a: x\nb: 'true'\n"))
}

func TestPatchYAMLGivesUpWithoutAMappingOnBothSides(t *testing.T) {
	for _, pair := range [][2]string{{"- a\n", "a: 1\n"}, {"a: 1\n", "- a\n"}, {"a: [\n", "a: 1\n"}} {
		_, ok := patchYAML([]byte(pair[0]), []byte(pair[1]))
		assert.False(t, ok, pair)
	}
}

func TestToYAMLIsBlockStyleInFieldOrder(t *testing.T) {
	config, err := FromJSON[DoupRepoConfigFile]([]byte(`{
		"ecosystems": [{"use": "doup:cargo", "with": {"n": "1", "b": true, "m": "a\nb\n"}}],
		"platform": {"network": false, "use": "doup:github"}
	}`))
	require.NoError(t, err)
	out, err := config.ToYAML()
	require.NoError(t, err)
	assert.Equal(t,
		"platform:\n  use: doup:github\n  network: false\necosystems:\n  - use: doup:cargo\n    with:\n"+
			"      b: true\n      m: |\n        a\n        b\n      n: '1'\n",
		string(out),
	)
}
