package src

import "path/filepath"

// policy is what a session's guest is granted, once its `configure` has returned: its WASI context (stdio & the dirs
// mounted into it) plus the capabilities beyond WASI. The zero value grants nothing.
type policy struct {
	// stdio is whether the guest's stdout & stderr reach the host's.
	stdio bool

	// http is how the guest's outbound wasi:http requests are sent.
	http httpPolicy

	// containers, when not nil, permits host-api.run.
	containers *containerPolicy

	// mounts are the host dirs mounted into the guest.
	mounts []mount
}

// mount is a host dir mounted into a guest.
type mount struct {
	host     string
	guest    string
	readOnly bool
}

// withMount is p with dir mounted at guest, its own copy of the mounts.
func (p policy) withMount(dir, guest string, readOnly bool) policy {
	p.mounts = append(
		append([]mount(nil), p.mounts...),
		mount{host: filepath.Clean(dir), guest: guest, readOnly: readOnly},
	)
	return p
}

// withHTTP is p sending requests with http.
func (p policy) withHTTP(http httpPolicy) policy {
	p.http = http
	return p
}

// withContainers is p permitting host-api.run, with containers.
func (p policy) withContainers(containers *containerPolicy) policy {
	p.containers = containers
	return p
}
