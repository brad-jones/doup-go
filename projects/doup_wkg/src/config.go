package src

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// ConfigFileEnv names a wkg config file that's merged over every other, the same env var `wkg` itself reads.
const ConfigFileEnv = "WKG_CONFIG_FILE"

// builtinConfig is where doup's own plugins are published, the same mapping as `wasm-pkg.toml` at the root of the doup
// repo. Built in so that `doup:*` packages work without any wkg config.
const builtinConfig = `
[namespace_registries]
doup = { registry = "doup-go", metadata = { preferredProtocol = "oci", "oci" = { registry = "ghcr.io", namespacePrefix = "brad-jones/" } } }
`

// fallbackNamespaceRegistries are wasm-pkg's own defaults, used when nothing else maps a namespace.
var fallbackNamespaceRegistries = map[string]string{"wasi": "wasi.dev", "ba": "bytecodealliance.org"}

const (
	ociProtocol   = "oci"
	localProtocol = "local"
)

// Config is a wkg config (see https://github.com/bytecodealliance/wasm-pkg-tools), deciding which registry a package
// comes from & how that registry is reached. Its zero value is an empty config, without even wasm-pkg's defaults. A
// Config must not be changed once a Client uses it.
//
//	default_registry = "ghcr.io" # for every namespace without a mapping of its own
//
//	[namespace_registries]
//	acme = "acme.dev" # metadata fetched from https://acme.dev/.well-known/wasm-pkg/registry.json
//	mine = { registry = "mine", metadata = { oci = { registry = "ghcr.io", namespacePrefix = "me/" } } }
//
//	[package_registry_overrides]
//	"acme:special" = "special.acme.dev" # takes the same values as namespace_registries
//
//	[registry."ghcr.io".oci]
//	auth = { username = "me", password = "ghp_..." } # or a base64 "user:pass" string
//	protocol = "http" # for a registry without TLS, https by default
//
//	[registry."local.test"]
//	default = "local"
//	[registry."local.test".local]
//	root = "/path/to/registry" # packages at <root>/<namespace>/<name>/<version>.wasm
type Config struct {
	defaultRegistry             string
	namespaceRegistries         map[string]registryMapping
	packageRegistryOverrides    map[string]registryMapping
	fallbackNamespaceRegistries map[string]string
	registries                  map[string]registryConfig
}

// registryMapping is where a namespace's (or package's) packages come from.
type registryMapping struct {
	// registry is the registry's name, eg: `wasi.dev` or `doup-go`. Its registryConfig is found by this name.
	registry string
	// metadata is how the registry is reached, nil when it's fetched from the registry.
	metadata *registryMetadata
}

// registryMetadata is how a registry says it's reached, either in a mapping or its
// `/.well-known/wasm-pkg/registry.json`, eg: `{"preferredProtocol": "oci", "oci": {"registry": "ghcr.io"}}`.
type registryMetadata struct {
	preferredProtocol string
	// protocols holds each protocol's config, eg: `oci`.
	protocols map[string]map[string]any
	// ociRegistry & ociNamespacePrefix are the legacy aliases of the `oci` protocol's config.
	ociRegistry        string
	ociNamespacePrefix string
}

// registryConfig holds the settings of one registry, `[registry."<name>"]`.
type registryConfig struct {
	// defaultBackend is `default` (or `type`), eg: `oci` or `local`.
	defaultBackend string
	// backends holds each backend's settings, eg: `[registry."<name>".oci]`.
	backends map[string]map[string]any
}

// ociConfig is a registry's `oci` backend settings.
type ociConfig struct {
	username  string
	password  string
	hasAuth   bool
	plainHTTP bool
}

