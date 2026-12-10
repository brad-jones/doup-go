package src

import (
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"

	doupproxy "github.com/brad-jones/doup-go/projects/doup_proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACDKd+K7eJM8z8sJsrpdUXVA8hBGUJp64dup4cIBPuct5gAAAIifO9uBnzvb
gQAAAAtzc2gtZWQyNTUxOQAAACDKd+K7eJM8z8sJsrpdUXVA8hBGUJp64dup4cIBPuct5g
AAAEA6+0Orvqxdr2p9QlEVw8/9gv6ZvCln+LCN5AniT8H4L8p34rt4kzzPywmyul1RdUDy
EEZQmnrh26nhwgE+5y3mAAAAAAECAwQF
-----END OPENSSH PRIVATE KEY-----
`

const testEncryptedKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAACmFlczI1Ni1jdHIAAAAGYmNyeXB0AAAAGAAAABBDpXpMKy
CdjRXpTI1eQiu3AAAAGAAAAAEAAAAzAAAAC3NzaC1lZDI1NTE5AAAAIHoVXI0VfEIfNnNd
ldB06YkKBCP507gNV+SOAG1N7sDBAAAAkPmfdNXYgE3sy3LHiexh3dWD6z+46Ha+56zQsP
MTgSCv2R3P2TKcAWM6xBz2F+DPl2LmJjPnQpjnWmsSdQide8PEFAWBzMwD+5eqbaAYc9CV
e2ib0aFVKiVUzE6DRDzus8KkMcXKYrMd1Rqveqfv0ViLubdeLr4ELJewvgpCOVvbKVNoCH
y5yYJ2PSeOZakF6g==
-----END OPENSSH PRIVATE KEY-----
`

// mustJSON marshals v, for building test configs.
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v, json.Deterministic(true))
	require.NoError(t, err)
	return data
}

func botWithRepo(t *testing.T, repo map[string]any) []byte {
	return mustJSON(t, map[string]any{"repos": []any{repo}})
}

func botFromJSON(t *testing.T, data []byte) *DoupBotConfigFile {
	t.Helper()
	config, err := FromJSON[DoupBotConfigFile](data)
	require.NoError(t, err)
	return config
}

// roundTrips checks config survives being written as JSON & YAML, then read back.
func roundTrips[T ConfigFile, PT ConfigFilePtr[T]](t *testing.T, config *T) {
	t.Helper()
	data, err := toJSON(config)
	require.NoError(t, err)
	fromJSON, err := FromJSON[T, PT](data)
	require.NoError(t, err, string(data))
	assert.Equal(t, config, fromJSON, string(data))

	data, err = toYAML(config)
	require.NoError(t, err)
	fromYAML, err := FromYAML[T, PT](data)
	require.NoError(t, err, string(data))
	assert.Equal(t, config, fromYAML, string(data))
}

func validBot(value any) bool {
	return validateSchema(botKind.schema, value) == nil
}

func jsonValue(t *testing.T, text string) any {
	t.Helper()
	value, err := parseJSON([]byte(text))
	require.NoError(t, err)
	return value
}

func TestBotNoAuthRoundTrips(t *testing.T) {
	config := botFromJSON(t, botWithRepo(t, map[string]any{"origin": "https://github.com/a/b.git"}))
	assert.Nil(t, config.Repos[0].Auth)
	roundTrips(t, config)
}

func TestBotHTTPSAuthRoundTrips(t *testing.T) {
	config := botFromJSON(t, botWithRepo(t, map[string]any{
		"origin": "https://github.com/a/b.git", "auth": map[string]any{"user": "u", "pass": "p"},
	}))
	assert.Equal(t, &DoupBotRepoAuth{HTTPS: &HTTPSAuth{User: "u", Pass: "p"}}, config.Repos[0].Auth)
	roundTrips(t, config)
}

