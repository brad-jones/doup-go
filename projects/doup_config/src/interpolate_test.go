package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testVars(name string) (string, bool) {
	value, ok := map[string]string{
		"TOKEN":      "abc",
		"EMPTY":      "",
		"SELF_REF":   "${env:TOKEN}",
		"SECRET_REF": "x${secret:token}",
	}[name]
	return value, ok
}

func resolvedValue(t *testing.T, value any) (any, error) {
	t.Helper()
	return resolveRefs(value, vars{lookup: testVars}, false)
}

func TestResolvesReferencesAnywhereInAnyStringValue(t *testing.T) {
	value, err := resolvedValue(t, map[string]any{
		"a":            "${env:TOKEN}",
		"b":            []any{"x-${env:TOKEN}-y", map[string]any{"c": "${env:TOKEN}${env:TOKEN}"}},
		"${env:TOKEN}": 1.0,
		"d":            true,
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"a": "abc", "b": []any{"x-abc-y", map[string]any{"c": "abcabc"}}, "${env:TOKEN}": 1.0, "d": true,
	}, value)
}

func TestDefaultsApplyWhenUnsetOrEmpty(t *testing.T) {
	for text, expected := range map[string]string{
		"${env:NOPE:-fallback}":  "fallback",
		"${env:EMPTY:-fallback}": "fallback",
		"${env:TOKEN:-fallback}": "abc",
		"${env:NOPE:-}":          "",
		"${env:NOPE:-a:-b}":      "a:-b",
		"${env:EMPTY}":           "",
	} {
		value, err := resolvedValue(t, text)
		require.NoError(t, err, text)
		assert.Equal(t, expected, value, text)
	}
}

func TestOtherDollarSyntaxIsLeftAlone(t *testing.T) {
	for _, text := range []string{
		"${{ secrets.X }}", "${FOO}", "$env:FOO", "a$b", "$", "$$", "${ env:TOKEN}", "${ENV:TOKEN}",
	} {
		value, err := resolvedValue(t, text)
		require.NoError(t, err, text)
		assert.Equal(t, text, value)
	}
}

func TestEscapedReferencesAreLiteral(t *testing.T) {
	value, err := resolvedValue(t, "$${env:TOKEN} ${env:TOKEN}")
	require.NoError(t, err)
	assert.Equal(t, "${env:TOKEN} abc", value)
}

func TestValuesAreNotRescanned(t *testing.T) {
	value, err := resolvedValue(t, "${env:SELF_REF}")
	require.NoError(t, err)
	assert.Equal(t, "${env:TOKEN}", value)
}

func TestUnsetVarsAreAnErrorNamingWhere(t *testing.T) {
	_, err := resolvedValue(t, map[string]any{"repos": []any{map[string]any{"a/b~c": "${env:NOPE}"}}})
	var unset *UnsetEnvVarError
	require.ErrorAs(t, err, &unset)
	assert.Equal(t, &UnsetEnvVarError{Name: "NOPE", Pointer: "/repos/0/a~1b~0c"}, unset)
}

func TestMalformedReferencesAreAnError(t *testing.T) {
	for _, text := range []string{"${env:TOKEN", "${env:}", "${env:1X}", "${env:A-B}", "${env::-x}", "${env:A B}"} {
		_, err := resolvedValue(t, map[string]any{"a": text})
		var invalid *InvalidInterpolationError
		require.ErrorAs(t, err, &invalid, text)
		assert.Equal(t, "/a", invalid.Pointer)
		assert.NotContains(t, err.Error(), text)
	}
}

func TestVarsThatAreNotAllowedAreNeverRead(t *testing.T) {
	resolve := func(text string) (any, error) {
		read := []string{}
		lookup := func(name string) (string, bool) {
			read = append(read, name)
			return testVars(name)
		}
		value, err := resolveRefs(
			text,
			vars{lookup: lookup, allow: func(name string) bool { return name == "EMPTY" }},
			false,
		)
		assert.NotContains(t, read, "TOKEN")
		return value, err
	}
	value, err := resolve("${env:EMPTY}")
	require.NoError(t, err)
	assert.Equal(t, "", value)

	value, err = resolve("${env:TOKEN:-fallback}")
	require.NoError(t, err)
	assert.Equal(t, "fallback", value)

	_, err = resolve("${env:TOKEN}")
	var notAllowed *EnvVarNotAllowedError
	require.ErrorAs(t, err, &notAllowed)
	assert.Equal(t, "TOKEN", notAllowed.Name)
}

func TestCheckValidatesSyntaxWithoutResolving(t *testing.T) {
	value := map[string]any{"a": "${env:NOPE}", "b": "$${env:X}"}
	require.NoError(t, checkRefs(value))
	assert.Equal(t, map[string]any{"a": "${env:NOPE}", "b": "$${env:X}"}, value)

	var invalid *InvalidInterpolationError
	assert.ErrorAs(t, checkRefs(map[string]any{"a": "${env:"}), &invalid)
}

func TestSecretRefsInEnvValuesAreEscapedWhenAsked(t *testing.T) {
	value, err := resolveRefs("${env:SECRET_REF}", vars{lookup: testVars}, true)
	require.NoError(t, err)
	assert.Equal(t, "x$${secret:token}", value)

	value, err = resolveRefs("${env:SECRET_REF} ${secret:a}", vars{lookup: testVars}, false)
	require.NoError(t, err)
	assert.Equal(t, "x${secret:token} ${secret:a}", value)
}

func TestSecretRefsAreReplacedByNameAndPointer(t *testing.T) {
	var seen []string
	value, err := replaceSecretRefs(
		map[string]any{"a": "Bearer ${secret:token}", "b": []any{"$${secret:literal}", "${secret:x_1}${secret:token}"}},
		"/with",
		func(name, pointer string) (string, error) {
			seen = append(seen, name+"@"+pointer)
			return "<" + name + ">", nil
		},
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": "Bearer <token>", "b": []any{"${secret:literal}", "<x_1><token>"}}, value)
	assert.Equal(t, []string{"token@/with/a", "x_1@/with/b/1", "token@/with/b/1"}, seen)
}

func TestMalformedSecretRefsAreAnError(t *testing.T) {
	for _, text := range []string{"${secret:token", "${secret:}", "${secret:Token}", "${secret:1x}", "${secret:a-b}"} {
		err := checkSecretRefs(map[string]any{"a": text}, "/with")
		var invalid *InvalidInterpolationError
		require.ErrorAs(t, err, &invalid, text)
		assert.Equal(t, "/with/a", invalid.Pointer)
	}
	assert.NoError(t, checkSecretRefs(map[string]any{"a": "${secret:ok} $${secret:Not-Checked"}, ""))
}