// DefaultConfig is the config used when Options.Config is nil. Each of these is merged over the last:
//
//   - wasm-pkg's defaults: `wasi` → `wasi.dev`, `ba` → `bytecodealliance.org`.
//   - doup's own: `doup` → `ghcr.io/brad-jones/doup/<name>`, so its official plugins need no config.
//   - The user's global wkg config, `<the OS's config dir>/wasm-pkg/config.toml`, if it exists.
//   - The file named by ConfigFileEnv, which must exist.
func DefaultConfig() (*Config, error) {
	config := &Config{fallbackNamespaceRegistries: maps.Clone(fallbackNamespaceRegistries)}
	builtin, err := ParseConfig([]byte(builtinConfig))
	if err != nil {
		return nil, err
	}
	config.Merge(builtin)
	if path, err := globalConfigPath(); err == nil {
		global, err := LoadConfigFile(path)
		switch {
		case err == nil:
			config.Merge(global)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}
	if path := os.Getenv(ConfigFileEnv); path != "" {
		file, err := LoadConfigFile(path)
		if err != nil {
			return nil, err
		}
		config.Merge(file)
	}
	return config, nil
}

// globalConfigPath is wkg's global config file: `$XDG_CONFIG_HOME/wasm-pkg/config.toml`, else
// `~/.config/wasm-pkg/config.toml`, even on macOS, & `%APPDATA%\wasm-pkg\config.toml` on Windows.
func globalConfigPath() (string, error) {
	var dir string
	switch {
	case runtime.GOOS == "windows":
		appData, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = appData
	case filepath.IsAbs(os.Getenv("XDG_CONFIG_HOME")):
		dir = os.Getenv("XDG_CONFIG_HOME")
	default:
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "wasm-pkg", "config.toml"), nil
}

// LoadConfigFile reads the wkg config file at path, see ParseConfig. Fails with an InvalidConfigError, wrapping
// fs.ErrNotExist when it doesn't exist.
func LoadConfigFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &InvalidConfigError{Path: path, Err: err}
	}
	config, err := parseConfig(data)
	if err != nil {
		return nil, &InvalidConfigError{Path: path, Err: err}
	}
	return config, nil
}

// ParseConfig parses a wkg config (TOML), failing with an InvalidConfigError. It has only what's in data, none of
// DefaultConfig's sources.
func ParseConfig(data []byte) (*Config, error) {
	config, err := parseConfig(data)
	if err != nil {
		return nil, &InvalidConfigError{Err: err}
	}
	return config, nil
}

type tomlConfig struct {
	DefaultRegistry          *string                   `toml:"default_registry"`
	NamespaceRegistries      map[string]any            `toml:"namespace_registries"`
	PackageRegistryOverrides map[string]any            `toml:"package_registry_overrides"`
	Registry                 map[string]map[string]any `toml:"registry"`
}

func parseConfig(data []byte) (*Config, error) {
	var parsed tomlConfig
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed); err != nil {
		var decodeErr *toml.DecodeError
		if errors.As(err, &decodeErr) {
			row, column := decodeErr.Position()
			return nil, fmt.Errorf("line %d, column %d: %w", row, column, err)
		}
		var strictErr *toml.StrictMissingError
		if errors.As(err, &strictErr) {
			return nil, errors.New(strings.TrimSpace(strictErr.String()))
		}
		return nil, err
	}

	config := &Config{}
	if parsed.DefaultRegistry != nil {
		if err := validateRegistry(*parsed.DefaultRegistry); err != nil {
			return nil, fmt.Errorf("default_registry: %w", err)
		}
		config.defaultRegistry = *parsed.DefaultRegistry
	}
	for namespace, value := range parsed.NamespaceRegistries {
		if err := validateLabel(namespace); err != nil {
			return nil, fmt.Errorf("namespace_registries: %q: %w", namespace, err)
		}
		mapping, err := parseMapping(value)
		if err != nil {
			return nil, fmt.Errorf("namespace_registries.%s: %w", namespace, err)
		}
		if config.namespaceRegistries == nil {
			config.namespaceRegistries = map[string]registryMapping{}
		}
		config.namespaceRegistries[namespace] = mapping
	}
	for name, value := range parsed.PackageRegistryOverrides {
		if _, err := parsePackageName(name); err != nil {
			return nil, fmt.Errorf("package_registry_overrides: %q: %w", name, err)
		}
		mapping, err := parseMapping(value)
		if err != nil {
			return nil, fmt.Errorf("package_registry_overrides.%q: %w", name, err)
		}
		if config.packageRegistryOverrides == nil {
			config.packageRegistryOverrides = map[string]registryMapping{}
		}
		config.packageRegistryOverrides[name] = mapping
	}
	for registry, table := range parsed.Registry {
		if err := validateRegistry(registry); err != nil {
			return nil, fmt.Errorf("registry.%q: %w", registry, err)
		}
		parsedRegistry, err := parseRegistryConfig(table)
		if err != nil {
			return nil, fmt.Errorf("registry.%q: %w", registry, err)
		}
		if config.registries == nil {
			config.registries = map[string]registryConfig{}
		}
		config.registries[registry] = parsedRegistry
	}
	return config, nil
}