func TestBotInlineSSHKeyRoundTrips(t *testing.T) {
	config := botFromJSON(t, botWithRepo(t, map[string]any{
		"origin": "git@github.com:a/b.git", "auth": map[string]any{"key": testKey},
	}))
	assert.Equal(t, &DoupBotRepoAuth{SSH: &SSHAuth{Key: testKey}}, config.Repos[0].Auth)
	roundTrips(t, config)
}

func TestBotEncryptedSSHKeyIsRejected(t *testing.T) {
	_, err := FromJSON[DoupBotConfigFile](botWithRepo(t, map[string]any{
		"origin": "git@github.com:a/b.git", "auth": map[string]any{"key": testEncryptedKey},
	}))
	var encrypted *EncryptedSSHKeyError
	require.ErrorAs(t, err, &encrypted)
	assert.Empty(t, encrypted.Path)
}

func TestBotParsesTheDocumentedYAML(t *testing.T) {
	indented := "        " + strings.ReplaceAll(strings.TrimSpace(testKey), "\n", "\n        ")
	config, err := FromYAML[DoupBotConfigFile]([]byte(`
$schema: ./path/to/bot.schema.json
repos:
  - origin: https://forge-provider.com/path/to/repo.git
  - origin: https://forge-provider.com/path/to/repo.git
    auth:
      user: foo
      pass: bar
  - origin: git@forge-provider.com:path/to/repo.git
    auth:
      key: |
` + indented + "\n"))
	require.NoError(t, err)
	require.Len(t, config.Repos, 3)
	assert.Equal(t, "./path/to/bot.schema.json", config.SchemaURI)
	assert.Nil(t, config.Repos[0].Auth)
	assert.Equal(t, &DoupBotRepoAuth{SSH: &SSHAuth{Key: testKey}}, config.Repos[2].Auth)
	roundTrips(t, config)
}

func TestBotGitBackendDefaultsToGitCLIAndRoundTrips(t *testing.T) {
	config := botFromJSON(t, botWithRepo(t, map[string]any{"origin": "https://github.com/a/b.git"}))
	assert.Equal(t, GitBackendGitCLI, config.GitBackend)
	data, err := config.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(data), "git_backend")

	config = botFromJSON(t, []byte(`{"git_backend": "grit", "repos": [{"origin": "https://github.com/a/b.git"}]}`))
	assert.Equal(t, GitBackendGrit, config.GitBackend)
	roundTrips(t, config)
}

func TestBotConcurrencyDefaultsAndRoundTrips(t *testing.T) {
	config := botFromJSON(t, botWithRepo(t, map[string]any{"origin": "https://github.com/a/b.git"}))
	assert.Equal(t, DefaultConcurrency(), config.Concurrency)
	data, err := config.ToJSON()
	require.NoError(t, err)
	assert.NotContains(t, string(data), "concurrency")

	config = botFromJSON(t, []byte(`{
		"concurrency": {"repos": 1, "apply_updates": 3, "git_operations": 2},
		"repos": [{"origin": "https://github.com/a/b.git"}]
	}`))
	assert.Equal(t, Concurrency{Repos: 1, PluginCalls: 8, ApplyUpdates: 3, GitOperations: 2}, config.Concurrency)
	roundTrips(t, config)
}

func botFromEnv(t *testing.T, kvs ...string) (*DoupBotConfigFile, error) {
	t.Helper()
	env := []string{"DOUP_BOT_REPOS__0__ORIGIN=https://github.com/a/b.git"}
	for i := 0; i+1 < len(kvs); i += 2 {
		env = append(env, kvs[i]+"="+kvs[i+1])
	}
	return FromEnv[DoupBotConfigFile](WithEnviron(env))
}

func TestBotConcurrencyCanBeSetFromTheEnv(t *testing.T) {
	config, err := botFromEnv(t, "DOUP_BOT_CONCURRENCY__PLUGIN_CALLS", "16")
	require.NoError(t, err)
	assert.Equal(t, 16, config.Concurrency.PluginCalls)
	assert.Equal(t, DefaultConcurrency().Repos, config.Concurrency.Repos)
}

