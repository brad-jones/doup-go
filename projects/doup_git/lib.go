package doupgit

import (
	"context"

	"github.com/brad-jones/doup-go/projects/doup_git/src"
)

// BranchPrefix starts every branch doup creates; a branch without it is never touched by doup.
const BranchPrefix = src.BranchPrefix

var (
	ErrEmptyBranch        = src.ErrEmptyBranch
	ErrEmptyCommitMessage = src.ErrEmptyCommitMessage
	ErrNothingToCommit    = src.ErrNothingToCommit
	ErrGitNotInstalled    = src.ErrGitNotInstalled
	ErrEncryptedSSHKey    = src.ErrEncryptedSSHKey
)

type (
	Auth      = src.Auth
	HTTPSAuth = src.HTTPSAuth
	SSHAuth   = src.SSHAuth
	Identity  = src.Identity

	CloneOptions   = src.CloneOptions
	ClonedRepo     = src.ClonedRepo
	RemoteHeads    = src.RemoteHeads
	BranchStatus   = src.BranchStatus
	Worktree       = src.Worktree
	LocalRepo      = src.LocalRepo
	RemoteLocation = src.RemoteLocation
	UpdateBranch   = src.UpdateBranch

	InvalidURLError           = src.InvalidURLError
	AuthMismatchError         = src.AuthMismatchError
	InvalidBranchError        = src.InvalidBranchError
	InvalidSSHKeyError        = src.InvalidSSHKeyError
	SSHNotFoundError          = src.SSHNotFoundError
	PushRejectedError         = src.PushRejectedError
	StaleLeaseError           = src.StaleLeaseError
	NotARepoError             = src.NotARepoError
	NoOriginError             = src.NoOriginError
	DestinationNotEmptyError  = src.DestinationNotEmptyError
	AuthenticationFailedError = src.AuthenticationFailedError
	RepositoryNotFoundError   = src.RepositoryNotFoundError
	BranchNotFoundError       = src.BranchNotFoundError
	NoDefaultBranchError      = src.NoDefaultBranchError
	DeleteDefaultBranchError  = src.DeleteDefaultBranchError
	InvalidCommitError        = src.InvalidCommitError
	RemoteUnreachableError    = src.RemoteUnreachableError
	CommandError              = src.CommandError
)

// Clone clones a repository as described by options, returning a handle to the new clone.
func Clone(ctx context.Context, options CloneOptions) (*ClonedRepo, error) {
	return src.Clone(ctx, options)
}

// DiscoverLocal finds the git repository checked out at, or above, dir & reads its `origin` remote, without changing
// it.
func DiscoverLocal(ctx context.Context, dir string) (*LocalRepo, error) {
	return src.DiscoverLocal(ctx, dir)
}

// DefaultIdentity is `doup[bot] <doup[bot]@users.noreply.github.com>`, the identity every clone commits as.
func DefaultIdentity() Identity {
	return src.DefaultIdentity()
}

// SameRepo reports whether two remote URLs name the same repo, whatever the transport.
func SameRepo(a, b string) bool {
	return src.SameRepo(a, b)
}

// ParseRemoteLocation gives the host & path of an HTTP(S) or SSH remote URL, false for any other URL.
func ParseRemoteLocation(url string) (RemoteLocation, bool) {
	return src.ParseRemoteLocation(url)
}

// RedactURL strips any password from a remote URL so it is safe to display.
func RedactURL(url string) string {
	return src.RedactURL(url)
}
