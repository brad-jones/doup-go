package src

import (
	"encoding/base64"
	"fmt"
	"log/slog"
)

const redacted = "<redacted>"

// Auth is the credentials used to reach a remote, either HTTPSAuth or SSHAuth. It mirrors the bot config's
// DoupBotRepoAuth. Every fmt verb & slog redact the secret it holds.
type Auth interface {
	// kind is `https` or `ssh`, & seals the interface.
	kind() string
}

// HTTPSAuth authenticates against an `http://` or `https://` remote with basic auth.
type HTTPSAuth struct {
	// User is the username, eg: `x-access-token` for a GitHub token.
	User string
	// Pass is the password, usually a token.
	Pass string
}

func (HTTPSAuth) kind() string { return "https" }

func (a HTTPSAuth) String() string {
	return fmt.Sprintf("HTTPSAuth{User: %q, Pass: %s}", a.User, redacted)
}

func (a HTTPSAuth) GoString() string { return a.String() }

func (a HTTPSAuth) Format(f fmt.State, verb rune) { formatRedacted(f, verb, a.String()) }

func (a HTTPSAuth) LogValue() slog.Value {
	return slog.GroupValue(slog.String("user", a.User), slog.String("pass", redacted))
}

// SSHAuth authenticates against an SSH remote with a private key that never touches disk.
type SSHAuth struct {
	// Key is an OpenSSH private key, not protected by a passphrase.
	Key string
}

func (SSHAuth) kind() string { return "ssh" }

func (a SSHAuth) String() string { return "SSHAuth{Key: " + redacted + "}" }

func (a SSHAuth) GoString() string { return a.String() }

func (a SSHAuth) Format(f fmt.State, verb rune) { formatRedacted(f, verb, a.String()) }

func (a SSHAuth) LogValue() slog.Value { return slog.GroupValue(slog.String("key", redacted)) }

// formatRedacted writes s, which holds no secret, whatever the verb.
func formatRedacted(f fmt.State, verb rune, s string) {
	if verb == 'q' {
		s = fmt.Sprintf("%q", s)
	}
	_, _ = f.Write([]byte(s))
}

// normalizeAuth turns a pointer to an Auth into its value, so the rest of the module only sees HTTPSAuth or SSHAuth
// values, or nil.
func normalizeAuth(auth Auth) Auth {
	switch a := auth.(type) {
	case *HTTPSAuth:
		if a == nil {
			return nil
		}
		return *a
	case *SSHAuth:
		if a == nil {
			return nil
		}
		return *a
	default:
		return auth
	}
}

// basicAuthHeader is the `Authorization` header git sends for HTTPS basic auth.
func basicAuthHeader(user, pass string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}
