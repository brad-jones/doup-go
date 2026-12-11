package src

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parse(t *testing.T, text string) *Config {
	t.Helper()
	config, err := ParseConfig([]byte(text))
	require.NoError(t, err)
	return config
}

func name(t *testing.T, text string) packageName {
	t.Helper()
	parsed, err := parsePackageName(text)
	require.NoError(t, err)
	return parsed
}

func TestBuiltinConfigMapsTheDoupNamespace(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv(ConfigFileEnv, "")
	config, err := DefaultConfig()
	require.NoError(t, err)

	mapping, ok := config.resolve(name(t, "doup:ecosystem-plugin-cargo"))
	require.True(t, ok)
	assert.Equal(t, "doup-go", mapping.registry)
	require.NotNil(t, mapping.metadata)
	assert.Equal(t, ociProtocol, mapping.metadata.protocol())
	registry, prefix, err := mapping.metadata.oci()
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io", registry)
	assert.Equal(t, "brad-jones/", prefix)

	mapping, ok = config.resolve(name(t, "wasi:http"))
	require.True(t, ok)
	assert.Equal(t, "wasi.dev", mapping.registry)
	_, ok = config.resolve(name(t, "acme:thing"))
	assert.False(t, ok)
}

func TestDefaultConfigMergesTheGlobalConfigThenTheConfigFile(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("APPDATA", configHome)
	global, err := globalConfigPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(global), 0o755))
	require.NoError(t, os.WriteFile(global, []byte(`
		default_registry = "global.example.com"
		[namespace_registries]
		doup = "mirror.example.com"
		acme = "acme.example.com"
	`), 0o644))
	file := filepath.Join(t.TempDir(), "wasm-pkg.toml")
	require.NoError(t, os.WriteFile(file, []byte(`
		[namespace_registries]
		acme = "file.example.com"
	`), 0o644))
	t.Setenv(ConfigFileEnv, file)

	config, err := DefaultConfig()
	require.NoError(t, err)
	for namespace, registry := range map[string]string{
		"doup":  "mirror.example.com",
		"acme":  "file.example.com",
		"other": "global.example.com",
	} {
		mapping, ok := config.resolve(name(t, namespace+":x"))
		require.True(t, ok)
		assert.Equal(t, registry, mapping.registry, namespace)
	}

	t.Setenv(ConfigFileEnv, filepath.Join(t.TempDir(), "missing.toml"))
	_, err = DefaultConfig()
	var invalid *InvalidConfigError
	require.ErrorAs(t, err, &invalid)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLaterConfigsWinAndRegistrySettingsMerge(t *testing.T) {
	config := parse(t, `
		default_registry = "example.com"
		[namespace_registries]
		acme = "acme.dev"
		[package_registry_overrides]
		"acme:special" = "special.acme.dev"
		[registry."ghcr.io".oci]
		auth = { username = "me", password = "secret" }
		[registry."local.test"]
		default = "local"
		[registry."local.test".local]
		root = "/registry"
	`)
	config.Merge(parse(t, `
		[namespace_registries]
		acme = "mirror.acme.dev"
		[registry."ghcr.io".oci]
		protocol = "http"
		[registry."ghcr.io".warg]
		anything = 1
	`))

	for pkg, registry := range map[string]string{
		"acme:x":       "mirror.acme.dev",
		"acme:special": "special.acme.dev",
		"other:x":      "example.com",
	} {
		mapping, ok := config.resolve(name(t, pkg))
		require.True(t, ok)
		assert.Equal(t, registry, mapping.registry, pkg)
		assert.Nil(t, mapping.metadata, pkg)
	}

	ghcr := config.registryConfig("ghcr.io")
	assert.Empty(t, ghcr.backend(), "two backends & no default")
	oci, err := ghcr.oci()
	require.NoError(t, err)
	assert.Equal(t, ociConfig{username: "me", password: "secret", hasAuth: true, plainHTTP: true}, oci)

	local := config.registryConfig("local.test")
	assert.Equal(t, localProtocol, local.backend())
	root, err := local.localRoot()
	require.NoError(t, err)
	assert.Equal(t, "/registry", root)

	// base64 `user:pass`, with or without padding, as wkg takes it.
	for _, encoded := range []string{"dXNlcjpwYXNz", "cGluZzpwb25n", "dXNlcjpwYXM="} {
		oci, err := parse(t, `[registry."x.io".oci]`+"\nauth = \""+encoded+"\"").registryConfig("x.io").oci()
		require.NoError(t, err, encoded)
		assert.True(t, oci.hasAuth, encoded)
	}
	oci, err = parse(t, "[registry.\"x.io\".oci]\nauth = \"dXNlcjpwYXNz\"").registryConfig("x.io").oci()
	require.NoError(t, err)
	assert.Equal(t, "pass", oci.password)
	assert.Equal(t, ociProtocol, parse(t, "[registry.\"x.io\".oci]\n").registryConfig("x.io").backend())
}

