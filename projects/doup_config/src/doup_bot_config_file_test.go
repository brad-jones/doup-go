package src

import (
	"strings"
	"testing"
)

func TestBotConfigFromJson(t *testing.T) {
	cfg, err := FromJson[DoupBotConfigFile](strings.NewReader(`{
		"auth": {"https": {"user": "u", "pass": "p"}, "ssh": {"key_path": "/k"}},
		"git_backend": "grit",
		"concurrency": {"repos": "3", "apply_updates": 1},
		"repo_env": ["GITHUB_TOKEN"],
		"secrets": {
			"github_token": {"value": "${env:GITHUB_TOKEN}", "hosts": ["api.github.com"]},
			"az": {"oidc": {"provider": "azure", "tenant_id": "t", "client_id": "c"}, "hosts": ["dev.azure.com"]}
		},
		"network": {"deny": ["169.254.169.254"]},
		"proxy": {"disabled": "false", "cache": {"max_size": 10}},
		"repos": [
			{"origin": "https://github.com/a/b.git", "auth": {"user": "u", "pass": "p"}},
			{"origin": "git@github.com:a/c.git", "auth": {"key_path": "/k"}}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.GitBackend != "grit" || *cfg.Concurrency.Repos != 3 || *cfg.Concurrency.ApplyUpdates != 1 {
		t.Errorf("unexpected scalars: %+v", cfg)
	}
	if cfg.RepoEnv.AllowAny || cfg.RepoEnv.Names[0] != "GITHUB_TOKEN" {
		t.Errorf("unexpected repo_env: %+v", cfg.RepoEnv)
	}
	if cfg.Secrets["az"].Oidc.Azure.TenantID != "t" || cfg.Secrets["github_token"].Hosts[0] != "api.github.com" {
		t.Errorf("unexpected secrets: %+v", cfg.Secrets)
	}
	if bool(*cfg.Proxy.Disabled) || !cfg.Proxy.Cache.Enabled || *cfg.Proxy.Cache.MaxSize != 10 {
		t.Errorf("unexpected proxy: %+v", cfg.Proxy)
	}
	if cfg.Repos[0].Auth.User != "u" || cfg.Repos[1].Auth.KeyPath != "/k" {
		t.Errorf("unexpected repos: %+v", cfg.Repos)
	}
}

func TestBotConfigFromJsonInvalid(t *testing.T) {
	_, err := FromJson[DoupBotConfigFile](strings.NewReader(`{"repos": []}`))
	if err == nil {
		t.Fatal("expected a validation error")
	}
}
