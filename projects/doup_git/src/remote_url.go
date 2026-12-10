package src

import (
	"net"
	"net/url"
	"strings"
)

// remoteKind is the transport git would use to reach a remote.
type remoteKind int

const (
	// remoteOther is a local path, `file://` or `git://`.
	remoteOther remoteKind = iota
	remoteHTTP
	remoteSSH
)

// remoteURL is a remote URL classified by its transport.
type remoteURL struct {
	kind remoteKind
	// http is set for remoteHTTP.
	http *url.URL
}

// parseRemoteURL classifies raw the way git does: `scheme://`, then scp-like `host:path`, then a path.
func parseRemoteURL(raw string) (remoteURL, error) {
	invalid := &InvalidURLError{URL: RedactURL(raw)}
	if strings.TrimSpace(raw) == "" {
		return remoteURL{}, invalid
	}
	if scheme, _, ok := strings.Cut(raw, "://"); ok {
		switch strings.ToLower(scheme) {
		case "http", "https":
			parsed, err := url.Parse(raw)
			if err != nil || parsed.Hostname() == "" {
				return remoteURL{}, invalid
			}
			return remoteURL{kind: remoteHTTP, http: parsed}, nil
		case "ssh", "git+ssh", "ssh+git":
			return remoteURL{kind: remoteSSH}, nil
		case "git", "file":
			return remoteURL{kind: remoteOther}, nil
		default:
			return remoteURL{}, invalid
		}
	}
	if isSCPLike(raw) {
		return remoteURL{kind: remoteSSH}, nil
	}
	return remoteURL{kind: remoteOther}, nil
}

// extraHeaderKey is the config key git reads an extra HTTP header from for this remote's origin, eg:
// `http.https://github.com/.extraheader`. Empty for a remote that is not HTTP(S).
func (r remoteURL) extraHeaderKey() string {
	if r.kind != remoteHTTP {
		return ""
	}
	scheme := strings.ToLower(r.http.Scheme)
	host := strings.ToLower(r.http.Hostname())
	switch port := r.http.Port(); {
	case port != "" && port != defaultPorts[scheme]:
		host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	return "http." + scheme + "://" + host + "/.extraheader"
}

var defaultPorts = map[string]string{"http": "80", "https": "443"}

// isLocalRelative reports whether raw is a relative local path, which git resolves against a dir.
func isLocalRelative(raw string, isAbs func(string) bool) bool {
	remote, err := parseRemoteURL(raw)
	return err == nil && remote.kind == remoteOther && !strings.Contains(raw, "://") && !isAbs(raw)
}

// isSCPLike reports whether git treats url as scp-like ssh, `[user@]host:path`: when its first colon comes before any
// slash & isn't a drive letter.
func isSCPLike(raw string) bool {
	colon := strings.IndexByte(raw, ':')
	if colon < 0 {
		return false
	}
	isDriveLetter := colon == 1 && isASCIILetter(raw[0])
	return !isDriveLetter && !strings.Contains(raw[:colon], "/")
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// SameRepo reports whether two remote URLs name the same repo, whatever the transport.
//
// HTTP(S) & SSH URLs (scp-like included) are compared by host (ignoring case) & path, so the user, port & scheme
// never matter: `git@github.com:a/b.git`, `ssh://git@github.com/a/b` & `https://github.com/a/b.git` are the same
// repo. Any other URL (eg: a local path) is compared as is. Either way a trailing `/` or `.git` is ignored.
func SameRepo(a, b string) bool {
	locationA, okA := ParseRemoteLocation(a)
	locationB, okB := ParseRemoteLocation(b)
	switch {
	case okA && okB:
		return locationA == locationB
	case !okA && !okB:
		return trimRepoPath(a) == trimRepoPath(b)
	default:
		return false
	}
}

// RemoteLocation is where an HTTP(S) or SSH remote URL points, whatever the transport, see ParseRemoteLocation.
type RemoteLocation struct {
	// Host is lowercased, without any user or port, eg: `github.com`.
	Host string

	// Path is the repo's path on the host, without a leading or trailing `/` or a trailing `.git`, eg:
	// `brad-jones/doup`.
	Path string
}

// ParseRemoteLocation gives the host & path of an HTTP(S) or SSH remote URL (scp-like included), so
// `git@github.com:a/b.git`, `ssh://git@github.com/a/b` & `https://github.com/a/b.git` all give `github.com` & `a/b`.
// False for any other URL, eg: a local path.
func ParseRemoteLocation(raw string) (RemoteLocation, bool) {
	remote, err := parseRemoteURL(raw)
	if err != nil {
		return RemoteLocation{}, false
	}
	var host, path string
	switch {
	case remote.kind == remoteHTTP:
		host, path = remote.http.Hostname(), remote.http.Path
	case remote.kind == remoteSSH && strings.Contains(raw, "://"):
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			return RemoteLocation{}, false
		}
		host, path = parsed.Hostname(), parsed.Path
	case remote.kind == remoteSSH:
		userHost, rest, _ := strings.Cut(raw, ":")
		host, path = userHost[strings.LastIndexByte(userHost, '@')+1:], rest
	default:
		return RemoteLocation{}, false
	}
	return RemoteLocation{Host: strings.ToLower(host), Path: trimRepoPath(strings.TrimLeft(path, "/"))}, true
}

func trimRepoPath(path string) string {
	path = strings.TrimRight(path, "/")
	return strings.TrimSuffix(path, ".git")
}

// RedactURL strips any password from a remote URL so it is safe to display. URLs without one, including scp-like
// ones & local paths, are returned unchanged.
func RedactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return raw
	}
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return raw
	}
	parsed.User = url.User(parsed.User.Username())
	return parsed.String()
}
