package src

import (
	"net/url"
	"strconv"
	"strings"
)

// Scheme is whether a request is sent over TLS.
type Scheme string

const (
	SchemeHTTP  Scheme = "http"
	SchemeHTTPS Scheme = "https"
)

// DefaultPort is 80 for http & 443 for https.
func (s Scheme) DefaultPort() uint16 {
	if s == SchemeHTTPS {
		return 443
	}
	return 80
}

// Target is where a request is going.
type Target struct {
	Scheme Scheme
	// Host is lower case, without IPv6 brackets or a trailing dot.
	Host string
	Port uint16
}

// NewTarget normalizes host, see NormalizeHost.
func NewTarget(scheme Scheme, host string, port uint16) Target {
	return Target{Scheme: scheme, Host: NormalizeHost(host), Port: port}
}

// TargetFromURL is the target of an absolute URL, eg: `https://example.com/a`. False for any other scheme, or no host.
func TargetFromURL(u *url.URL) (Target, bool) {
	scheme := Scheme(strings.ToLower(u.Scheme))
	if scheme != SchemeHTTP && scheme != SchemeHTTPS {
		return Target{}, false
	}
	host := u.Hostname()
	if host == "" {
		return Target{}, false
	}
	port := scheme.DefaultPort()
	if text := u.Port(); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 16)
		if err != nil || parsed == 0 {
			return Target{}, false
		}
		port = uint16(parsed)
	}
	return NewTarget(scheme, host, port), true
}

// Authority is `host[:port]`, the port only when it isn't the scheme's default. An IPv6 host is put in brackets.
func (t Target) Authority() string {
	host := t.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if t.Port == t.Scheme.DefaultPort() {
		return host
	}
	return host + ":" + strconv.Itoa(int(t.Port))
}

// URL is the absolute URL of pathAndQuery at this target.
func (t Target) URL(pathAndQuery string) string {
	return string(t.Scheme) + "://" + t.Authority() + pathAndQuery
}

func (t Target) String() string {
	return t.URL("")
}
