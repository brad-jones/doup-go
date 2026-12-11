package src

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNoCacheDir is returned when no cache dir was given & the OS has none, see DefaultCacheDir.
var ErrNoCacheDir = errors.New("doupwkg: there is no cache dir, set " + CacheDirEnv)

// ErrPackageNotFound is wrapped by a ResolveError or DownloadError when the registry doesn't have the package (or
// version) at all.
var ErrPackageNotFound = errors.New("the package was not found")

// InvalidReferenceError is returned when a Package's name (eg: `doup:ecosystem-plugin-cargo`) or registry is invalid.
type InvalidReferenceError struct {
	Package string
	Err     error
}

func (e *InvalidReferenceError) Error() string {
	return fmt.Sprintf("%s is not a valid package reference: %v", e.Package, e.Err)
}

func (e *InvalidReferenceError) Unwrap() error { return e.Err }

// NoMatchingVersionError is returned by Lock when no published version matches the requirement.
type NoMatchingVersionError struct {
	Package string
	// Available is every version that isn't yanked, in ascending order.
	Available []string
}

func (e *NoMatchingVersionError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("no published version of %s matches, none were found", e.Package)
	}
	return fmt.Sprintf("no published version of %s matches, found: %s", e.Package, strings.Join(e.Available, ", "))
}

// RegistryConfigError is returned when the registry of a package can't be worked out: the wkg config can't be loaded,
// has no registry for the package or is invalid for it.
type RegistryConfigError struct {
	Package string
	Err     error
}

func (e *RegistryConfigError) Error() string {
	return fmt.Sprintf("failed to find the registry of %s: %v", e.Package, e.Err)
}

func (e *RegistryConfigError) Unwrap() error { return e.Err }

// ResolveError is returned when the registry fails to list a package's versions or describe a release.
type ResolveError struct {
	Package string
	Err     error
}

func (e *ResolveError) Error() string {
	return fmt.Sprintf("failed to resolve %s: %v", e.Package, e.Err)
}

func (e *ResolveError) Unwrap() error { return e.Err }

// DownloadError is returned when a package can't be downloaded, or its content doesn't match its digest or size.
type DownloadError struct {
	Package string
	Err     error
}

func (e *DownloadError) Error() string {
	return fmt.Sprintf("failed to download %s: %v", e.Package, e.Err)
}

func (e *DownloadError) Unwrap() error { return e.Err }

// InvalidDigestError is returned by Fetch when a Release's Digest isn't `sha256:<64 lower case hex digits>`.
type InvalidDigestError struct {
	Package string
	Digest  string
}

func (e *InvalidDigestError) Error() string {
	return fmt.Sprintf("the digest %q of %s is not sha256:<hex>", e.Digest, e.Package)
}

// InvalidConfigError is returned when a wkg config can't be read or is invalid.
type InvalidConfigError struct {
	// Path is the config file, empty when it wasn't read from one.
	Path string
	Err  error
}

func (e *InvalidConfigError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("invalid wkg config: %v", e.Err)
	}
	return fmt.Sprintf("invalid wkg config %s: %v", e.Path, e.Err)
}

func (e *InvalidConfigError) Unwrap() error { return e.Err }

// CacheError is returned when the package cache can't be read or written.
type CacheError struct {
	// Path is the cache's root dir.
	Path string
	Err  error
}

func (e *CacheError) Error() string {
	return fmt.Sprintf("the package cache %s failed: %v", e.Path, e.Err)
}

func (e *CacheError) Unwrap() error { return e.Err }
