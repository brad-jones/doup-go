package src

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// Package is a package to resolve, from a plugin's `use` (eg: `doup:ecosystem-plugin-cargo@^0.1`) & `registry`.
type Package struct {
	// Name is `namespace:name`, eg: `doup:ecosystem-plugin-cargo`.
	Name string

	// Requirement is the versions that may be used, with Masterminds/semver semantics. nil means any version.
	Requirement *semver.Constraints

	// Registry overrides where the package comes from, ignoring every namespace mapping of the config:
	//
	//   - `host/prefix`: an OCI registry at host, with packages at `<prefix>/<namespace>/<name>`.
	//   - `host`: a wasm-pkg registry, whose metadata is fetched from it, falling back to an OCI registry at host.
	Registry string
}

// String is `name@requirement`, plus ` (from registry)` when it has one, as doup_config's PackageSpec.
func (p Package) String() string {
	requirement := "*"
	if p.Requirement != nil {
		requirement = p.Requirement.String()
	}
	text := p.Name + "@" + requirement
	if p.Registry != "" {
		text += " (from " + p.Registry + ")"
	}
	return text
}

// Release is what a requirement resolved to, ie: what a lock file records.
type Release struct {
	Version *semver.Version

	// Digest is the digest of the content, `sha256:<hex>`.
	Digest string

	// Size is the size of the content in bytes.
	Size uint64
}

// packageName is a parsed Package.Name.
type packageName struct {
	namespace string
	name      string
}

func (n packageName) String() string {
	return n.namespace + ":" + n.name
}

// parsePackageName parses `namespace:name`, both being kebab case labels as the component model has them.
func parsePackageName(text string) (packageName, error) {
	namespace, name, ok := strings.Cut(text, ":")
	if !ok {
		return packageName{}, errors.New("it must be namespace:name")
	}
	if err := validateLabel(namespace); err != nil {
		return packageName{}, fmt.Errorf("its namespace %q is invalid: %w", namespace, err)
	}
	if err := validateLabel(name); err != nil {
		return packageName{}, fmt.Errorf("its name %q is invalid: %w", name, err)
	}
	return packageName{namespace: namespace, name: name}, nil
}

// validateLabel checks label is a component model kebab case label, eg: `ecosystem-plugin-cargo`.
func validateLabel(label string) error {
	if label == "" {
		return errors.New("labels may not be empty")
	}
	for word := range strings.SplitSeq(label, "-") {
		if word == "" {
			return errors.New("dash separated words may not be empty")
		}
		if word[0] < 'a' || word[0] > 'z' {
			return errors.New("dash separated words must begin with a lower case ASCII letter")
		}
		for _, c := range word {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
				return errors.New("dash separated words may only contain lower case ASCII letters & digits")
			}
		}
	}
	return nil
}

// digest is a parsed `sha256:<hex>` content digest.
type digest struct {
	hex string
}

func (d digest) String() string {
	return "sha256:" + d.hex
}

// parseDigest parses `sha256:<64 lower case hex digits>`, the only digest wkg (& the cache) supports.
func parseDigest(text string) (digest, error) {
	value, ok := strings.CutPrefix(text, "sha256:")
	if !ok {
		return digest{}, errors.New("only sha256 digests are supported")
	}
	if len(value) != 64 || strings.ToLower(value) != value {
		return digest{}, errors.New("a sha256 digest is 64 lower case hex digits")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return digest{}, errors.New("a sha256 digest is 64 lower case hex digits")
	}
	return digest{hex: value}, nil
}