func TestInvalidConfigsAreRejected(t *testing.T) {
	for _, text := range []string{
		"[namespace_registries",
		"unknown = 1",
		"default_registry = 1",
		"default_registry = \"not a host\"",
		"[namespace_registries]\nAcme = \"acme.dev\"",
		"[namespace_registries]\nacme = { other = \"y\" }",
		"[namespace_registries]\nacme = { registry = \"acme.dev\" }",
		"[namespace_registries]\nacme = { registry = \"acme.dev\", metadata = { preferredProtocol = 1 } }",
		"[package_registry_overrides]\nacme = \"acme.dev\"",
		"[registry.\"a b\"]\ndefault = \"oci\"",
		"[registry.\"x.io\"]\noci = 1",
	} {
		_, err := ParseConfig([]byte(text))
		var invalid *InvalidConfigError
		assert.ErrorAs(t, err, &invalid, text)
	}

	for _, text := range []string{
		"[registry.\"x.io\".oci]\nprotocol = \"ftp\"",
		"[registry.\"x.io\".oci]\nauth = \"not base64!\"",
		"[registry.\"x.io\".oci]\nauth = \"bm9jb2xvbg==\"", // nocolon
		"[registry.\"x.io\".oci]\nauth = { username = \"me\" }",
		"[registry.\"x.io\".oci]\nauth = { username = \"me\", password = \"p\", token = \"t\" }",
	} {
		_, err := parse(t, text).registryConfig("x.io").oci()
		assert.Error(t, err, text)
	}
	_, err := parse(t, "[registry.\"x.io\"]\ndefault = \"local\"").registryConfig("x.io").localRoot()
	assert.Error(t, err)
}

func TestExplicitRegistriesMapOnlyThePackagesNamespace(t *testing.T) {
	base := parse(t, builtinConfig+`
		[registry."ghcr.io".oci]
		auth = { username = "u", password = "p" }
	`)
	for registry, want := range map[string]struct{ host, ociRegistry, prefix string }{
		"ghcr.io/acme":       {"ghcr.io", "ghcr.io", "acme/"},
		"ghcr.io/acme/":      {"ghcr.io", "ghcr.io", "acme/"},
		"localhost:5000/a/b": {"localhost:5000", "localhost:5000", "a/b/"},
		"wa.dev":             {"wa.dev", "", ""},
	} {
		config, err := explicitConfig(base, name(t, "doup:cargo"), registry)
		require.NoError(t, err, registry)
		mapping, ok := config.resolve(name(t, "doup:cargo"))
		require.True(t, ok, registry)
		assert.Equal(t, want.host, mapping.registry, registry)
		if want.ociRegistry == "" {
			assert.Nil(t, mapping.metadata, registry)
		} else {
			require.NotNil(t, mapping.metadata, registry)
			assert.Equal(t, ociProtocol, mapping.metadata.protocol(), registry)
			ociRegistry, prefix, err := mapping.metadata.oci()
			require.NoError(t, err)
			assert.Equal(t, want.ociRegistry, ociRegistry, registry)
			assert.Equal(t, want.prefix, prefix, registry)
		}
		_, ok = config.resolve(name(t, "other:cargo"))
		assert.False(t, ok, registry)
	}

	ghcr, err := explicitConfig(base, name(t, "doup:cargo"), "ghcr.io/acme")
	require.NoError(t, err)
	oci, err := ghcr.registryConfig("ghcr.io").oci()
	require.NoError(t, err)
	assert.Equal(t, "u", oci.username)

	for _, registry := range []string{"not a host", "", "ghcr.io/", "ghcr.io/Acme", "ghcr.io/a//b", "host:", "u@host"} {
		_, err := explicitConfig(base, name(t, "doup:cargo"), registry)
		assert.Error(t, err, registry)
	}
}

func TestRegistryMetadataIsReadInBothItsForms(t *testing.T) {
	current, err := parseMetadata(map[string]any{
		"preferredProtocol": "oci",
		"oci":               map[string]any{"registry": "ghcr.io", "namespacePrefix": "webassembly/"},
		"warg":              map[string]any{"url": "https://warg.example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, ociProtocol, current.protocol())
	registry, prefix, err := current.oci()
	require.NoError(t, err)
	assert.Equal(t, []string{"ghcr.io", "webassembly/"}, []string{registry, prefix})

	legacy, err := parseMetadata(map[string]any{"ociRegistry": "ghcr.io", "ociNamespacePrefix": "ba/"})
	require.NoError(t, err)
	assert.Equal(t, ociProtocol, legacy.protocol())
	registry, prefix, err = legacy.oci()
	require.NoError(t, err)
	assert.Equal(t, []string{"ghcr.io", "ba/"}, []string{registry, prefix})

	warg, err := parseMetadata(map[string]any{"warg": map[string]any{"url": "https://warg.example.com"}})
	require.NoError(t, err)
	assert.Equal(t, "warg", warg.protocol())

	_, err = parseMetadata(map[string]any{"oci": "ghcr.io"})
	assert.Error(t, err)
}
