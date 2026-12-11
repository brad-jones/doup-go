package src

import (
	"encoding/json"

	"github.com/brad-jones/doup-go/projects/doup_plugins/ecosystems/componentize_go_example/gen/imports/doup_go_plugin_types"
)

// Config is the plugin's config: the repo config's `with`, a JSON object shared by every plugin, so keys the plugin
// doesn't know are ignored rather than rejected.
type Config struct {
	// MockDeps replaces the dependencies discover-deps returns, name to version.
	MockDeps map[string]string `json:"componentize_go_example_mock_deps"`
}

// ParseConfig parses & validates the config configure is called with.
func ParseConfig(raw string) (Config, error) {
	var config Config
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return Config{}, NewError(
			doup_go_plugin_types.ErrorKind_InvalidConfig,
			"the config is not a valid JSON object",
			err,
		)
	}
	for name, version := range config.MockDeps {
		if name == "" || version == "" {
			return Config{}, NewError(
				doup_go_plugin_types.ErrorKind_InvalidConfig,
				"componentize_go_example_mock_deps must map non empty names to non empty versions",
				nil,
			)
		}
	}
	return config, nil
}
