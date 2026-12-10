package src

import (
	"strings"
	"testing"
)

func TestRepoConfigFromJson(t *testing.T) {
	cfg, err := FromJson[DoupRepoConfigFile](strings.NewReader(`{
		"with": {"github_token": "${secret:github_token}"},
		"platform": {"use": "brad-jones:github@1.0.0", "registry": "ghcr.io/brad-jones", "network": false},
		"ecosystems": [
			{"use": "./npm.wasm", "with": {"a": 1}, "network": {"allow": ["example.com"], "cache": "false"}},
			{"use": "brad-jones:gomod"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.With["github_token"] != "${secret:github_token}" {
		t.Errorf("unexpected with: %+v", cfg.With)
	}
	if cfg.Platform.Use != "brad-jones:github@1.0.0" || cfg.Platform.Network.Enabled {
		t.Errorf("unexpected platform: %+v", cfg.Platform)
	}
	npm := cfg.Ecosystems[0]
	if !npm.Network.Enabled || npm.Network.Allow[0] != "example.com" || bool(*npm.Network.Cache) {
		t.Errorf("unexpected network: %+v", npm.Network)
	}
	if len(cfg.Ecosystems) != 2 || cfg.Ecosystems[1].Network != nil {
		t.Errorf("unexpected ecosystems: %+v", cfg.Ecosystems)
	}
}

func TestRepoConfigFromJsonInvalid(t *testing.T) {
	_, err := FromJson[DoupRepoConfigFile](strings.NewReader(`{
		"platform": {"use": "./p.wasm", "registry": "ghcr.io"},
		"ecosystems": [{"use": "./npm.wasm"}]
	}`))
	if err == nil {
		t.Fatal("expected a validation error")
	}
}
