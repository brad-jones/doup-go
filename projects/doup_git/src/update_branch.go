package src

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// BranchPrefix starts every branch doup creates; a branch without it is never touched by doup.
const BranchPrefix = "doup/"

// maxSegmentLen truncates longer segments, keeping well clear of the 255 byte file name limit most file systems
// impose on loose refs.
const maxSegmentLen = 100

// hashBytes is how many bytes of the SHA-256 digest are kept, rendered as twice as many hex chars.
const hashBytes = 4

// UpdateBranch names the branch a dependency update is pushed to. String renders it as
// `doup/<plugin>/<next|latest>/<dependency>-<hash>`, always a valid branch name:
//
//   - `<hash>` is a short SHA-256 of the dependency's identity: Plugin, Dependency & Registry. It alone keeps distinct
//     dependencies on distinct branches.
//   - `<plugin>` & `<dependency>` are just for humans, sanitised with git's own rules (lossy, which the hash makes
//     safe) & with `/` replaced by `-`.
//   - Every branch is exactly this deep, as git refuses a branch that is the "directory" of another (eg:
//     `doup/go/next/a/b` vs `doup/go/next/a/b/v2`).
type UpdateBranch struct {
	// Plugin is the version independent name of the plugin that found the dependency, ie: DoupRepoPlugin.Name() from
	// doup_config, so moving a wasm module or bumping a package version keeps the branch.
	Plugin string

	// Dependency is the dependency's name.
	Dependency string

	// Registry is the dependency's registry, empty for its ecosystem's default.
	Registry string

	// Latest is set when updating to the latest (likely breaking) version rather than the next one, which gets a
	// branch of its own.
	Latest bool
}

func (b UpdateBranch) String() string {
	kind := "next"
	if b.Latest {
		kind = "latest"
	}
	return BranchPrefix + branchSegment(b.Plugin) + "/" + kind + "/" + branchSegment(b.Dependency) + "-" + b.hash()
}

// hash is a short, stable hash of the dependency's identity, its parts NUL separated so they can't run into each
// other.
func (b UpdateBranch) hash() string {
	hash := sha256.New()
	hash.Write([]byte(b.Plugin))
	hash.Write([]byte{0})
	hash.Write([]byte(b.Dependency))
	if b.Registry != "" {
		hash.Write([]byte{0})
		hash.Write([]byte(b.Registry))
	}
	return hex.EncodeToString(hash.Sum(nil)[:hashBytes])
}

// branchSegment turns value into a single, nonempty, valid ref component.
func branchSegment(value string) string {
	segment := sanitizeRefName(strings.ReplaceAll(value, "/", "-"))
	if len(segment) <= maxSegmentLen {
		return segment
	}
	end := maxSegmentLen
	for end > 0 && !utf8.RuneStart(segment[end]) {
		end--
	}
	// Again, as truncating may leave the segment ending in `.` or `.lock`.
	return sanitizeRefName(segment[:end])
}

// sanitizeRefName makes name a valid partial ref name, replacing (or dropping) what git refuses, like gix-validate's
// `reference::name_partial_or_sanitize`. It only ever replaces or drops ASCII bytes, so valid UTF-8 stays valid.
func sanitizeRefName(name string) string {
	in := []byte(name)
	out := make([]byte, 0, len(in))
	trimLockSuffixes := func() {
		for bytes.HasSuffix(out, []byte(".lock")) {
			out = out[:len(out)-len(".lock")]
		}
	}

	var previous byte
	componentStart, componentEnd := 0, 0
	for pos, b := range in {
		switch {
		case b == '\\' || b == '^' || b == ':' || b == '[' || b == '?' || b == ' ' || b == '~' || b == '*' ||
			b <= 0x1f || b == 0x7f:
			out = append(out, '-')
		case b == '.' && previous == '.':
		case b == '.' && previous == '/':
			out = append(out, '-')
		case b == '{' && previous == '@':
			out = append(out, '-')
		case b == '/' && previous == '/':
		default:
			if b == '/' {
				componentStart, componentEnd = componentEnd, pos
				if bytes.HasSuffix(in[componentStart:componentEnd], []byte(".lock")) {
					trimLockSuffixes()
				}
			}
			if pos == 0 && b == '.' {
				out = append(out, '-')
			} else {
				out = append(out, b)
			}
			if pos == len(in)-1 && bytes.HasSuffix(in[componentEnd+1:], []byte(".lock")) {
				trimLockSuffixes()
			}
		}
		previous = b
	}

	out = bytes.Trim(out, "/")
	if len(out) > 0 && out[0] == '.' {
		out[0] = '-'
	}
	if len(out) > 0 && out[len(out)-1] == '.' {
		out[len(out)-1] = '-'
	}
	if string(out) == "@" || len(out) == 0 {
		return "-"
	}
	return string(out)
}
