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
// & every function of the world, all of them async (WASI 0.3) or all of them sync (WASI 0.2).
func detectFlavour(wasm []byte, world worldSpec) (flavour, error) {
	pkg, err := wit.FromComponent(wasm)
	if err != nil {
		return 0, fmt.Errorf("not a WebAssembly component: %w", err)
	}
	if len(pkg.Worlds) == 0 {
		return 0, errors.New("the component has no world")
	}
	exports := map[string]bool{}
	for _, item := range pkg.Worlds[0].Exports {
		if item.Func == nil {
			continue
		}
		signature, err := item.Func.Signature(nil)
		if err != nil {
			return 0, fmt.Errorf("export '%s': %w", item.Name, err)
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
		return 0, fmt.Errorf("not a doup %s plugin, it doesn't export '%s'", world.name, strings.Join(missing, "', '"))
	}
	if exports["configure"] {
		return 0, errors.New("its 'configure' export must not be async")
	}
	async := exports[world.exports[0]]
	if i := slices.IndexFunc(world.exports, func(name string) bool { return exports[name] != async }); i >= 0 {
		return 0, fmt.Errorf(
			"its exports must all be async (WASI 0.3) or all sync (WASI 0.2), '%s' isn't",
			world.exports[i],
		)
	}
	if async {
		return flavourP3, nil
	}
	return flavourP2, nil
}

// module is a plugin's compiled & checked wasm module.
type module struct {
	ResolvedModule
	wasm    []byte
	flavour flavour
}

// loadModule reads resolved's module & checks it's a plugin of world, failing with a *LoadError.
func loadModule(resolved ResolvedModule, world worldSpec) (*module, error) {
	wasm, err := os.ReadFile(resolved.Path)
	if err != nil {
		return nil, &LoadError{Path: resolved.Path, Err: err}
	}
	flavour, err := detectFlavour(wasm, world)
	if err != nil {
		return nil, &LoadError{Path: resolved.Path, Err: err}
	}
	if resolved.Digest == "" {
		resolved.Digest = digestOf(wasm)
	}
	return &module{ResolvedModule: resolved, wasm: wasm, flavour: flavour}, nil
}

// digestOf is the `sha256:<hex>` digest of content.
func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}