// parseMapping parses a registry name, or a `{ registry = "...", metadata = { ... } }` table.
func parseMapping(value any) (registryMapping, error) {
	switch value := value.(type) {
	case string:
		if err := validateRegistry(value); err != nil {
			return registryMapping{}, err
		}
		return registryMapping{registry: value}, nil
	case map[string]any:
		registry, ok := value["registry"].(string)
		if !ok {
			return registryMapping{}, errors.New("a mapping's table needs a registry string")
		}
		if err := validateRegistry(registry); err != nil {
			return registryMapping{}, err
		}
		table, ok := value["metadata"].(map[string]any)
		if !ok {
			return registryMapping{}, errors.New("a mapping's table needs a metadata table")
		}
		metadata, err := parseMetadata(table)
		if err != nil {
			return registryMapping{}, fmt.Errorf("metadata: %w", err)
		}
		return registryMapping{registry: registry, metadata: &metadata}, nil
	default:
		return registryMapping{}, errors.New("a mapping must be a registry name or a table")
	}
}

// parseMetadata parses registry metadata, whether from TOML or JSON.
func parseMetadata(value map[string]any) (registryMetadata, error) {
	var metadata registryMetadata
	for key, value := range value {
		switch key {
		case "preferredProtocol", "ociRegistry", "ociNamespacePrefix":
			text, ok := value.(string)
			if !ok {
				return registryMetadata{}, fmt.Errorf("%s must be a string", key)
			}
			switch key {
			case "preferredProtocol":
				metadata.preferredProtocol = text
			case "ociRegistry":
				metadata.ociRegistry = text
			default:
				metadata.ociNamespacePrefix = text
			}
		default:
			table, ok := value.(map[string]any)
			if !ok {
				return registryMetadata{}, fmt.Errorf("the %s protocol's config must be a table", key)
			}
			if metadata.protocols == nil {
				metadata.protocols = map[string]map[string]any{}
			}
			metadata.protocols[key] = table
		}
	}
	return metadata, nil
}

// protocol is the protocol to use: the preferred one, else the only one configured.
func (m registryMetadata) protocol() string {
	switch {
	case m.preferredProtocol != "":
		return m.preferredProtocol
	case len(m.protocols) == 1:
		for protocol := range m.protocols {
			return protocol
		}
	case len(m.protocols) == 0 && m.ociRegistry != "":
		return ociProtocol
	}
	return ""
}

// oci is the OCI registry & namespace prefix it names, empty when it doesn't.
func (m registryMetadata) oci() (registry, namespacePrefix string, err error) {
	registry, namespacePrefix = m.ociRegistry, m.ociNamespacePrefix
	for key, value := range m.protocols[ociProtocol] {
		text, ok := value.(string)
		switch key {
		case "registry":
			registry = text
		case "namespacePrefix":
			namespacePrefix = text
		default:
			continue
		}
		if !ok {
			return "", "", fmt.Errorf("the oci protocol's %s must be a string", key)
		}
	}
	return registry, namespacePrefix, nil
}