func TestBotSchemaRejections(t *testing.T) {
	repo := `{"origin": "https://github.com/a/b.git"}`
	for _, value := range []string{`0`, `-1`, `1.5`, `"0"`, `"x"`, `" 1"`} {
		assert.False(t, validBot(jsonValue(t, `{"concurrency": {"repos": `+value+`}, "repos": [`+repo+`]}`)), value)
	}
	assert.False(t, validBot(jsonValue(t, `{"concurrency": {"threads": 2}, "repos": [`+repo+`]}`)))
	assert.False(t, validBot(jsonValue(t, `{"git_backend": "libgit2", "repos": [`+repo+`]}`)))
	assert.False(t, validBot(jsonValue(t, `{}`)), "a repo is required")
	assert.False(t, validBot(jsonValue(t, `{"repos": []}`)), "a repo is required")
	assert.True(t, validBot(jsonValue(t, `{"$schema": "./s.json", "repos": [`+repo+`]}`)))
	assert.False(t, validBot(jsonValue(t, `{"log": "x", "repos": [`+repo+`]}`)))
	assert.False(t, validBot(jsonValue(t, `{"repos": [{"origin": "https://github.com/a/b.git", "x": "y"}]}`)))
}

func TestBotSchemaRejectsMismatchedAuth(t *testing.T) {
	key := string(mustJSON(t, testKey))
	for _, repo := range []string{
		`{"origin": "git@github.com:a/b.git", "auth": {"user": "u", "pass": "p"}}`,
		`{"origin": "https://github.com/a/b.git", "auth": {"key": ` + key + `}}`,
		`{"origin": "https://github.com/a/b.git", "auth": {"key_path": "/k"}}`,
		`{"origin": "https://github.com/a/b.git", "auth": {"user": "u"}}`,
		`{"origin": "git@github.com:a/b.git", "auth": {"key": ` + key + `, "key_path": "/k"}}`,
		`{"origin": "git@github.com:a/b.git", "auth": {}}`,
		`{"origin": "git@github.com:a/b.git", "auth": {"key": "/k"}}`,
		`{"origin": "git@github.com:a/b.git", "auth": {"key_path": ""}}`,
	} {
		assert.False(t, validBot(jsonValue(t, `{"repos": [`+repo+`]}`)), repo)
	}
}

func TestBotSchemaKeyOnlyAcceptsOpenSSHKeyText(t *testing.T) {
	valid := func(key string) bool {
		return validBot(map[string]any{"repos": []any{map[string]any{
			"origin": "git@github.com:a/b.git", "auth": map[string]any{"key": key},
		}}})
	}
	assert.True(t, valid(testKey))
	assert.True(t, valid("${env:SSH_KEY}"))
	assert.False(t, valid("/home/me/.ssh/id_ed25519"))
	assert.False(t, valid("not a key"))
	assert.False(t, valid("-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----"))
}

func TestBotSchemaChecksTheKindOfEachSharedAuth(t *testing.T) {
	valid := func(auth string) bool {
		return validBot(jsonValue(t, `{"auth": `+auth+`, "repos": [{"origin": "https://github.com/a/b.git"}]}`))
	}
	assert.True(t, valid(`{}`))
	assert.True(t, valid(`{"https": {"user": "u", "pass": "p"}, "ssh": {"key_path": "/k"}}`))
	assert.True(t, valid(`{"ssh": {"key": "${env:SSH_KEY}"}}`))
	assert.False(t, valid(`{"https": {"key_path": "/k"}}`))
	assert.False(t, valid(`{"ssh": {"user": "u", "pass": "p"}}`))
	assert.False(t, valid(`{"user": "u", "pass": "p"}`))
}

