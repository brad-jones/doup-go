package src

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/samyfodil/wazy/component/wit"
)

// flavour is which WASI a plugin targets: the async contract (plugin.wit) or its sync twin (sync/plugin.wit).
type flavour int

const (
	// flavourP3 is WASI 0.3: async exports & host-api.run.
	flavourP3 flavour = iota + 1

	// flavourP2 is WASI 0.2: every export & host-api.run is sync.
	flavourP2
)

func (f flavour) String() string {
	if f == flavourP2 {
		return "WASI 0.2"
	}
	return "WASI 0.3"
}

// worldSpec is a plugin world's exports, `configure` aside.
type worldSpec struct {
	name    string
	exports []string
}

var (
	ecosystemWorld = worldSpec{
		name:    "ecosystem",
		exports: []string{"discover-deps", "lookup-versions", "fetch-release-notes", "apply-updates"},
	}
	platformWorld = worldSpec{
		name:    "platform",
		exports: []string{"create-pr", "update-pr", "close-pr", "list-open-prs", "list-closed-prs", "inspect-branches"},
	}
)

// detectFlavour is the flavour of the component wasm, which must be a plugin of world: it exports a sync `configure`
// & every function of the world, all of them async (WASI 0.3) or all of them sync (WASI 0.2). wasiP2 is whether it
// imports any WASI 0.2 interface, which a WASI 0.3 plugin may too (see module.wasiP2).
func detectFlavour(wasm []byte, world worldSpec) (f flavour, wasiP2 bool, err error) {
	pkg, err := wit.FromComponent(wasm)
	if err != nil {
		return 0, false, fmt.Errorf("not a WebAssembly component: %w", err)
	}
	if len(pkg.Worlds) == 0 {
		return 0, false, errors.New("the component has no world")
	}
	for _, item := range pkg.Worlds[0].Imports {
		if strings.HasPrefix(item.Name, "wasi:") && strings.Contains(item.Name, "@0.2.") {
			wasiP2 = true
		}
	}
	exports := map[string]bool{}
	for _, item := range pkg.Worlds[0].Exports {
		if item.Func == nil {
			continue
		}
		signature, err := item.Func.Signature(nil)
		if err != nil {
			return 0, false, fmt.Errorf("export '%s': %w", item.Name, err)
		}
		exports[item.Name] = signature.Desc.Async
	}

	var missing []string
	for _, name := range append([]string{"configure"}, world.exports...) {
		if _, ok := exports[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return 0, false, fmt.Errorf(
			"not a doup %s plugin, it doesn't export '%s'", world.name, strings.Join(missing, "', '"),
		)
	}
	if exports["configure"] {
		return 0, false, errors.New("its 'configure' export must not be async")
	}
	async := exports[world.exports[0]]
	if i := slices.IndexFunc(world.exports, func(name string) bool { return exports[name] != async }); i >= 0 {
		return 0, false, fmt.Errorf(
			"its exports must all be async (WASI 0.3) or all sync (WASI 0.2), '%s' isn't",
			world.exports[i],
		)
	}
	if async {
		return flavourP3, wasiP2, nil
	}
	return flavourP2, wasiP2, nil
}

// module is a plugin's compiled & checked wasm module.
type module struct {
	ResolvedModule
	wasm    []byte
	flavour flavour

	// wasiP2 is whether the module imports WASI 0.2. A WASI 0.3 plugin built with componentize-go does: its exports
	// are async (0.3) but Go's runtime does its own I/O (stdio, files, clocks...) through the WASI 0.1 (preview1)
	// adapter, which imports WASI 0.2. Such a plugin gets both.
	wasiP2 bool
}

// loadModule reads resolved's module & checks it's a plugin of world, failing with a *LoadError.
func loadModule(resolved ResolvedModule, world worldSpec) (*module, error) {
	wasm, err := os.ReadFile(resolved.Path)
	if err != nil {
		return nil, &LoadError{Path: resolved.Path, Err: err}
	}
	flavour, wasiP2, err := detectFlavour(wasm, world)
	if err != nil {
		return nil, &LoadError{Path: resolved.Path, Err: err}
	}
	if resolved.Digest == "" {
		resolved.Digest = digestOf(wasm)
	}
	return &module{ResolvedModule: resolved, wasm: wasm, flavour: flavour, wasiP2: wasiP2}, nil
}

// digestOf is the `sha256:<hex>` digest of content.
func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}
