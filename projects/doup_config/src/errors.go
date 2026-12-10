package src

import (
	"errors"
	"fmt"
	"strings"
)

// Messages never include a config value, as it may be a (resolved) secret. Errors that wrap another one (eg:
// FileError) include its message after their own & unwrap to it, so errors.As/errors.Is see the whole chain.

// ErrNoSource is returned by Save for a config that was not loaded from a file, eg: the Merged view of Load.
var ErrNoSource = errors.New("config has no source path, use ToFile instead")

// FileError wraps any parse, validation or hydration failure with the file it came from.
type FileError struct {
	Path string
	Err  error
}

func (e *FileError) Error() string { return fmt.Sprintf("invalid config file %q: %v", e.Path, e.Err) }
func (e *FileError) Unwrap() error { return e.Err }

// UnsupportedExtensionError is returned for a config file that is not `.json`, `.yaml` or `.yml`.
type UnsupportedExtensionError struct {
	Path string
}

func (e *UnsupportedExtensionError) Error() string {
	return fmt.Sprintf("unsupported config file extension: %q", e.Path)
}

// SchemaError is why a config does not match its schema. It says where the violation is (a JSON pointer) but never
// what the offending value is, as it may be a secret, eg: a password resolved from `${env:...}`.
type SchemaError struct {
	// Pointer is the JSON pointer of the value that violates the schema, eg: `/repos/0/auth`. Empty for the whole
	// config.
	Pointer string
	Message string
}

func (e *SchemaError) Error() string {
	if e.Pointer == "" {
		return "config does not match its schema: " + e.Message
	}
	return fmt.Sprintf("config does not match its schema: %s (at %q)", e.Message, e.Pointer)
}

// InvalidEnvVarError is returned for an env var whose name is not a valid config path. Its value is left out, as it
// may be a secret.
type InvalidEnvVarError struct {
	Name string
}

func (e *InvalidEnvVarError) Error() string {
	return fmt.Sprintf("env var %q is not a valid config path: segments are separated by `__` "+
		"and must not be empty, or start or end with `_`", e.Name)
}

// UnsetEnvVarError is returned for a `${env:NAME}` reference, without a default, to a var that is not set.
type UnsetEnvVarError struct {
	Name string
	// Pointer is the JSON pointer of the value holding the reference, eg: `/repos/0/auth/pass`.
	Pointer string
}

func (e *UnsetEnvVarError) Error() string {
	return fmt.Sprintf("env var %q is not set, it is referenced by the config at %q "+
		"(use `${env:%s:-default}` to make it optional)", e.Name, e.Pointer, e.Name)
}

// EnvVarNotAllowedError is returned for a `${env:NAME}` reference, without a default, to a var that may not be
// referenced, see WithEnvAllow (eg: the bot config's `repo_env`).
type EnvVarNotAllowedError struct {
	Name    string
	Pointer string
}

func (e *EnvVarNotAllowedError) Error() string {
	return fmt.Sprintf("env var %q may not be referenced by the config at %q "+
		"(for a repo config, the bot config's `repo_env` must allow it)", e.Name, e.Pointer)
}

// InvalidInterpolationError is returned for a malformed `${env:...}` or `${secret:...}` reference. The value itself
// is left out, as it may hold a secret.
type InvalidInterpolationError struct {
	Pointer string
	Reason  string
}

func (e *InvalidInterpolationError) Error() string {
	return fmt.Sprintf("invalid reference in the config at %q: %s", e.Pointer, e.Reason)
}

// SSHKeyNotFoundError is returned for a `key_path` found nowhere it was looked for.
type SSHKeyNotFoundError struct {
	// Path is the `key_path` as written.
	Path string
	// Searched is every place it was looked for, in order.
	Searched []string
}

func (e *SSHKeyNotFoundError) Error() string {
	quoted := make([]string, len(e.Searched))
	for i, path := range e.Searched {
		quoted[i] = fmt.Sprintf("%q", path)
	}
	return fmt.Sprintf("key file %q not found, looked for %s", e.Path, strings.Join(quoted, " and "))
}

// InvalidSSHKeyError is returned for an SSH key that is not an OpenSSH private key. Path is where it was read from,
// empty for an inline `key`.
type InvalidSSHKeyError struct {
	Path string
	Err  error
}

func (e *InvalidSSHKeyError) Error() string {
	return fmt.Sprintf("%s is not a valid OpenSSH private key: %v", keyLabel(e.Path), e.Err)
}
func (e *InvalidSSHKeyError) Unwrap() error { return e.Err }

// EncryptedSSHKeyError is returned for an SSH key protected by a passphrase. Path is where it was read from, empty
// for an inline `key`.
type EncryptedSSHKeyError struct {
	Path string
}

func (e *EncryptedSSHKeyError) Error() string {
	return keyLabel(e.Path) + " must not be protected by a passphrase"
}

func keyLabel(path string) string {
	if path == "" {
		return "key"
	}
	return fmt.Sprintf("key file %q", path)
}

// InvalidVersionRequirementError is returned for a plugin `use` whose `@version` is not a valid requirement.
type InvalidVersionRequirementError struct {
	Plugin string
	Err    error
}

func (e *InvalidVersionRequirementError) Error() string {
	return fmt.Sprintf("plugin %q does not have a valid semver version requirement: %v", e.Plugin, e.Err)
}
func (e *InvalidVersionRequirementError) Unwrap() error { return e.Err }

// UnsupportedLockVersionError is returned for a lock file written in a format this doup doesn't know.
type UnsupportedLockVersionError struct {
	Version int64
}

func (e *UnsupportedLockVersionError) Error() string {
	return fmt.Sprintf("lock file version %d is not supported, it was probably written by a newer doup", e.Version)
}

// UnknownSecretError is returned by ResolvePlugin for a `${secret:NAME}` the bot config does not have.
type UnknownSecretError struct {
	Name   string
	Plugin string
	// Pointer is the JSON pointer of the value holding the reference, eg: `/with/github_token`.
	Pointer string
}

func (e *UnknownSecretError) Error() string {
	return fmt.Sprintf("secret %q, referenced by plugin %q at %q, is not one of the bot config's `secrets`",
		e.Name, e.Plugin, e.Pointer)
}

// SecretsNeedNetworkError is returned by ResolvePlugin for a plugin that references secrets with `network: false`.
type SecretsNeedNetworkError struct {
	Plugin string
}

func (e *SecretsNeedNetworkError) Error() string {
	return fmt.Sprintf("plugin %q references secrets, so it needs network access, but its `network` is false",
		e.Plugin)
}

// OIDCNeedsProxyError is returned by ResolvePlugin for a reference to an OIDC secret while the proxy is disabled.
type OIDCNeedsProxyError struct {
	Name   string
	Plugin string
}

func (e *OIDCNeedsProxyError) Error() string {
	return fmt.Sprintf("plugin %q references secret %q, which is minted by doup's proxy with OIDC, "+
		"but the proxy is disabled", e.Plugin, e.Name)
}

// InvalidNetworkRuleError is returned for a network rule that does not parse, see doupproxy.ParseRule.
type InvalidNetworkRuleError struct {
	// Pointer is the JSON pointer of the rule, eg: `/network/deny/0`.
	Pointer string
	Err     error
}

func (e *InvalidNetworkRuleError) Error() string {
	return fmt.Sprintf("invalid network rule in the config at %q: %v", e.Pointer, e.Err)
}
func (e *InvalidNetworkRuleError) Unwrap() error { return e.Err }
