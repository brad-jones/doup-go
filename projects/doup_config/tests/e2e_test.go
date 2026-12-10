package tests

import (
	"testing"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEndToEnd walks through how doup uses this module in bot mode: load the bot config, then for each of its repos,
// load the repo's config with that repo's env scope & the env vars the bot allows, & resolve every plugin to run.
func TestEndToEnd(t *testing.T) {
	botDir := t.TempDir()
	write(t, botDir, "doupbot.yaml", `
repo_env: [GITHUB_API_URL]
auth:
  https: { user: x-access-token, pass: "${env:GITHUB_TOKEN}" }
secrets:
  github_token:
    value: ${env:GITHUB_TOKEN}
    hosts: [api.github.com]
network:
  deny: [169.254.169.254]
repos:
  - origin: https://github.com/acme/one.git
  - origin: https://github.com/acme/two.git
`)
	environ := env(
		"GITHUB_TOKEN", "ghp_real",
		"GITHUB_API_URL", "https://api.github.com",
		"DOUP_BOT_CONCURRENCY__REPOS", "2",
		"DOUP_REPO_1_ECOSYSTEMS__0__NETWORK", "false",
	)

	loadedBot, err := doupconfig.Load[bot](doupconfig.WithStartDir(botDir), doupconfig.WithEnviron(environ))
	require.NoError(t, err)
	botConfig := loadedBot.Merged
	assert.Equal(t, 2, botConfig.Concurrency.Repos)
	resolveContext := doupconfig.NewResolveContext(botConfig)

	// Each repo is a clone with the same doup config, nested in a dir that has one of its own that must be ignored.
	parent := t.TempDir()
	write(t, parent, "doup.yaml", "platform: { use: doup:nope }\necosystems: [{ use: doup:nope }]\n")
	for index, botRepo := range botConfig.Repos {
		assert.Equal(t, &doupconfig.HTTPSAuth{User: "x-access-token", Pass: "ghp_real"}, botRepo.Auth.HTTPS)

		clone := mkdir(t, parent, "clone"+string(rune('0'+index)))
		mkdir(t, clone, ".git")
		write(t, clone, "doup.yaml", `
with:
  github_token: ${secret:github_token}
  api_url: ${env:GITHUB_API_URL}
  home: ${env:HOME:-none}
platform:
  use: doup:platform-plugin-github@^1
ecosystems:
  - use: ./plugins/doup_ecosystem_plugin_cargo.wasm
    network: { allow: [crates.io, "*.crates.io"] }
`)
		sub := mkdir(t, clone, "nested/dir")
		loaded, err := doupconfig.Load[repo](
			doupconfig.WithStartDir(sub),
			doupconfig.WithEnvScope(doupconfig.RepoEnvPrefix(index)),
			doupconfig.WithEnvAllow(botConfig.RepoEnv.Allows),
			doupconfig.WithEnviron(append(environ, "HOME=/root")),
		)
		require.NoError(t, err)
		repoConfig := loaded.Merged

		platform, err := doupconfig.ResolvePlugin(repoConfig.Platform, resolveContext)
		require.NoError(t, err)
		assert.Equal(t, "github", repoConfig.Platform.Name())
		placeholder := platform.Plugin.With["github_token"]
		assert.Regexp(t, `^doup_[0-9a-f]{40}$`, placeholder)
		assert.Equal(t, "https://api.github.com", platform.Plugin.With["api_url"])
		assert.Equal(t, "none", platform.Plugin.With["home"], "HOME is not allowed, so its default is used")
		require.Len(t, platform.Secrets, 1)
		assert.Equal(t, placeholder, platform.Secrets[0].Placeholder)
		assert.Equal(t, "ghp_real", platform.Secrets[0].Source.Value)
		assert.Equal(t, doupconfig.NetworkProxied, platform.Network.Mode)

		cargo := repoConfig.Ecosystems[0]
		assert.Equal(t, "cargo", cargo.Name())
		ref, err := cargo.Reference()
		require.NoError(t, err)
		assert.Equal(t, "./plugins/doup_ecosystem_plugin_cargo.wasm", ref.ModulePath)

		resolvedCargo, err := doupconfig.ResolvePlugin(cargo, resolveContext)
		if index == 1 {
			// The repo scoped env turned the network off, yet the shared `with` references a secret.
			var needsNetwork *doupconfig.SecretsNeedNetworkError
			assert.ErrorAs(t, err, &needsNetwork)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, &doupconfig.ResolvedNetwork{
			Allow: []string{"crates.io", "*.crates.io"}, Deny: []string{"169.254.169.254"}, Cache: true,
		}, resolvedCargo.Network.Proxy)

		// The file never holds anything resolved.
		data, err := loaded.File.ToYAML()
		require.NoError(t, err)
		assert.NotContains(t, string(data), "ghp_real")
		assert.Contains(t, string(data), "${secret:github_token}")
	}
}
