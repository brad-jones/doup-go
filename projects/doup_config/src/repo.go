package src

import (
	_ "embed"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
)

//go:embed schemas/repo.schema.json
var repoSchema []byte

// RepoEnvPrefixBase is the env prefix of the repo config, see RepoEnvPrefix.
const RepoEnvPrefixBase = "DOUP_REPO"

var repoKind = &fileKind{
	names:         []string{"doup.json", "doup.yaml", "doup.yml"},
	envPrefix:     RepoEnvPrefixBase,
	stopAtGitRoot: true,
	secretRefs:    true,
	schema:        compileSchema("repo.schema.json", repoSchema),
}

// DoupRepoConfigFile is the configuration found at the root of a git repo that is to be updated by doup.
type DoupRepoConfigFile struct {
	// SchemaURI is `$schema`, kept so it round trips.
	SchemaURI string `json:"$schema,omitzero"`

	// With is an untyped property bag shared by every plugin. In ViewResolved it has been merged into the With of the
	// platform & every ecosystem, whose own keys win. eg: a `github_token` needed by several plugins can be given once
	// here. Plugins ignore keys they don't know.
	With map[string]any `json:"with,omitzero"`

	// Platform is the platform doup submits pull requests to, eg: github, gitlab.
	Platform DoupRepoPlugin `json:"platform"`

	// Ecosystems are the ecosystems of dependencies doup keeps up to date, eg: npm, go modules. At least one.
	Ecosystems []DoupRepoPlugin `json:"ecosystems"`

	source string
}

func (*DoupRepoConfigFile) kind() *fileKind { return repoKind }

// Source is the path the config was loaded from, empty if it wasn't loaded from a file.
func (c *DoupRepoConfigFile) Source() string { return c.source }

func (c *DoupRepoConfigFile) setSource(path string) { c.source = path }

// Save writes the config back to the file it was loaded from, see the README. Fails with ErrNoSource if it wasn't
// loaded from a file.
func (c *DoupRepoConfigFile) Save() error { return save(c, c.source) }

// ToFile writes the config to path, as JSON or YAML depending on its extension.
func (c *DoupRepoConfigFile) ToFile(path string) error { return toFile(c, path) }

// ToJSON serializes the config as JSON.
func (c *DoupRepoConfigFile) ToJSON() ([]byte, error) { return toJSON(c) }

// ToYAML serializes the config as YAML.
func (c *DoupRepoConfigFile) ToYAML() ([]byte, error) { return toYAML(c) }

// LockPath is where this config's lock file lives: next to the config file. Empty when the config was not loaded
// from a file.
func (c *DoupRepoConfigFile) LockPath() string {
	if c.source == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(c.source), LockFileName)
}

// Plugins returns the platform followed by every ecosystem, in config order.
func (c *DoupRepoConfigFile) Plugins() []*DoupRepoPlugin {
	plugins := make([]*DoupRepoPlugin, 0, len(c.Ecosystems)+1)
	plugins = append(plugins, &c.Platform)
	for i := range c.Ecosystems {
		plugins = append(plugins, &c.Ecosystems[i])
	}
	return plugins
}

// pointers returns the JSON pointer of every plugin, matching Plugins.
func (c *DoupRepoConfigFile) pointers() []string {
	pointers := []string{"/platform"}
	for i := range c.Ecosystems {
		pointers = append(pointers, "/ecosystems/"+strconv.Itoa(i))
	}
	return pointers
}