func TestBotSecretsNetworkAndProxyLoad(t *testing.T) {
	config, err := botFromEnv(t,
		"DOUP_BOT_SECRETS__GITHUB_TOKEN__VALUE", "${env:TOKEN}",
		"DOUP_BOT_SECRETS__GITHUB_TOKEN__HOSTS__0", "api.github.com",
		"DOUP_BOT_SECRETS__JFROG__OIDC__PROVIDER", "jfrog",
		"DOUP_BOT_SECRETS__JFROG__OIDC__URL", "https://acme.jfrog.io",
		"DOUP_BOT_SECRETS__JFROG__OIDC__PROVIDER_NAME", "github",
		"DOUP_BOT_SECRETS__JFROG__HOSTS__0", "acme.jfrog.io",
		"DOUP_BOT_NETWORK__ALLOW__0", "*.github.com",
		"DOUP_BOT_NETWORK__DENY__0", "169.254.169.254",
		"DOUP_BOT_PROXY__CACHE", "false",
		"DOUP_BOT_PROXY__DISABLED", "true",
		"TOKEN", "ghp_x",
	)
	require.NoError(t, err)
	assert.Equal(t, "ghp_x", config.Secrets["github_token"].Source.Value)
	assert.Equal(t, []string{"api.github.com"}, config.Secrets["github_token"].Hosts)
	assert.Equal(t, doupproxy.OIDCProviderJfrog, config.Secrets["jfrog"].Source.OIDC.Provider())
	assert.Equal(t, BotNetwork{Allow: []string{"*.github.com"}, Deny: []string{"169.254.169.254"}}, config.Network)
	_, cacheOn := config.Proxy.Cache.Options()
	assert.False(t, cacheOn)
	assert.True(t, config.Proxy.Disabled)
	assert.NotContains(t, fmt.Sprintf("%v %+v %#v", config, config, config), "ghp_x")
	roundTrips(t, config)
}

