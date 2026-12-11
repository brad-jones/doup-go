package douphost

import (
	"context"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	"github.com/brad-jones/doup-go/projects/doup_host/src"
	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

const (
	ErrorKindInvalidConfig    = src.ErrorKindInvalidConfig
	ErrorKindInvalidInput     = src.ErrorKindInvalidInput
	ErrorKindInvalidWorkspace = src.ErrorKindInvalidWorkspace
	ErrorKindNotFound         = src.ErrorKindNotFound
	ErrorKindHTTP             = src.ErrorKindHTTP
	ErrorKindInvalidResponse  = src.ErrorKindInvalidResponse
	ErrorKindIO               = src.ErrorKindIO
	ErrorKindContainer        = src.ErrorKindContainer
	ErrorKindUnsupported      = src.ErrorKindUnsupported
	ErrorKindOther            = src.ErrorKindOther
)

// ErrClosed is returned by a Host or plugin that has been closed.
var ErrClosed = src.ErrClosed

type (
	Host            = src.Host
	Options         = src.Options
	EcosystemPlugin = src.EcosystemPlugin
	PlatformPlugin  = src.PlatformPlugin
	ModuleResolver  = src.ModuleResolver
	ResolvedModule  = src.ResolvedModule
	ProxyOptions    = src.ProxyOptions
	ProxySettings   = src.ProxySettings
	PluginNetwork   = src.PluginNetwork

	Dependency         = src.Dependency
	Occurrence         = src.Occurrence
	Versions           = src.Versions
	ReleaseNote        = src.ReleaseNote
	PullRequest        = src.PullRequest
	PullRequestContent = src.PullRequestContent
	RemoteBranches     = src.RemoteBranches
	RemoteBranch       = src.RemoteBranch
	BranchComparison   = src.BranchComparison

	ErrorKind             = src.ErrorKind
	GuestError            = src.GuestError
	NotFoundError         = src.NotFoundError
	InvalidReferenceError = src.InvalidReferenceError
	NotLockedError        = src.NotLockedError
	PackageError          = src.PackageError
	LoadError             = src.LoadError
	SandboxError          = src.SandboxError
	InstantiateError      = src.InstantiateError
	ConfigureError        = src.ConfigureError
	GuestCallError        = src.GuestCallError
	TrapError             = src.TrapError
	NetworkError          = src.NetworkError
)

// Version is the host's version, what `host-api.host-version` reports (as `host-<version>`) & the tag of the default
// proxy image. Set at build time with `-ldflags "-X github.com/brad-jones/doup-go/projects/doup_host/src.Version=..."`.
func Version() string {
	return src.Version
}

// New creates a Host, make one per doup run & Close it once done.
func New(ctx context.Context, options Options) *Host {
	return src.New(ctx, options)
}

// NewModuleResolver resolves packages with packages (a default doup_wkg client when nil) & relative module paths in
// the current dir then searchDirs.
func NewModuleResolver(packages *doupwkg.Client, searchDirs ...string) *ModuleResolver {
	return src.NewModuleResolver(packages, searchDirs...)
}

// DefaultProxyImage is the proxy's image matching this version of doup.
func DefaultProxyImage() string {
	return src.DefaultProxyImage()
}

// DefaultProxyOptions is DefaultProxyImage, the default response cache & ID tokens from GitHub Actions when
// available.
func DefaultProxyOptions() ProxyOptions {
	return src.DefaultProxyOptions()
}

// NewProxySettings shares options' settings between every plugin's proxy, make one per doup run.
func NewProxySettings(options ProxyOptions) *ProxySettings {
	return src.NewProxySettings(options)
}

// NoNetwork is no network at all: requests are denied & containers have no network.
func NoNetwork() *PluginNetwork {
	return src.NoNetwork()
}

// NewPluginNetwork is the network of plugin, named name in logs, as its config resolved to (see
// doupconfig.ResolvePlugin). It fails with a *NetworkError when a rule or secret is invalid.
func NewPluginNetwork(
	name string,
	plugin *doupconfig.ResolvedPlugin,
	settings *ProxySettings,
) (*PluginNetwork, error) {
	return src.NewPluginNetwork(name, plugin, settings)
}

// IsUnsupported reports whether err is a plugin saying it doesn't implement the (optional) export that was called.
func IsUnsupported(err error) bool {
	return src.IsUnsupported(err)
}