// hydrate checks every `${secret:...}` reference is well formed & every network rule is valid.
func (c *DoupRepoConfigFile) hydrate(_ string, view View) error {
	if err := checkSecretRefs(c.With, "/with"); err != nil {
		return err
	}
	pointers := c.pointers()
	for i, plugin := range c.Plugins() {
		if err := checkSecretRefs(plugin.With, pointers[i]+"/with"); err != nil {
			return err
		}
		if plugin.Network != nil && !plugin.Network.Disabled {
			if err := checkRules(plugin.Network.Allow, pointers[i]+"/network/allow", view); err != nil {
				return err
			}
			if err := checkRules(plugin.Network.Deny, pointers[i]+"/network/deny", view); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyDefaults merges the top-level With into every plugin's With, shallowly: a plugin's own key replaces the shared
// one whole, even when both are objects.
func (c *DoupRepoConfigFile) applyDefaults() {
	if len(c.With) == 0 {
		return
	}
	for _, plugin := range c.Plugins() {
		with, _ := cloneValue(c.With).(map[string]any)
		for key, value := range plugin.With {
			with[key] = value
		}
		plugin.With = with
	}
}

// RepoEnvPrefix is the env prefix scoping overrides to the bot's repo at index, eg: `DOUP_REPO_0`, see WithEnvScope.
func RepoEnvPrefix(index int) string {
	return RepoEnvPrefixBase + "_" + strconv.Itoa(index)
}

// DoupRepoPlugin is a plugin doup runs against a repo.
type DoupRepoPlugin struct {
	// Use is either a wkg package reference (`namespace:package@version`) or a path to a wasm module (eg:
	// `./plugin.wasm`), see Reference.
	Use string `json:"use"`

	// Registry is where a package is downloaded from, overriding the registry its namespace maps to. Either
	// `host/prefix` (an OCI registry, eg: `ghcr.io/brad-jones` → `ghcr.io/brad-jones/<ns>/<pkg>`) or a bare `host` (a
	// wasm-pkg registry, its metadata is discovered). Only valid with package references.
	Registry string `json:"registry,omitzero"`

	// With is an untyped property bag, passed to the plugin as JSON, which validates it itself. Its strings may
	// reference the bot config's secrets as `${secret:NAME}`, which the plugin only ever sees as a placeholder, see
	// ResolvePlugin.
	With map[string]any `json:"with,omitzero"`

	// Network is where the plugin may reach on the network, nil being the default: every public destination.
	Network *PluginNetwork `json:"network,omitzero"`
}

// PluginRef is what DoupRepoPlugin.Use refers to: exactly one of ModulePath or Package is set.
type PluginRef struct {
	// ModulePath is a path to a wasm module, relative paths are resolved by the plugin host.
	ModulePath string

	// Package is a package to download from a registry.
	Package *PackageSpec
}

// PackageSpec is a package reference parsed from `namespace:package[@requirement]`, with the plugin's registry.
type PackageSpec struct {
	// Name is the package without its version, eg: `doup:ecosystem-plugin-cargo`.
	Name string

	// Requirement is the versions that may be used, with Masterminds/semver semantics: `@1.2.3` means exactly 1.2.3,
	// `@^1.2.3` any compatible version & no version any version (`*`).
	Requirement *semver.Constraints

	// Registry is the plugin's Registry, see DoupRepoPlugin.
	Registry string
}

func (s PackageSpec) String() string {
	text := s.Name + "@" + s.Requirement.String()
	if s.Registry != "" {
		text += " (from " + s.Registry + ")"
	}
	return text
}

// Reference parses Use: anything ending in `.wasm` is a module path, anything else a package reference. Fails with
// an InvalidVersionRequirementError if a package's version is not a valid requirement.
func (p *DoupRepoPlugin) Reference() (PluginRef, error) {
	if strings.HasSuffix(p.Use, ".wasm") {
		return PluginRef{ModulePath: p.Use}, nil
	}
	name, requirement, versioned := strings.Cut(p.Use, "@")
	if !versioned {
		requirement = "*"
	}
	constraints, err := semver.NewConstraint(requirement)
	if err != nil {
		return PluginRef{}, &InvalidVersionRequirementError{Plugin: p.Use, Err: err}
	}
	return PluginRef{Package: &PackageSpec{Name: name, Requirement: constraints, Registry: p.Registry}}, nil
}

// officialPluginPrefixes are shared by the (normalised) names of the official ecosystem & platform plugins.
var officialPluginPrefixes = []string{"doup-ecosystem-plugin-", "doup-platform-plugin-"}

// Name is a short, version independent name for the plugin, derived from Use:
//
//   - A wasm module path gives its file name minus the extension, eg: `./a/b.wasm` → `b`.
//   - A wkg package reference drops the version, eg: `namespace:package@1.2.3` → `namespace:package`.
//
// Either way `_` and `:` become `-`, so a local build of a plugin (`doup_ecosystem_plugin_cargo.wasm`) and its
// published package (`doup:ecosystem-plugin-cargo`) share a name. Official plugins then lose their
// `doup-ecosystem-plugin-` or `doup-platform-plugin-` prefix, leaving just the ecosystem or platform, eg: `cargo`.
// Third party plugins keep their full name.
func (p *DoupRepoPlugin) Name() string {
	raw, isPath := strings.CutSuffix(p.Use, ".wasm")
	if isPath {
		// Split on both separators so Windows style paths work regardless of the host OS.
		raw = raw[strings.LastIndexAny(raw, `/\`)+1:]
	} else {
		raw, _, _ = strings.Cut(raw, "@")
	}
	name := strings.NewReplacer("_", "-", ":", "-").Replace(raw)
	for _, prefix := range officialPluginPrefixes {
		if short, ok := strings.CutPrefix(name, prefix); ok && short != "" {
			return short
		}
	}
	return name
}
