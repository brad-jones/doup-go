package doupconfig

import (
	"github.com/brad-jones/doup-go/projects/doup_config/src"
)

const (
	ViewLiteral  = src.ViewLiteral
	ViewResolved = src.ViewResolved

	GitBackendGitCLI = src.GitBackendGitCLI
	GitBackendGrit   = src.GitBackendGrit

	NetworkNone    = src.NetworkNone
	NetworkDirect  = src.NetworkDirect
	NetworkProxied = src.NetworkProxied

	RepoEnvPrefixBase = src.RepoEnvPrefixBase
	LockFileName      = src.LockFileName
	LockFileVersion   = src.LockFileVersion
)

// ErrNoSource is returned by Save for a config that was not loaded from a file, eg: the Merged view of Load.
var ErrNoSource = src.ErrNoSource

type (
	View                        = src.View
	ConfigFile                  = src.ConfigFile
	ConfigFilePtr[T ConfigFile] = src.ConfigFilePtr[T]
	Loaded[T ConfigFile]        = src.Loaded[T]
	Option                      = src.Option

	DoupBotConfigFile = src.DoupBotConfigFile
	GitBackend        = src.GitBackend
	Concurrency       = src.Concurrency
	RepoEnv           = src.RepoEnv
	DoupBotRepo       = src.DoupBotRepo
	DoupBotAuth       = src.DoupBotAuth
	DoupBotRepoAuth   = src.DoupBotRepoAuth
	HTTPSAuth         = src.HTTPSAuth
	SSHAuth           = src.SSHAuth

	BotSecret     = src.BotSecret
	BotNetwork    = src.BotNetwork
	ProxyConfig   = src.ProxyConfig
	ProxyCache    = src.ProxyCache
	PluginNetwork = src.PluginNetwork

	DoupRepoConfigFile = src.DoupRepoConfigFile
	DoupRepoPlugin     = src.DoupRepoPlugin
	PluginRef          = src.PluginRef
	PackageSpec        = src.PackageSpec

	DoupLockFile  = src.DoupLockFile
	LockedPackage = src.LockedPackage
	LockedVersion = src.LockedVersion

	ResolveContext  = src.ResolveContext
	ResolvedNetwork = src.ResolvedNetwork
	NetworkMode     = src.NetworkMode
	NetworkAccess   = src.NetworkAccess
	ResolvedPlugin  = src.ResolvedPlugin

	FileError                      = src.FileError
	UnsupportedExtensionError      = src.UnsupportedExtensionError
	SchemaError                    = src.SchemaError
	InvalidEnvVarError             = src.InvalidEnvVarError
	UnsetEnvVarError               = src.UnsetEnvVarError
	EnvVarNotAllowedError          = src.EnvVarNotAllowedError
	InvalidInterpolationError      = src.InvalidInterpolationError
	SSHKeyNotFoundError            = src.SSHKeyNotFoundError
	InvalidSSHKeyError             = src.InvalidSSHKeyError
	EncryptedSSHKeyError           = src.EncryptedSSHKeyError
	InvalidVersionRequirementError = src.InvalidVersionRequirementError
	UnsupportedLockVersionError    = src.UnsupportedLockVersionError
	UnknownSecretError             = src.UnknownSecretError
	SecretsNeedNetworkError        = src.SecretsNeedNetworkError
	OIDCNeedsProxyError            = src.OIDCNeedsProxyError
	InvalidNetworkRuleError        = src.InvalidNetworkRuleError
)

// LocateFile walks up from startDir (default: the current dir) looking for the type's file names, returning the
// first match or "" when there is none. The nearest dir wins & earlier names win within a dir. The repo config
// searches no higher than the repo's root (the first dir containing `.git`).
func LocateFile[T ConfigFile, PT ConfigFilePtr[T]](startDir string) (string, error) {
	return src.LocateFile[T, PT](startDir)
}

// Load locates a config file & applies env overrides over it, giving both the literal & the resolved view.
func Load[T ConfigFile, PT ConfigFilePtr[T]](opts ...Option) (*Loaded[T], error) {
	return src.Load[T, PT](opts...)
}

// LoadBotOrDefault is Load for the bot config, except that a missing file with no `DOUP_BOT_REPOS__*` env vars gives
// a config with no repos rather than a schema error.
func LoadBotOrDefault(opts ...Option) (*Loaded[DoupBotConfigFile], error) {
	return src.LoadBotOrDefault(opts...)
}

// FromFile reads a JSON or YAML config file, chosen by its extension, giving the literal view.
func FromFile[T ConfigFile, PT ConfigFilePtr[T]](path string) (*T, error) {
	return src.FromFile[T, PT](path)
}

// FromJSON parses, validates & hydrates a JSON config, giving the literal view.
func FromJSON[T ConfigFile, PT ConfigFilePtr[T]](data []byte) (*T, error) {
	return src.FromJSON[T, PT](data)
}

// FromYAML parses, validates & hydrates a YAML config, giving the literal view.
func FromYAML[T ConfigFile, PT ConfigFilePtr[T]](data []byte) (*T, error) {
	return src.FromYAML[T, PT](data)
}

// FromEnv builds a config from env vars alone, giving the resolved view.
func FromEnv[T ConfigFile, PT ConfigFilePtr[T]](opts ...Option) (*T, error) {
	return src.FromEnv[T, PT](opts...)
}

// WithStartDir sets where Load starts looking for the config file, the current dir by default.
func WithStartDir(dir string) Option {
	return src.WithStartDir(dir)
}

// WithEnvScope layers env vars starting with `<scope>_` over those of the type's prefix, eg: `DOUP_REPO_0`.
func WithEnvScope(scope string) Option {
	return src.WithEnvScope(scope)
}

// WithEnvAllow limits the env vars that `${env:...}` references may name to those allow returns true for.
func WithEnvAllow(allow func(name string) bool) Option {
	return src.WithEnvAllow(allow)
}

// WithEnviron uses env (`KEY=VALUE` pairs) instead of the process environment.
func WithEnviron(env []string) Option {
	return src.WithEnviron(env)
}

// DefaultConcurrency is the limits used when none are given.
func DefaultConcurrency() Concurrency {
	return src.DefaultConcurrency()
}

// RepoEnvPrefix is the env prefix scoping overrides to the bot's repo at index, eg: `DOUP_REPO_0`.
func RepoEnvPrefix(index int) string {
	return src.RepoEnvPrefix(index)
}

// ParseLock parses the contents of a lock file.
func ParseLock(data []byte) (*DoupLockFile, error) {
	return src.ParseLock(data)
}

// LoadLock reads the lock file at path, nil if there isn't one.
func LoadLock(path string) (*DoupLockFile, error) {
	return src.LoadLock(path)
}

// NewResolveContext takes what ResolvePlugin needs from (the resolved view of) the bot config.
func NewResolveContext(bot *DoupBotConfigFile) ResolveContext {
	return src.NewResolveContext(bot)
}

// NewPlaceholder returns what a plugin sees instead of a secret: `doup_` & 40 random hex chars.
func NewPlaceholder() string {
	return src.NewPlaceholder()
}

// ResolvePlugin turns a plugin of the resolved view of a repo config into what's needed to run it behind the proxy.
func ResolvePlugin(plugin DoupRepoPlugin, context ResolveContext) (*ResolvedPlugin, error) {
	return src.ResolvePlugin(plugin, context)
}