func TestBotProxyCacheTakesBoolsAndLimits(t *testing.T) {
	parse := func(cache string) ProxyCache {
		t.Helper()
		return botFromJSON(t, []byte(`{"proxy": {"cache": `+cache+`}, "repos": [{"origin": "https://a/b.git"}]}`)).
			Proxy.Cache
	}
	_, on := parse(`false`).Options()
	assert.False(t, on)
	assert.True(t, parse(`true`).IsZero())
	limited, on := parse(`{"max_size": 2048}`).Options()
	assert.True(t, on)
	assert.Equal(t, doupproxy.CacheOptions{MaxSize: 2048, MaxEntrySize: doupproxy.DefaultCacheOptions().MaxEntrySize},
		limited)
	assert.False(
		t,
		validBot(jsonValue(t, `{"proxy": {"cache": {"max_size": 0}}, "repos": [{"origin": "https://a/b.git"}]}`)),
	)

	data, err := json.Marshal(ProxyConfig{Disabled: true, Cache: ProxyCache{MaxSize: 2048}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"disabled": true, "cache": {"max_size": 2048, "max_entry_size": 104857600}}`, string(data))
	data, err = json.Marshal(struct {
		Proxy ProxyConfig `json:"proxy,omitzero"`
	}{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(data))
}

func TestBotInvalidNetworkRulesAndSecretNamesAreRejected(t *testing.T) {
	for _, network := range []string{`{"allow": ["not a host"]}`, `{"deny": ["not a host"]}`} {
		_, err := FromJSON[DoupBotConfigFile](
			[]byte(`{"network": ` + network + `, "repos": [{"origin": "https://a/b.git"}]}`),
		)
		var invalid *InvalidNetworkRuleError
		require.ErrorAs(t, err, &invalid, network)
		assert.Regexp(t, `^/network/(allow|deny)/0$`, invalid.Pointer)
	}

	for _, name := range []string{"GitHub", "1x", "a-b"} {
		_, err := FromJSON[DoupBotConfigFile](mustJSON(t, map[string]any{
			"secrets": map[string]any{name: map[string]any{"value": "x", "hosts": []any{"a.com"}}},
			"repos":   []any{map[string]any{"origin": "https://a/b.git"}},
		}))
		var schemaErr *SchemaError
		assert.ErrorAs(t, err, &schemaErr, name)
	}
	_, err := FromJSON[DoupBotConfigFile](
		[]byte(`{"secrets": {"a": {"value": "x", "hosts": []}}, "repos": [{"origin": "https://a/b.git"}]}`))
	var schemaErr *SchemaError
	assert.ErrorAs(t, err, &schemaErr)
}

func TestBotSharedAuthIsUsedByReposWithoutTheirOwnOnceResolved(t *testing.T) {
	data := []byte(`{
		"auth": {"https": {"user": "x-access-token", "pass": "${env:TOKEN}"}, "ssh": {"key": "${env:KEY}"}},
		"repos": [
			{"origin": "https://github.com/a/b.git"},
			{"origin": "https://github.com/c/d.git", "auth": {"user": "own", "pass": "p"}},
			{"origin": "git@github.com:e/f.git"}
		]
	}`)
	literal := botFromJSON(t, data)
	assert.Nil(t, literal.Repos[0].Auth, "the literal view is left as written")
	assert.Equal(t, "${env:TOKEN}", literal.Auth.HTTPS.Pass)

	value, err := parseJSON(data)
	require.NoError(t, err)
	resolvedConfig, err := resolved[DoupBotConfigFile](
		value,
		"",
		vars{lookup: environ{"TOKEN=abc", "KEY=" + testKey}.lookup},
	)
	require.NoError(t, err)
	assert.Equal(
		t,
		&DoupBotRepoAuth{HTTPS: &HTTPSAuth{User: "x-access-token", Pass: "abc"}},
		resolvedConfig.Repos[0].Auth,
	)
	assert.Equal(t, &DoupBotRepoAuth{HTTPS: &HTTPSAuth{User: "own", Pass: "p"}}, resolvedConfig.Repos[1].Auth)
	assert.Equal(t, &DoupBotRepoAuth{SSH: &SSHAuth{Key: testKey}}, resolvedConfig.Repos[2].Auth)
}

func TestBotSharedAuthOfTheWrongKindIsNotUsed(t *testing.T) {
	auth := &DoupBotAuth{HTTPS: &HTTPSAuth{User: "u", Pass: "p"}}
	assert.Equal(t, &DoupBotRepoAuth{HTTPS: &HTTPSAuth{User: "u", Pass: "p"}}, auth.ForOrigin("http://example.com/a.git"))
	assert.Nil(t, auth.ForOrigin("ssh://git@example.com/a.git"))
	assert.Nil(t, auth.ForOrigin("git@example.com:a.git"))
	assert.Nil(t, (*DoupBotAuth)(nil).ForOrigin("https://example.com/a.git"))
}

func TestBotEnvCanSupplyTheSharedAuth(t *testing.T) {
	config, err := botFromEnv(t,
		"DOUP_BOT_AUTH__HTTPS__USER", "x-access-token", "DOUP_BOT_AUTH__HTTPS__PASS", "${env:TOKEN}", "TOKEN", "abc")
	require.NoError(t, err)
	assert.Equal(t, &DoupBotRepoAuth{HTTPS: &HTTPSAuth{User: "x-access-token", Pass: "abc"}}, config.Repos[0].Auth)
}

func TestBotSSHKeysReferencingEnvVarsAreOnlyCheckedOnceResolved(t *testing.T) {
	data := botWithRepo(
		t,
		map[string]any{"origin": "git@github.com:a/b.git", "auth": map[string]any{"key": "${env:SSH_KEY}"}},
	)
	_, err := FromJSON[DoupBotConfigFile](data)
	require.NoError(t, err)

	value, err := parseJSON(data)
	require.NoError(t, err)
	config, err := resolved[DoupBotConfigFile](cloneValue(value), "", vars{lookup: environ{"SSH_KEY=" + testKey}.lookup})
	require.NoError(t, err)
	assert.Equal(t, &DoupBotRepoAuth{SSH: &SSHAuth{Key: testKey}}, config.Repos[0].Auth)

	_, err = resolved[DoupBotConfigFile](value, "", vars{lookup: environ{"SSH_KEY=" + testEncryptedKey}.lookup})
	var encrypted *EncryptedSSHKeyError
	assert.ErrorAs(t, err, &encrypted)
}

func TestBotSchemaErrorsNeverIncludeAResolvedSecret(t *testing.T) {
	_, err := botFromEnv(t,
		"DOUP_BOT_REPOS__0__ORIGIN", "git@github.com:a/b.git",
		"DOUP_BOT_REPOS__0__AUTH__KEY", "${env:SSH_KEY}",
		"SSH_KEY", "-----BEGIN RSA PRIVATE KEY-----\nsecret",
	)
	var schemaErr *SchemaError
	require.ErrorAs(t, err, &schemaErr)
	assert.Equal(t, "/repos/0/auth", schemaErr.Pointer)
	assert.NotContains(t, fmt.Sprintf("%v %+v %#v", err, err, schemaErr), "secret")
}

func TestBotRepoEnvAllowsNoVarsByDefaultAndRoundTrips(t *testing.T) {
	parse := func(repoEnv string) RepoEnv {
		t.Helper()
		data := `{"repos": [{"origin": "https://github.com/a/b.git"}]}`
		if repoEnv != "" {
			data = `{"repo_env": ` + repoEnv + `, "repos": [{"origin": "https://github.com/a/b.git"}]}`
		}
		config := botFromJSON(t, []byte(data))
		roundTrips(t, config)
		return config.RepoEnv
	}
	none := parse("")
	assert.True(t, none.IsZero())
	assert.False(t, none.Allows("GITHUB_TOKEN"))
	some := parse(`["OTHER", "GITHUB_TOKEN"]`)
	assert.True(t, some.Allows("GITHUB_TOKEN"))
	assert.False(t, some.Allows("NOPE"))
	assert.Equal(t, []string{"GITHUB_TOKEN", "OTHER"}, some.Names)
	anyVar := parse(`"allow_any"`)
	assert.True(t, anyVar.AllowAny && anyVar.Allows("NOPE"))
}

func TestBotEnvCanSetRepoEnv(t *testing.T) {
	config, err := botFromEnv(t, "DOUP_BOT_REPO_ENV", "allow_any")
	require.NoError(t, err)
	assert.True(t, config.RepoEnv.AllowAny)
	config, err = botFromEnv(t, "DOUP_BOT_REPO_ENV__0", "GITHUB_TOKEN")
	require.NoError(t, err)
	assert.True(t, config.RepoEnv.Allows("GITHUB_TOKEN"))
}

func TestBotSchemaRejectsInvalidRepoEnv(t *testing.T) {
	for _, repoEnv := range []string{`"allow_all"`, `["NOT-A-NAME"]`, `["${env:X}"]`, `["A", "A"]`, `true`} {
		assert.False(t, validBot(jsonValue(t,
			`{"repo_env": `+repoEnv+`, "repos": [{"origin": "https://github.com/a/b.git"}]}`)), repoEnv)
	}
}

func TestBotInvalidAndUnknownEnvOverridesAreRejected(t *testing.T) {
	for _, kv := range [][2]string{
		{"DOUP_BOT_REPOS__0__AUTH__KEY", "/k"},
		{"DOUP_BOT_LOG", "x"},
		{"DOUP_BOT_REPOS__0__ORIGN", "x"},
		{"DOUP_BOT_REPOS_0_ORIGIN", "x"},
	} {
		_, err := botFromEnv(t, kv[0], kv[1])
		var schemaErr *SchemaError
		assert.ErrorAs(t, err, &schemaErr, kv[0])
	}
}
