package src

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	doupconfig "github.com/brad-jones/doup-go/projects/doup_config"
	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// ResolvedModule is a plugin's wasm module, as found by ModuleResolver.Resolve.
type ResolvedModule struct {
	// Path is where the module is on disk.
	Path string

	// Digest is the `sha256:<hex>` digest of the module's content: identifies exactly what runs, whether it came from
	// a package (its locked digest) or a path (the hash of the file).
	Digest string
}

// ModuleResolver finds the wasm module of a plugin:
//
//   - A module path (`use` ending in `.wasm`) is used as is when absolute, a relative one is looked for in the
//     current dir & then each of the search dirs, in order.
//   - A package reference is looked up in the lock file & the exact release it pins is downloaded (or taken from the
//     cache) with doup_wkg. A package missing from the lock file is an error, so what runs is always what was locked.
//
// It's safe for concurrent use.
type ModuleResolver struct {
	packages   *doupwkg.Client
	searchDirs []string
	lock       *doupconfig.DoupLockFile
	lockFile   string
}

// NewModuleResolver resolves packages with packages (a default doup_wkg client when nil) & relative module paths in
// the current dir then searchDirs. Its lock file is empty, see WithLock.
func NewModuleResolver(packages *doupwkg.Client, searchDirs ...string) *ModuleResolver {
	if packages == nil {
		packages = doupwkg.NewClient(doupwkg.Options{})
	}
	return &ModuleResolver{packages: packages, searchDirs: searchDirs, lockFile: doupconfig.LockFileName}
}

// WithLock is the resolver resolving packages with lock, loaded from lockFile (named in errors).
func (r *ModuleResolver) WithLock(lock *doupconfig.DoupLockFile, lockFile string) *ModuleResolver {
	resolver := *r
	resolver.lock, resolver.lockFile = lock, lockFile
	return &resolver
}

// Resolve finds plugin's wasm module. It fails with a *NotFoundError for a module that doesn't exist, a
// *NotLockedError for a package that isn't locked, an *InvalidReferenceError or a *PackageError (wrapping doup_wkg's
// error) when a package can't be downloaded.
func (r *ModuleResolver) Resolve(ctx context.Context, plugin doupconfig.DoupRepoPlugin) (ResolvedModule, error) {
	reference, err := plugin.Reference()
	if err != nil {
		return ResolvedModule{}, &InvalidReferenceError{Plugin: plugin.Use, Err: err}
	}
	if reference.Package == nil {
		path, err := r.findModule(plugin.Use, reference.ModulePath)
		if err != nil {
			return ResolvedModule{}, err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return ResolvedModule{}, &LoadError{Path: path, Err: err}
		}
		return ResolvedModule{Path: path, Digest: digestOf(content)}, nil
	}

	spec := *reference.Package
	var locked *doupconfig.LockedVersion
	if r.lock != nil {
		locked = r.lock.Find(spec)
	}
	if locked == nil {
		return ResolvedModule{}, &NotLockedError{Plugin: plugin.Use, LockFile: r.lockFile}
	}
	// The download is verified against the locked digest & size, so there's no need to hash it again.
	path, err := r.packages.Fetch(
		ctx,
		doupwkg.Package{Name: spec.Name, Requirement: spec.Requirement, Registry: spec.Registry},
		doupwkg.Release{Version: locked.Version, Digest: locked.Digest, Size: locked.Size},
	)
	if err != nil {
		return ResolvedModule{}, &PackageError{Plugin: plugin.Use, Err: err}
	}
	return ResolvedModule{Path: path, Digest: locked.Digest}, nil
}

// findModule finds the module at path, failing with a *NotFoundError naming everywhere it looked.
func (r *ModuleResolver) findModule(plugin, path string) (string, error) {
	if filepath.IsAbs(path) {
		if isFile(path) {
			return path, nil
		}
		return "", &NotFoundError{Plugin: plugin, Searched: []string{path}}
	}

	var searched []string
	if cwd, err := os.Getwd(); err == nil {
		searched = append(searched, filepath.Join(cwd, path))
	}
	for _, dir := range r.searchDirs {
		if candidate := filepath.Join(dir, path); !slices.Contains(searched, candidate) {
			searched = append(searched, candidate)
		}
	}
	for _, candidate := range searched {
		if isFile(candidate) {
			return candidate, nil
		}
	}
	return "", &NotFoundError{Plugin: plugin, Searched: searched}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
