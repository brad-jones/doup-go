package src

// Version is the host's version: what `host-api.host-version` reports (as `host-<version>`) & the tag of the proxy
// image plugins' containers get by default. Set at build time with
// `-ldflags "-X github.com/brad-jones/doup-go/projects/doup_host/src.Version=..."`.
var Version = "0.1.0"
