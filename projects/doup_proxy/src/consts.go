package src

import "strconv"

// Version is the proxy's version, which is also the tag of its image. Set at build time with
// `-ldflags "-X github.com/brad-jones/doup-go/projects/doup_proxy/src.Version=..."`.
var Version = "dev"

const (
	// ProxyPort is the port the proxy listens on.
	ProxyPort uint16 = 3128

	// ProxyAlias is the name a plugin container reaches its proxy by.
	ProxyAlias = "doup-proxy"

	// CacheDir is where the sidecar proxy keeps its response cache, the host's cache dir is mounted here.
	CacheDir = "/cache"

	// CACertPath is where the proxy's CA certificate is put in the containers behind it.
	CACertPath = "/etc/doup/ca.pem"
)

// EnvVar is an environment variable to set in a container.
type EnvVar struct {
	Name  string
	Value string
}

// ProxyEnv points a container behind the proxy at it & its CA. Only the generic variables are set (curl & git being
// near universal), a plugin passes on whatever else the tools it runs need, eg: `CARGO_HTTP_CAINFO`.
func ProxyEnv() []EnvVar {
	url := "http://" + ProxyAlias + ":" + strconv.Itoa(int(ProxyPort))
	return []EnvVar{
		{"HTTP_PROXY", url},
		{"HTTPS_PROXY", url},
		{"http_proxy", url},
		{"https_proxy", url},
		{"NO_PROXY", ""},
		{"no_proxy", ""},
		{"SSL_CERT_FILE", CACertPath},
		{"NODE_EXTRA_CA_CERTS", CACertPath},
		{"CURL_CA_BUNDLE", CACertPath},
		{"GIT_SSL_CAINFO", CACertPath},
		{"REQUESTS_CA_BUNDLE", CACertPath},
	}
}