func parseRegistryConfig(table map[string]any) (registryConfig, error) {
	var config registryConfig
	for key, value := range table {
		switch key {
		case "default", "type":
			text, ok := value.(string)
			if !ok {
				return registryConfig{}, fmt.Errorf("%s must be a string", key)
			}
			config.defaultBackend = text
		default:
			backend, ok := value.(map[string]any)
			if !ok {
				return registryConfig{}, fmt.Errorf("the %s backend's config must be a table", key)
			}
			if config.backends == nil {
				config.backends = map[string]map[string]any{}
			}
			config.backends[key] = backend
		}
	}
	return config, nil
}

// backend is the backend it names, else the only one it configures, empty for neither.
func (r registryConfig) backend() string {
	if r.defaultBackend != "" {
		return r.defaultBackend
	}
	if len(r.backends) == 1 {
		for backend := range r.backends {
			return backend
		}
	}
	return ""
}

// merge is r with other's settings over it, sharing nothing that's changed with either.
func (r registryConfig) merge(other registryConfig) registryConfig {
	merged := registryConfig{defaultBackend: r.defaultBackend, backends: maps.Clone(r.backends)}
	if other.defaultBackend != "" {
		merged.defaultBackend = other.defaultBackend
	}
	for backend, table := range other.backends {
		if merged.backends == nil {
			merged.backends = map[string]map[string]any{}
		}
		combined := maps.Clone(merged.backends[backend])
		if combined == nil {
			combined = map[string]any{}
		}
		maps.Copy(combined, table)
		merged.backends[backend] = combined
	}
	return merged
}

// oci is the `oci` backend's settings.
func (r registryConfig) oci() (ociConfig, error) {
	var config ociConfig
	table := r.backends[ociProtocol]
	switch protocol := table["protocol"].(type) {
	case nil:
	case string:
		switch protocol {
		case "http":
			config.plainHTTP = true
		case "https":
		default:
			return ociConfig{}, fmt.Errorf("unknown OCI protocol %q, it must be http or https", protocol)
		}
	default:
		return ociConfig{}, errors.New("an OCI protocol must be a string")
	}
	switch auth := table["auth"].(type) {
	case nil:
	case string:
		decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(auth, "="))
		if err != nil {
			return ociConfig{}, errors.New("an OCI auth string must be base64 encoded")
		}
		username, password, ok := strings.Cut(string(decoded), ":")
		if !ok {
			return ociConfig{}, errors.New("an OCI auth string must be base64 encoded <username>:<password>")
		}
		config.username, config.password, config.hasAuth = username, password, true
	case map[string]any:
		for key := range auth {
			if key != "username" && key != "password" {
				return ociConfig{}, fmt.Errorf("an OCI auth table has an unknown key %q", key)
			}
		}
		username, usernameOK := auth["username"].(string)
		password, passwordOK := auth["password"].(string)
		if !usernameOK || !passwordOK {
			return ociConfig{}, errors.New("an OCI auth table needs a username & password, both strings")
		}
		config.username, config.password, config.hasAuth = username, password, true
	default:
		return ociConfig{}, errors.New("an OCI auth must be a base64 string or a table")
	}
	return config, nil
}

// localRoot is the `local` backend's root dir.
func (r registryConfig) localRoot() (string, error) {
	table, ok := r.backends[localProtocol]
	if !ok {
		return "", errors.New("the local backend needs a [registry.\"<name>\".local] table")
	}
	root, ok := table["root"].(string)
	if !ok || root == "" {
		return "", errors.New("the local backend needs a root dir")
	}
	return root, nil
}

// Merge merges other into c, other winning: each of its namespace mappings, package overrides & registry settings
// replaces c's (a registry's settings are merged setting by setting).
func (c *Config) Merge(other *Config) {
	if other == nil {
		return
	}
	if other.defaultRegistry != "" {
		c.defaultRegistry = other.defaultRegistry
	}
	c.namespaceRegistries = mergeMap(c.namespaceRegistries, other.namespaceRegistries)
	c.packageRegistryOverrides = mergeMap(c.packageRegistryOverrides, other.packageRegistryOverrides)
	c.fallbackNamespaceRegistries = mergeMap(c.fallbackNamespaceRegistries, other.fallbackNamespaceRegistries)
	for registry, config := range other.registries {
		if c.registries == nil {
			c.registries = map[string]registryConfig{}
		}
		c.registries[registry] = c.registries[registry].merge(config)
	}
}

