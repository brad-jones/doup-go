// Package doupwkg resolves & downloads doup plugins published as wasm packages, eg:
// `doup:ecosystem-plugin-cargo@^0.1`, the way wkg (https://github.com/bytecodealliance/wasm-pkg-tools) does.
package doupwkg

import "github.com/brad-jones/doup-go/projects/doup_wkg/src"

const (
	// CacheDirEnv names doup's cache dir, packages are cached in its `plugins` subdir.
	CacheDirEnv = src.CacheDirEnv
	// ConfigFileEnv names a wkg config file that's merged over every other, the same env var `wkg` itself reads.
	ConfigFileEnv = src.ConfigFileEnv
)

var (
	// ErrNoCacheDir is returned when no cache dir was given & the OS has none, see DefaultCacheDir.
	ErrNoCacheDir = src.ErrNoCacheDir
	// ErrPackageNotFound is wrapped by a ResolveError or DownloadError when the registry doesn't have the package.
	ErrPackageNotFound = src.ErrPackageNotFound
)

type (
	Client   = src.Client
	Options  = src.Options
	Package  = src.Package
	Release  = src.Release
	Progress = src.Progress
	Config   = src.Config

	InvalidReferenceError  = src.InvalidReferenceError
	NoMatchingVersionError = src.NoMatchingVersionError
	RegistryConfigError    = src.RegistryConfigError
	ResolveError           = src.ResolveError
	DownloadError          = src.DownloadError
	InvalidDigestError     = src.InvalidDigestError
	InvalidConfigError     = src.InvalidConfigError
	CacheError             = src.CacheError
)

// NewClient is a client configured by options, safe for concurrent use.
func NewClient(options Options) *Client {
	return src.NewClient(options)
}

// DefaultConfig is wasm-pkg's defaults, doup's built-in `doup` namespace, the user's global wkg config &
// the file named by ConfigFileEnv, each merged over the last.
func DefaultConfig() (*Config, error) {
	return src.DefaultConfig()
}

// ParseConfig parses a wkg config (TOML).
func ParseConfig(data []byte) (*Config, error) {
	return src.ParseConfig(data)
}

// LoadConfigFile reads the wkg config file at path.
func LoadConfigFile(path string) (*Config, error) {
	return src.LoadConfigFile(path)
}

// DefaultCacheDir is `$DOUP_CACHE_DIR/plugins`, else `<the OS's cache dir>/doup/plugins`.
func DefaultCacheDir() (string, error) {
	return src.DefaultCacheDir()
}
