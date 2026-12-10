package src

import (
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const repoYAML = `
$schema: ./path/to/repo.schema.json
platform:
  use: doup:github@^1
  with:
    optional: values
ecosystems:
  - use: doup:doup@^0.1.0
  - use: doup:npm@1.2.3
    with:
      optional: values
`

func validRepo(value any) bool {
	return validateSchema(repoKind.schema, value) == nil
}

func plugin(use string, with map[string]any) DoupRepoPlugin {
	return DoupRepoPlugin{Use: use, With: with}
}

func TestRepoParsesUseAndWithAndRoundTrips(t *testing.T) {
	config, err := FromYAML[DoupRepoConfigFile]([]byte(repoYAML))
	require.NoError(t, err)
	assert.Equal(t, plugin("doup:github@^1", map[string]any{"optional": "values"}), config.Platform)
	assert.Equal(t, []DoupRepoPlugin{
		plugin("doup:doup@^0.1.0", nil), plugin("doup:npm@1.2.3", map[string]any{"optional": "values"}),
	}, config.Ecosystems)
	assert.Equal(t, []*DoupRepoPlugin{&config.Platform, &config.Ecosystems[0], &config.Ecosystems[1]}, config.Plugins())
	assert.Empty(t, config.LockPath(), "not loaded from a file")
	roundTrips(t, config)
}

func TestRepoReferenceParsesModulesAndPackages(t *testing.T) {
	ref := func(p DoupRepoPlugin) PluginRef {
		t.Helper()
		r, err := p.Reference()
		require.NoError(t, err)
		return r
	}
	assert.Equal(t, PluginRef{ModulePath: "./a/b.wasm"}, ref(plugin("./a/b.wasm", nil)))
	assert.Equal(t, PluginRef{ModulePath: `C:\a\b.wasm`}, ref(plugin(`C:\a\b.wasm`, nil)))

	pkg := ref(plugin("doup:cargo@0.1.0", nil)).Package
	assert.Equal(t, "doup:cargo", pkg.Name)
	assert.Equal(t, "0.1.0", pkg.Requirement.String())
	assert.True(t, pkg.Requirement.Check(semver.MustParse("0.1.0")))
	assert.False(t, pkg.Requirement.Check(semver.MustParse("0.1.1")), "a bare version is exact")

	pkg = ref(plugin("doup:cargo", nil)).Package
	assert.Equal(t, "*", pkg.Requirement.String())
	assert.True(t, pkg.Requirement.Check(semver.MustParse("9.9.9")))

	registered := plugin("doup:cargo@^1.2.3", nil)
	registered.Registry = "ghcr.io/acme"
	pkg = ref(registered).Package
	assert.Equal(t, "ghcr.io/acme", pkg.Registry)
	assert.True(t, pkg.Requirement.Check(semver.MustParse("1.9.0")))
	assert.Equal(t, "doup:cargo@^1.2.3 (from ghcr.io/acme)", pkg.String())
}

func TestRepoReferenceRejectsInvalidRequirements(t *testing.T) {
	p := plugin("doup:cargo@not-semver", nil)
	_, err := p.Reference()
	var invalid *InvalidVersionRequirementError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, "doup:cargo@not-semver", invalid.Plugin)
}

func TestRepoNameIsTheWasmFileStemOrTheUnversionedPackage(t *testing.T) {
	for use, name := range map[string]string{
		"./target/wasm32-wasip3/release/doup_ecosystem_plugin_cargo.wasm": "cargo",
		"doup:ecosystem-plugin-cargo@0.1.0":                               "cargo",
		"doup:platform-plugin-github@1":                                   "github",
		"acme:ecosystem-plugin-cargo":                                     "acme-ecosystem-plugin-cargo",
		`C:\plugins\npm.wasm`:                                             "npm",
		"cargo.wasm":                                                      "cargo",
		"doup:cargo@^1.2.3":                                               "doup-cargo",
		"doup:cargo":                                                      "doup-cargo",
	} {
		p := plugin(use, nil)
		assert.Equal(t, name, p.Name(), use)
	}
}

func TestRepoEnvPrefixIncludesTheIndex(t *testing.T) {
	assert.Equal(t, "DOUP_REPO_3", RepoEnvPrefix(3))
}