func mergeMap[V any](into, from map[string]V) map[string]V {
	if len(from) == 0 {
		return into
	}
	if into == nil {
		into = make(map[string]V, len(from))
	}
	maps.Copy(into, from)
	return into
}

// resolve is the mapping of name's package: its package override, else its namespace's mapping, else the default
// registry, else wasm-pkg's defaults. false when there's none.
func (c *Config) resolve(name packageName) (registryMapping, bool) {
	if mapping, ok := c.packageRegistryOverrides[name.String()]; ok {
		return mapping, true
	}
	if mapping, ok := c.namespaceRegistries[name.namespace]; ok {
		return mapping, true
	}
	if c.defaultRegistry != "" {
		return registryMapping{registry: c.defaultRegistry}, true
	}
	if registry, ok := c.fallbackNamespaceRegistries[name.namespace]; ok {
		return registryMapping{registry: registry}, true
	}
	return registryMapping{}, false
}

// registryConfig is the settings of registry, empty when it has none.
func (c *Config) registryConfig(registry string) registryConfig {
	return c.registries[registry]
}

// explicitConfig is a config mapping only name's namespace, to registry (see Package.Registry), with only base's
// settings for that registry (eg: its credentials), so that none of base's mappings can leak in:
//
//   - `host/prefix`: an OCI registry at host, with packages at `<prefix>/<namespace>/<name>`.
//   - `host`: a registry whose metadata is fetched from host, falling back to an OCI registry at host.
func explicitConfig(base *Config, name packageName, registry string) (*Config, error) {
	host, prefix, hasPrefix := strings.Cut(registry, "/")
	if err := validateRegistry(host); err != nil {
		return nil, err
	}
	mapping := registryMapping{registry: host}
	if hasPrefix {
		prefix = strings.TrimSuffix(prefix, "/")
		if err := validateRepositoryPath(prefix); err != nil {
			return nil, err
		}
		mapping.metadata = &registryMetadata{
			preferredProtocol: ociProtocol,
			protocols: map[string]map[string]any{
				ociProtocol: {"registry": host, "namespacePrefix": prefix + "/"},
			},
		}
	}
	config := &Config{namespaceRegistries: map[string]registryMapping{name.namespace: mapping}}
	if settings, ok := base.registries[host]; ok {
		config.registries = map[string]registryConfig{host: settings}
	}
	return config, nil
}

// validateRegistry checks registry is a host, with an optional port, eg: `ghcr.io` or `localhost:5000`.
func validateRegistry(registry string) error {
	invalid := fmt.Errorf("the registry %q is not a host[:port]", registry)
	parsed, err := url.Parse("//" + registry)
	if err != nil || parsed.Host != registry || parsed.User != nil || parsed.Path != "" || parsed.Hostname() == "" ||
		strings.HasSuffix(registry, ":") {
		return invalid
	}
	if port := parsed.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return invalid
		}
	}
	return nil
}

// validateRepositoryPath checks path is a valid prefix of an OCI repository, eg: `brad-jones` or `a/b`.
func validateRepositoryPath(path string) error {
	for component := range strings.SplitSeq(path, "/") {
		if !isRepositoryComponent(component) {
			return fmt.Errorf("the OCI repository prefix %q is invalid", path)
		}
	}
	return nil
}

// isRepositoryComponent reports whether component is `[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*`, as the OCI distribution
// spec has them.
func isRepositoryComponent(component string) bool {
	alphanumeric := func(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') }
	if component == "" || !alphanumeric(component[0]) || !alphanumeric(component[len(component)-1]) {
		return false
	}
	for i := 1; i < len(component); i++ {
		c := component[i]
		if alphanumeric(c) || c == '-' {
			continue
		}
		if c == '_' && component[i+1] == '_' && alphanumeric(component[i+2]) {
			i++
			continue
		}
		if (c == '.' || c == '_') && alphanumeric(component[i-1]) && alphanumeric(component[i+1]) {
			continue
		}
		return false
	}
	return true
}
