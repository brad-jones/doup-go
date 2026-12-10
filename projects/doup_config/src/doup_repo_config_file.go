package src

import (
	"bytes"
	_ "embed"
	"encoding/json/v2"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed schemas/repo.schema.json
var repoSchemaBytes []byte
var repoSchema *jsonschema.Schema

func init() {
	repoSchema = loadSchema("repo.schema.json", repoSchemaBytes)
}

// DoupRepoConfigFile is the configuration found at the root of a git repo that is to be updated by doup.
type DoupRepoConfigFile struct {
	Schema     string         `json:"$schema,omitzero"`
	With       map[string]any `json:"with,omitzero"`
	Platform   RepoPlugin     `json:"platform"`
	Ecosystems []RepoPlugin   `json:"ecosystems"`
}

func (DoupRepoConfigFile) schema() *jsonschema.Schema {
	return repoSchema
}

// RepoPlugin is a plugin to run, with optional plugin specific configuration.
type RepoPlugin struct {
	Use      string         `json:"use"`
	Registry string         `json:"registry,omitzero"`
	With     map[string]any `json:"with,omitzero"`
	Network  *PluginNetwork `json:"network,omitzero"`
}

// PluginNetwork is where a plugin may reach on the network, given as a boolean or as an object of rules.
type PluginNetwork struct {
	Enabled bool
	Allow   []string
	Deny    []string
	Cache   *Boolean
}

type pluginNetworkRules struct {
	Allow []string `json:"allow,omitzero"`
	Deny  []string `json:"deny,omitzero"`
	Cache *Boolean `json:"cache,omitzero"`
}

func (n *PluginNetwork) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var rules pluginNetworkRules
		if err := json.Unmarshal(data, &rules); err != nil {
			return err
		}
		*n = PluginNetwork{Enabled: true, Allow: rules.Allow, Deny: rules.Deny, Cache: rules.Cache}
		return nil
	}
	var enabled Boolean
	if err := json.Unmarshal(data, &enabled); err != nil {
		return err
	}
	*n = PluginNetwork{Enabled: bool(enabled)}
	return nil
}

func (n PluginNetwork) MarshalJSON() ([]byte, error) {
	if n.Allow == nil && n.Deny == nil && n.Cache == nil {
		return json.Marshal(n.Enabled)
	}
	return json.Marshal(pluginNetworkRules{Allow: n.Allow, Deny: n.Deny, Cache: n.Cache})
}