func TestRepoSchema(t *testing.T) {
	for _, registry := range []string{"ghcr.io", "ghcr.io/brad-jones", "localhost:5000/a/b"} {
		pkg := map[string]any{"use": "doup:github@1", "registry": registry}
		assert.True(t, validRepo(map[string]any{"platform": pkg, "ecosystems": []any{pkg}}), registry)
	}
	ecosystems := `, "ecosystems": [{"use": "doup:doup"}]}`
	for _, platform := range []string{
		`{"use": "./a.wasm", "registry": "ghcr.io"}`,
		`{"use": "doup:github", "registry": "https://ghcr.io"}`,
		`{"use": "doup:github", "registry": ""}`,
		`"doup:github"`,
		`{"doup:github": {"a": "b"}}`,
		`{"with": {"a": "b"}}`,
		`{"use": "doup:github", "uses": "typo"}`,
		`{"use": "not a ref"}`,
		`{"use": "doup:github", "with": "nope"}`,
	} {
		assert.False(t, validRepo(jsonValue(t, `{"platform": `+platform+ecosystems)), platform)
	}
	assert.False(t, validRepo(jsonValue(t, `{"platform": {"use": "doup:github"}, "ecosystems": []}`)))

	p := `{"use": "doup:github", "with": {"anything": "goes"}}`
	assert.True(t, validRepo(jsonValue(t, `{"$schema": "./s.json", "platform": `+p+`, "ecosystems": [`+p+`]}`)))
	assert.False(t, validRepo(jsonValue(t, `{"log": "x", "platform": `+p+`, "ecosystems": [`+p+`]}`)))
	assert.True(t, validRepo(jsonValue(t, `{"with": {"a": "b"}, "platform": `+p+`, "ecosystems": [`+p+`]}`)))
	assert.False(t, validRepo(jsonValue(t, `{"with": "nope", "platform": `+p+`, "ecosystems": [`+p+`]}`)))
	for _, use := range []string{"./a.wasm", "../b/c.wasm", "/abs/d.wasm", "target/e.wasm"} {
		pl := map[string]any{"use": use}
		assert.True(t, validRepo(map[string]any{"platform": pl, "ecosystems": []any{pl}}), use)
	}
}

func repoFromEnv(t *testing.T, scope string, kvs ...string) (*DoupRepoConfigFile, error) {
	t.Helper()
	env := make([]string, 0, len(kvs)/2)
	for i := 0; i+1 < len(kvs); i += 2 {
		env = append(env, kvs[i]+"="+kvs[i+1])
	}
	return FromEnv[DoupRepoConfigFile](WithEnviron(env), WithEnvScope(scope))
}

func TestRepoTheSharedWithIsMergedShallowlyIntoEveryPluginOnceResolved(t *testing.T) {
	data := []byte(`
with:
  github_token: ${env:TOKEN}
  nested: { a: shared }
platform:
  use: doup:github@^1
  with:
    nested: { b: own }
ecosystems:
  - use: doup:cargo@^1
  - use: doup:npm@^1
    with:
      github_token: own
`)
	literal, err := FromYAML[DoupRepoConfigFile](data)
	require.NoError(t, err)
	assert.Equal(t, "${env:TOKEN}", literal.With["github_token"], "the literal view is left as written")
	assert.Nil(t, literal.Ecosystems[0].With)
	roundTrips(t, literal)

	value, err := parseYAML(data)
	require.NoError(t, err)
	config, err := resolved[DoupRepoConfigFile](value, "", vars{lookup: environ{"TOKEN=abc"}.lookup})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"github_token": "abc", "nested": map[string]any{"b": "own"}}, config.Platform.With)
	assert.Equal(t, map[string]any{"github_token": "abc", "nested": map[string]any{"a": "shared"}},
		config.Ecosystems[0].With)
	assert.Equal(t, map[string]any{"github_token": "own", "nested": map[string]any{"a": "shared"}},
		config.Ecosystems[1].With)
}

