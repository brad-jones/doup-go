package src

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pairs(kvs ...string) [][2]string {
	out := make([][2]string, 0, len(kvs)/2)
	for i := 0; i+1 < len(kvs); i += 2 {
		out = append(out, [2]string{kvs[i], kvs[i+1]})
	}
	return out
}

func envOf(t *testing.T, prefix string, kvs ...string) any {
	t.Helper()
	value, err := envValue(pairs(kvs...), prefix)
	require.NoError(t, err)
	return value
}

func TestEnvNestedObjects(t *testing.T) {
	assert.Equal(t, map[string]any{"foo": map[string]any{"bar": "baz"}}, envOf(t, "APP", "APP_FOO__BAR", "baz"))
}

func TestEnvSingleUnderscoresArePartOfTheKeyAtAnyDepth(t *testing.T) {
	assert.Equal(t,
		map[string]any{
			"git_backend": "grit",
			"repos":       []any{map[string]any{"auth": map[string]any{"key_path": "/k"}}},
		},
		envOf(t, "APP", "APP_GIT_BACKEND", "grit", "APP_REPOS__0__AUTH__KEY_PATH", "/k"),
	)
}

func TestEnvArraysAndDeepNesting(t *testing.T) {
	assert.Equal(t,
		map[string]any{
			"list":  []any{"a", "b"},
			"a":     map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{"e": "deep"}}}},
			"users": []any{map[string]any{"name": "x", "tags": []any{"t"}}},
		},
		envOf(t, "APP",
			"APP_LIST__0", "a", "APP_LIST__1", "b", "APP_A__B__C__D__E", "deep",
			"APP_USERS__0__NAME", "x", "APP_USERS__0__TAGS__0", "t"),
	)
}

func TestEnvPrefixFilters(t *testing.T) {
	assert.Equal(t, map[string]any{"x": "1"}, envOf(t, "APP", "APP_X", "1", "OTHER_Y", "2", "APPLE_Z", "3"))
	assert.Equal(t, map[string]any{"y": "2"}, envOf(t, "DOUP", "DOUPBOT_X", "1", "DOUP_Y", "2"))
}

func TestEnvInvalidSegmentsAreRejected(t *testing.T) {
	for _, name := range []string{"APP__GIT_BACKEND", "APP_X___Y", "APP_X____Y", "APP_X__", "APP_X_", "APP_"} {
		_, err := envValue(pairs(name, "secret"), "APP")
		var invalid *InvalidEnvVarError
		require.ErrorAs(t, err, &invalid, name)
		assert.Equal(t, name, invalid.Name)
		assert.NotContains(t, err.Error(), "secret")
	}
}

func TestEnvTopLevelArray(t *testing.T) {
	assert.Equal(t, []any{"bar"}, envOf(t, "FOO", "FOO_0", "bar"))
}

func TestEnvIndexesAboveTheMaxAreKeys(t *testing.T) {
	value := envOf(t, "APP", "APP_HUGE__65536", "x", "APP_MAX__65535", "y").(map[string]any)
	assert.Equal(t, map[string]any{"65536": "x"}, value["huge"])
	assert.Len(t, value["max"], maxArrayIndex+1)
}

func TestEnvSignedNumbersAreKeys(t *testing.T) {
	assert.Equal(t, map[string]any{"list": map[string]any{"+1": "x"}}, envOf(t, "APP", "APP_LIST__+1", "x"))
}

func TestEnvConflictingPathsResolveTheSameWhateverTheOrder(t *testing.T) {
	kvs := []string{"APP_A", "x", "APP_A__B", "y", "APP_L__0", "z", "APP_L__K", "w"}
	expected := map[string]any{"a": map[string]any{"b": "y"}, "l": map[string]any{"k": "w"}}
	assert.Equal(t, expected, envOf(t, "APP", kvs...))

	reversed := pairs(kvs...)
	slices.Reverse(reversed)
	value, err := envValue(reversed, "APP")
	require.NoError(t, err)
	assert.Equal(t, expected, value)
}

func TestEnvNoMatchesGivesAnEmptyObject(t *testing.T) {
	assert.Equal(t, map[string]any{}, envOf(t, "NOPE", "A", "1"))
}

func layered(t *testing.T, scope string, kvs ...string) (any, error) {
	t.Helper()
	env := make(environ, 0, len(kvs)/2)
	for i := 0; i+1 < len(kvs); i += 2 {
		env = append(env, kvs[i]+"="+kvs[i+1])
	}
	return layeredEnvValue(env, "APP", scope)
}

func TestLayeredEnv(t *testing.T) {
	value, err := layered(t, "", "APP_X", "1", "APP_0_X", "2", "APP_0__Y", "3", "APP_0", "4")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"x": "1"}, value, "scoped vars are skipped without a scope")

	value, err = layered(t, "APP_1", "APP_0_X", "1")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{}, value, "only scoped vars of another scope give an object")

	value, err = layered(t, "APP_0", "APP_X", "1", "APP_Y", "y", "APP_0_X", "2")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"x": "2", "y": "y"}, value, "the scope wins")

	value, err = layered(t, "APP_1", "APP_X", "1", "APP_10_X", "2")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"x": "1"}, value, "other scopes are ignored")

	value, err = layered(t, "APP_0", "APP_0_LIST__0__SOME_KEY", "v")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"list": []any{map[string]any{"some_key": "v"}}}, value)

	_, err = layered(t, "APP_0", "APP_0__LIST__0__USE", "v")
	var invalid *InvalidEnvVarError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, "APP_0__LIST__0__USE", invalid.Name)
}

func TestMergeValues(t *testing.T) {
	assert.Equal(t,
		map[string]any{"a": "1", "b": map[string]any{"c": "9", "d": "3"}, "e": "4"},
		mergeValues(
			map[string]any{"a": "1", "b": map[string]any{"c": "2", "d": "3"}},
			map[string]any{"b": map[string]any{"c": "9"}, "e": "4"},
		),
		"objects merge by key",
	)
	assert.Equal(t,
		map[string]any{"l": []any{map[string]any{"x": "1"}, map[string]any{"x": "9"}, map[string]any{"x": "3"}}},
		mergeValues(
			map[string]any{"l": []any{map[string]any{"x": "1"}, map[string]any{"x": "2"}}},
			map[string]any{"l": []any{nil, map[string]any{"x": "9"}, map[string]any{"x": "3"}}},
		),
		"arrays merge by index & append",
	)
	assert.Equal(t, map[string]any{"a": "1"}, mergeValues(map[string]any{"a": "1"}, map[string]any{"a": nil}))
	assert.Equal(t, map[string]any{"a": "x"},
		mergeValues(map[string]any{"a": map[string]any{"b": "1"}}, map[string]any{"a": "x"}))
}
