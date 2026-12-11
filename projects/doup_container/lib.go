package doupcontainer

import (
	"context"

	"github.com/brad-jones/doup-go/projects/doup_container/src"
)

const (
	// ManagedLabel is on every container & network doup creates, eg: `docker ps -a --filter label=dev.doup.managed`.
	ManagedLabel = src.ManagedLabel
	// SessionLabel holds the session (one per Engine) that created a container or network.
	SessionLabel = src.SessionLabel
	// ReaperLabel is on reaper containers only, holding the session they reap.
	ReaperLabel = src.ReaperLabel
	// DefaultReaperImage is the Ryuk image run as the reaper.
	DefaultReaperImage = src.DefaultReaperImage
)

const (
	// NetworkNone is no network at all, the zero value.
	NetworkNone = src.NetworkNone
	// NetworkDirect is the daemon's default network, with unrestricted access to the internet (& likely the host).
	NetworkDirect = src.NetworkDirect

	Stdout = src.Stdout
	Stderr = src.Stderr
)

// ErrClosed is returned by an Engine or Sandbox that has been closed.
var ErrClosed = src.ErrClosed

type (
	Engine        = src.Engine
	Options       = src.Options
	ReaperOptions = src.ReaperOptions
	Spec          = src.Spec
	Mount         = src.Mount
	Network       = src.Network
	Stream        = src.Stream
	Result        = src.Result
	Sandbox       = src.Sandbox
	SandboxSpec   = src.SandboxSpec
	PruneReport   = src.PruneReport

	DaemonUnreachableError = src.DaemonUnreachableError
	EngineTooOldError      = src.EngineTooOldError
	ImagePullError         = src.ImagePullError
	InvalidSpecError       = src.InvalidSpecError
	ExitError              = src.ExitError
)

// Connect finds the docker daemon the way the docker CLI does (`DOCKER_HOST`, `DOCKER_CONTEXT`, the current context,
// the default socket) & checks it's reachable.
func Connect(ctx context.Context, options Options) (*Engine, error) {
	return src.Connect(ctx, options)
}

// OwnerOf is the `uid:gid` owning path, for Spec.User, empty when it can't be read & on Windows.
func OwnerOf(path string) string {
	return src.OwnerOf(path)
}
