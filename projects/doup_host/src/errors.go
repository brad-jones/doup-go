package src

import (
	"errors"
	"fmt"
	"strings"

	"github.com/brad-jones/doup-go/projects/doup_host/src/bindings/doup-go/plugin/v0.1.0/types"
)

// ErrClosed is returned by a Host or plugin that has been closed.
var ErrClosed = errors.New("closed")

// ErrorKind is the broad category of a GuestError, as reported by the plugin.
type ErrorKind = types.ErrorKind

const (
	ErrorKindInvalidConfig    = types.ErrorKindInvalidConfig
	ErrorKindInvalidInput     = types.ErrorKindInvalidInput
	ErrorKindInvalidWorkspace = types.ErrorKindInvalidWorkspace
	ErrorKindNotFound         = types.ErrorKindNotFound
	ErrorKindHTTP             = types.ErrorKindHTTP
	ErrorKindInvalidResponse  = types.ErrorKindInvalidResponse
	ErrorKindIO               = types.ErrorKindIo
	ErrorKindContainer        = types.ErrorKindContainer
	ErrorKindUnsupported      = types.ErrorKindUnsupported
	ErrorKindOther            = types.ErrorKindOther
)

// GuestError is an error a plugin returned, rebuilt from the WIT `guest-error` record. Error is only the plugin's
// own message, its causes (outermost first) form the Unwrap chain.
type GuestError struct {
	Kind    ErrorKind
	Message string
	Causes  []string
}

func newGuestError(err types.GuestError) *GuestError {
	return &GuestError{Kind: err.Kind, Message: err.Message, Causes: err.Causes}
}

func (e *GuestError) Error() string {
	return e.Message
}

// Unwrap is the first of the plugin's causes, which unwraps to the next.
func (e *GuestError) Unwrap() error {
	return causeChain(e.Causes)
}

// guestCause is one of a GuestError's causes, the plugin only sends their messages.
type guestCause struct {
	message string
	rest    []string
}

func (c *guestCause) Error() string {
	return c.message
}

func (c *guestCause) Unwrap() error {
	return causeChain(c.rest)
}

func causeChain(causes []string) error {
	if len(causes) == 0 {
		return nil
	}
	return &guestCause{message: causes[0], rest: causes[1:]}
}

// IsUnsupported reports whether err is a plugin saying it doesn't implement the (optional) export that was called,
// ie: a GuestError of ErrorKindUnsupported.
func IsUnsupported(err error) bool {
	var call *GuestCallError
	return errors.As(err, &call) && call.Err.Kind == ErrorKindUnsupported
}

// NotFoundError is a plugin's wasm module that couldn't be found, Searched is everywhere it was looked for, in order.
type NotFoundError struct {
	Plugin   string
	Searched []string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("plugin '%s' not found, looked for '%s'", e.Plugin, strings.Join(e.Searched, "', '"))
}

// InvalidReferenceError is a plugin whose `use` isn't a valid module path or package reference.
type InvalidReferenceError struct {
	Plugin string
	Err    error
}

func (e *InvalidReferenceError) Error() string {
	return fmt.Sprintf("plugin '%s' is not a valid package reference: %v", e.Plugin, e.Err)
}

func (e *InvalidReferenceError) Unwrap() error {
	return e.Err
}

// NotLockedError is a package plugin with no entry in the lock file, or one for a different requirement or registry.
type NotLockedError struct {
	Plugin   string
	LockFile string
}

func (e *NotLockedError) Error() string {
	return fmt.Sprintf("plugin '%s' is not locked in '%s', run `doup lock` & commit the result", e.Plugin, e.LockFile)
}

// PackageError is a package plugin that couldn't be downloaded (or found in the cache), Err is from doup_wkg.
type PackageError struct {
	Plugin string
	Err    error
}

func (e *PackageError) Error() string {
	return fmt.Sprintf("failed to fetch plugin '%s': %v", e.Plugin, e.Err)
}

func (e *PackageError) Unwrap() error {
	return e.Err
}

// LoadError is a module that couldn't be read or compiled, or isn't a plugin of the expected world.
type LoadError struct {
	Path string
	Err  error
}

func (e *LoadError) Error() string {
	return fmt.Sprintf("failed to load plugin '%s': %v", e.Path, e.Err)
}

func (e *LoadError) Unwrap() error {
	return e.Err
}

// SandboxError is a plugin's sandbox that couldn't be set up, eg: a dir to mount doesn't exist.
type SandboxError struct {
	Plugin string
	Err    error
}

func (e *SandboxError) Error() string {
	return fmt.Sprintf("failed to create the sandbox for plugin '%s': %v", e.Plugin, e.Err)
}

func (e *SandboxError) Unwrap() error {
	return e.Err
}

// InstantiateError is a plugin that couldn't be instantiated.
type InstantiateError struct {
	Plugin string
	Err    error
}

func (e *InstantiateError) Error() string {
	return fmt.Sprintf("failed to instantiate plugin '%s': %v", e.Plugin, e.Err)
}

func (e *InstantiateError) Unwrap() error {
	return e.Err
}

// ConfigureError is a plugin that rejected its config.
type ConfigureError struct {
	Plugin string
	Err    *GuestError
}

func (e *ConfigureError) Error() string {
	return fmt.Sprintf("plugin '%s' rejected its config: %v", e.Plugin, e.Err)
}

func (e *ConfigureError) Unwrap() error {
	return e.Err
}

// GuestCallError is an error a plugin returned from Export (its WIT name).
type GuestCallError struct {
	Plugin string
	Export string
	Err    *GuestError
}

func (e *GuestCallError) Error() string {
	return fmt.Sprintf("plugin '%s' failed in '%s': %v", e.Plugin, e.Export, e.Err)
}

func (e *GuestCallError) Unwrap() error {
	return e.Err
}

// TrapError is a call to Export (its WIT name, `configure` included) that failed within the runtime, eg: the plugin
// panicked or ctx was done. The instance it ran on is thrown away.
type TrapError struct {
	Plugin string
	Export string
	Err    error
}

func (e *TrapError) Error() string {
	return fmt.Sprintf("plugin '%s' trapped in '%s': %v", e.Plugin, e.Export, e.Err)
}

func (e *TrapError) Unwrap() error {
	return e.Err
}

// NetworkError is a plugin whose network couldn't be set up, eg: a rule or secret is invalid.
type NetworkError struct {
	Plugin string
	Err    error
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("failed to set up the network of plugin '%s': %v", e.Plugin, e.Err)
}

func (e *NetworkError) Unwrap() error {
	return e.Err
}