func TestRepoEnvOverrides(t *testing.T) {
	config, err := repoFromEnv(t, "",
		"DOUP_REPO_PLATFORM__USE", "doup:github@^1",
		"DOUP_REPO_PLATFORM__WITH__FOO", "bar",
		"DOUP_REPO_ECOSYSTEMS__0__USE", "doup:npm@1.2.3",
		"DOUP_REPO_ECOSYSTEMS__0__WITH__SOME_KEY", "baz",
		"DOUP_REPO_WITH__GITHUB_TOKEN", "abc",
	)
	require.NoError(t, err)
	assert.Equal(t, "doup:github@^1", config.Platform.Use)
	assert.Equal(t, map[string]any{"foo": "bar", "github_token": "abc"}, config.Platform.With)
	assert.Equal(t, map[string]any{"some_key": "baz", "github_token": "abc"}, config.Ecosystems[0].With)
}

func TestRepoScopedEnvOverridesGlobalEnv(t *testing.T) {
	env := []string{
		"DOUP_REPO_PLATFORM__USE", "doup:gitlab@^2",
		"DOUP_REPO_ECOSYSTEMS__0__USE", "doup:npm@1.2.3",
		"DOUP_REPO_0_PLATFORM__USE", "doup:bitbucket@^3",
		"DOUP_REPO_0_ECOSYSTEMS__0__WITH__SOME_KEY", "baz",
	}
	config, err := repoFromEnv(t, RepoEnvPrefix(0), env...)
	require.NoError(t, err)
	assert.Equal(t, "doup:bitbucket@^3", config.Platform.Use)
	assert.Equal(t, map[string]any{"some_key": "baz"}, config.Ecosystems[0].With)

	config, err = repoFromEnv(t, RepoEnvPrefix(1), env...)
	require.NoError(t, err)
	assert.Equal(t, "doup:gitlab@^2", config.Platform.Use, "another repo's scope does not apply")
	assert.Nil(t, config.Ecosystems[0].With)
}

func TestRepoIncompleteEnvIsRejected(t *testing.T) {
	_, err := repoFromEnv(t, "")
	var schemaErr *SchemaError
	assert.ErrorAs(t, err, &schemaErr)
}

func TestRepoSecretRefsAndNetworksLoadButEnvVarsCannotAddSecretRefs(t *testing.T) {
	value := jsonValue(t, `{
		"with": {"github_token": "${secret:github_token}", "sneaky": "${env:SNEAKY}"},
		"platform": {"use": "doup:github@1", "network": {"allow": ["api.github.com"], "cache": false}},
		"ecosystems": [{"use": "doup:cargo@1", "network": false}, {"use": "doup:npm@1", "network": "true"}]
	}`)
	config, err := resolved[DoupRepoConfigFile](value, "", vars{lookup: environ{"SNEAKY=${secret:other}"}.lookup})
	require.NoError(t, err)
	assert.Equal(t, "${secret:github_token}", config.Platform.With["github_token"])
	assert.Equal(t, "$${secret:other}", config.Platform.With["sneaky"])
	cache := false
	assert.Equal(t, &PluginNetwork{Allow: []string{"api.github.com"}, Cache: &cache}, config.Platform.Network)
	assert.False(t, config.Platform.Network.CacheEnabled())
	assert.Equal(t, &PluginNetwork{Disabled: true}, config.Ecosystems[0].Network)
	assert.Equal(t, &PluginNetwork{}, config.Ecosystems[1].Network)
	roundTrips(t, config)
}

func TestRepoMalformedSecretRefsAndRulesAreRejected(t *testing.T) {
	ecosystems := `, "ecosystems": [{"use": "doup:cargo"}]}`
	_, err := FromJSON[DoupRepoConfigFile]([]byte(
		`{"platform": {"use": "doup:github", "with": {"t": "${secret:Bad}"}}` + ecosystems))
	var invalid *InvalidInterpolationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, "/platform/with/t", invalid.Pointer)

	_, err = FromJSON[DoupRepoConfigFile]([]byte(
		`{"platform": {"use": "doup:github", "network": {"allow": ["a b"]}}` + ecosystems))
	var rule *InvalidNetworkRuleError
	require.ErrorAs(t, err, &rule)
	assert.Equal(t, "/platform/network/allow/0", rule.Pointer)

	_, err = FromJSON[DoupRepoConfigFile]([]byte(
		`{"platform": {"use": "doup:github", "network": {"deny": ["${env:HOST}"]}}` + ecosystems))
	assert.NoError(t, err, "rules using env refs are only checked once resolved")
}
