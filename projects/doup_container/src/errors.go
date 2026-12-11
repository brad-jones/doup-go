package src

import (
	"errors"
	"fmt"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
)

// ErrClosed is returned by an Engine or Sandbox that has been closed.
var ErrClosed = errors.New("doupcontainer: closed")

// DaemonUnreachableError is returned by Connect when the container daemon can't be reached.
type DaemonUnreachableError struct {
	// Host is the daemon's address, eg: unix:///var/run/docker.sock.
	Host string
	Err  error
}

func (e *DaemonUnreachableError) Error() string {
	return fmt.Sprintf("the docker daemon at %s is unreachable: %v", e.Host, e.Err)
}

func (e *DaemonUnreachableError) Unwrap() error { return e.Err }

// EngineTooOldError is returned by NewSandbox when the daemon can't isolate a sandbox from the host.
type EngineTooOldError struct {
	// Version is the daemon's version.
	Version string
	// Minimum is the oldest major version that's supported.
	Minimum int
}

func (e *EngineTooOldError) Error() string {
	return fmt.Sprintf(
		"Docker Engine %d or newer is needed to isolate a sandbox from the host, found %q", e.Minimum, e.Version,
	)
}

// ImagePullError is returned when an image is missing locally & can't be pulled.
type ImagePullError struct {
	Image string
	Err   error
}

func (e *ImagePullError) Error() string {
	return fmt.Sprintf("failed to pull %s: %v", e.Image, e.Err)
}

func (e *ImagePullError) Unwrap() error { return e.Err }

// InvalidSpecError is returned when a Spec or SandboxSpec can't be run as is.
type InvalidSpecError struct {
	Reason string
}

func (e *InvalidSpecError) Error() string {
	return "invalid container spec: " + e.Reason
}

// ExitError is returned by Run when the container's command exits with a non-zero code. The output is in Result.
type ExitError struct {
	Image   string
	Command []string
	*Result
}

func (e *ExitError) Error() string {
	command := strings.Join(e.Command, " ")
	if command == "" {
		command = "the default command"
	} else {
		command = "`" + command + "`"
	}
	return fmt.Sprintf("%s in %s exited with code %d", command, e.Image, e.ExitCode)
}

// isNotFound reports whether the daemon said something doesn't exist.
func isNotFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}
