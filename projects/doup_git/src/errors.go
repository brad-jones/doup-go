package src

import (
	"errors"
	"fmt"
	"strings"
)

// Messages never include credentials: URLs are redacted with RedactURL & secrets never reach an error.

var (
	// ErrEmptyBranch is returned for a branch name that is blank.
	ErrEmptyBranch = errors.New("branch name must not be empty")

	// ErrEmptyCommitMessage is returned by Worktree.Commit for a blank message.
	ErrEmptyCommitMessage = errors.New("commit message must not be empty")

	// ErrNothingToCommit is returned by Worktree.Commit when the worktree has no changes.
	ErrNothingToCommit = errors.New("there are no changes to commit")

	// ErrGitNotInstalled is returned when the git executable can not be found on PATH.
	ErrGitNotInstalled = errors.New("the git executable was not found on PATH")

	// ErrEncryptedSSHKey is returned for an SSH key protected by a passphrase.
	ErrEncryptedSSHKey = errors.New("ssh key must not be protected by a passphrase")
)

// InvalidURLError is returned for a remote URL git could not use.
type InvalidURLError struct {
	URL string
}

func (e *InvalidURLError) Error() string { return fmt.Sprintf("invalid remote url %q", e.URL) }

// AuthMismatchError is returned when the kind of Auth can not be used with the remote's URL, eg: SSHAuth for an
// `https://` remote.
type AuthMismatchError struct {
	URL string
	// Auth is the kind of auth given, `https` or `ssh`.
	Auth string
}

func (e *AuthMismatchError) Error() string {
	return fmt.Sprintf("%s authentication cannot be used with remote url %q", e.Auth, e.URL)
}

// InvalidBranchError is returned for a name a branch can not have, eg: `a..b`.
type InvalidBranchError struct {
	Branch string
}

func (e *InvalidBranchError) Error() string {
	return fmt.Sprintf("%q is not a valid branch name", e.Branch)
}

// InvalidSSHKeyError is returned for an SSH key that is not a usable OpenSSH private key.
type InvalidSSHKeyError struct {
	Err error
}

func (e *InvalidSSHKeyError) Error() string {
	return fmt.Sprintf("ssh key is not a valid OpenSSH private key: %v", e.Err)
}
func (e *InvalidSSHKeyError) Unwrap() error { return e.Err }

// SSHNotFoundError is returned on Windows when its own OpenSSH client, which SSHAuth needs, is not installed.
type SSHNotFoundError struct {
	Path string
}

func (e *SSHNotFoundError) Error() string {
	return fmt.Sprintf("Windows' OpenSSH client was not found at %q", e.Path)
}

// PushRejectedError is returned when the remote refuses a push, eg: a protected branch.
type PushRejectedError struct {
	Branch string
	Reason string
}

func (e *PushRejectedError) Error() string {
	return fmt.Sprintf("push to remote branch %q was rejected: %s", e.Branch, e.Reason)
}

// StaleLeaseError is returned when a remote branch has changed since it was last seen, so it was neither overwritten
// nor deleted.
type StaleLeaseError struct {
	Branch string
}

func (e *StaleLeaseError) Error() string {
	return fmt.Sprintf("remote branch %q changed since it was last seen, so it was left alone", e.Branch)
}

// NotARepoError is returned by DiscoverLocal for a dir that is not inside a git working tree.
type NotARepoError struct {
	Path string
}

func (e *NotARepoError) Error() string {
	return fmt.Sprintf("%q is not inside a git repository's working tree", e.Path)
}

// NoOriginError is returned by DiscoverLocal for a repository without an `origin` remote.
type NoOriginError struct {
	Path string
}

func (e *NoOriginError) Error() string {
	return fmt.Sprintf("the git repository at %q has no 'origin' remote", e.Path)
}

// DestinationNotEmptyError is returned by Clone when its destination exists & is not an empty dir.
type DestinationNotEmptyError struct {
	Path string
}

func (e *DestinationNotEmptyError) Error() string {
	return fmt.Sprintf("destination %q already exists and is not an empty directory", e.Path)
}

// AuthenticationFailedError is returned when the remote refuses the credentials, or there are none.
type AuthenticationFailedError struct {
	URL string
}

func (e *AuthenticationFailedError) Error() string {
	return fmt.Sprintf("authentication failed for %q", e.URL)
}

// RepositoryNotFoundError is returned when the remote has no such repository.
type RepositoryNotFoundError struct {
	URL string
}

func (e *RepositoryNotFoundError) Error() string {
	return fmt.Sprintf("repository %q not found", e.URL)
}

// BranchNotFoundError is returned when the remote has no such branch.
type BranchNotFoundError struct {
	Branch string
}

func (e *BranchNotFoundError) Error() string {
	return fmt.Sprintf("remote branch %q not found", e.Branch)
}

// NoDefaultBranchError is returned when the remote's `HEAD` does not point at a branch with a commit.
type NoDefaultBranchError struct {
	URL string
}

func (e *NoDefaultBranchError) Error() string {
	return fmt.Sprintf("remote %q has no default branch", e.URL)
}

// DeleteDefaultBranchError is returned by ClonedRepo.DeleteRemoteBranch for the remote's default branch.
type DeleteDefaultBranchError struct {
	Branch string
}

func (e *DeleteDefaultBranchError) Error() string {
	return fmt.Sprintf("refusing to delete %q, the remote's default branch", e.Branch)
}

// InvalidCommitError is returned for a commit object that could not be parsed.
type InvalidCommitError struct {
	ID string
}

func (e *InvalidCommitError) Error() string {
	return fmt.Sprintf("commit %q could not be parsed", e.ID)
}

// RemoteUnreachableError is returned when the remote could not be reached, eg: an unknown host.
type RemoteUnreachableError struct {
	URL    string
	Reason string
}

func (e *RemoteUnreachableError) Error() string {
	return fmt.Sprintf("remote %q is unreachable: %s", e.URL, e.Reason)
}

// CommandError is returned when git fails in a way none of the other errors describe.
type CommandError struct {
	// Args are git's arguments, any URL among them redacted.
	Args     []string
	ExitCode int
	Stderr   string
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("git %s failed (exit code %d): %s", subcommand(e.Args), e.ExitCode, e.Stderr)
}

// subcommand is the first of args that is not a global option (eg: `-c x=y`), for messages.
func subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-c":
			i++
		case !strings.HasPrefix(args[i], "-"):
			return args[i]
		}
	}
	return ""
}

// noUniqueCommitsError is returned when fetching a branch every commit of which is on the default branch (eg: it was
// merged). Never returned publicly: such a branch has no authors & is behind.
type noUniqueCommitsError struct {
	branch string
}

func (e *noUniqueCommitsError) Error() string {
	return fmt.Sprintf("remote branch %q has no commits that are not already on the default branch", e.branch)
}
