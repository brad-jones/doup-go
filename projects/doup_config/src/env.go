package src

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// Env vars become a nested value the same way .NET's configuration reads them: the prefix and a single `_`, then a
// path whose segments are separated by `__`. eg: with the prefix `APP`:
//
//	APP_GIT_BACKEND=x       -> {"git_backend": "x"}
//	APP_FOO__BAR=baz        -> {"foo": {"bar": "baz"}}
//	APP_LIST__0=a           -> {"list": ["a"]}
//	APP_LIST__1__KEY_PATH=x -> {"list": [null, {"key_path": "x"}]}
//
// A single `_` is always part of a key, so keys may contain `_` at any depth. Values are always strings & names are
// lowercased. A segment that is empty, or starts or ends with `_`, is an InvalidEnvVarError rather than being guessed
// at, eg: `APP__X`, `APP_X___Y` or `APP_X__`.

// maxArrayIndex caps numeric segments, larger ones are plain object keys, so a stray `FOO_999999999=x` can't make us
// allocate a gigantic array.
const maxArrayIndex = 65_535

const envSeparator = "__"

// segment of an env var path: a key, or an index when idx >= 0.
type segment struct {
	key string
	idx int
}

// environ is a list of `KEY=VALUE` pairs, as from os.Environ.
type environ []string

func (e environ) pairs() [][2]string {
	pairs := make([][2]string, 0, len(e))
	for _, kv := range e {
		if k, v, ok := strings.Cut(kv, "="); ok {
			pairs = append(pairs, [2]string{k, v})
		}
	}
	return pairs
}

// lookup returns the value of the last var named name, like os.LookupEnv.
func (e environ) lookup(name string) (string, bool) {
	for i := len(e) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(e[i], "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

func processEnviron() environ {
	return os.Environ()
}

// layeredEnvValue builds a value from the vars starting with `<prefix>_`, then, if scope is not empty, merges the vars
// starting with `<scope>_` over the top, eg: prefix `DOUP_REPO` with scope `DOUP_REPO_0`.
//
// Vars that look like a scope (`<prefix>_<n>_...`) are left out of the prefix layer, as no config's top-level key is
// a number; this frees `<prefix>_<n>` up for use as a scope.
func layeredEnvValue(env environ, prefix, scope string) (any, error) {
	pairs := env.pairs()
	needle := envNeedle(prefix)
	base := slices.DeleteFunc(slices.Clone(pairs), func(kv [2]string) bool {
		rest, ok := strings.CutPrefix(kv[0], needle)
		return ok && isScoped(rest)
	})
	value, err := envValue(base, prefix)
	if err != nil {
		return nil, err
	}
	if scope != "" {
		scoped, err := envValue(pairs, scope)
		if err != nil {
			return nil, err
		}
		value = mergeValues(value, scoped)
	}
	return value, nil
}

func envNeedle(prefix string) string {
	return strings.TrimRight(prefix, "_") + "_"
}

// isScoped reports whether rest (what follows `<prefix>_`) is `<n>` or starts `<n>_`, eg: `0_PLATFORM__USE`.
func isScoped(rest string) bool {
	first, _, _ := strings.Cut(rest, "_")
	return isDigits(first)
}

// envValue is layeredEnvValue without a scope.
func envValue(pairs [][2]string, prefix string) (any, error) {
	needle := envNeedle(prefix)
	matched := slices.DeleteFunc(slices.Clone(pairs), func(kv [2]string) bool {
		return !strings.HasPrefix(kv[0], needle)
	})
	// Sorted so the output is deterministic, as env order is arbitrary.
	slices.SortFunc(matched, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })

	var root any
	for _, kv := range matched {
		path, ok := parseEnvPath(kv[0][len(needle):])
		if !ok {
			return nil, &InvalidEnvVarError{Name: kv[0]}
		}
		root = insertValue(root, path, kv[1])
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, nil
}

// parseEnvPath splits what follows `<prefix>_` into segments, false if any is invalid.
func parseEnvPath(text string) ([]segment, bool) {
	parts := strings.Split(text, envSeparator)
	path := make([]segment, len(parts))
	for i, part := range parts {
		if part == "" || strings.HasPrefix(part, "_") || strings.HasSuffix(part, "_") {
			return nil, false
		}
		if idx, err := strconv.Atoi(part); err == nil && isDigits(part) && idx <= maxArrayIndex {
			path[i] = segment{idx: idx}
		} else {
			path[i] = segment{key: strings.ToLower(part), idx: -1}
		}
	}
	return path, true
}

// insertValue walks path from node, creating objects & arrays as needed, and returns the updated node. A node of the
// wrong shape (eg: a string where an object is needed) is replaced; as vars are processed in sorted order, the result
// is deterministic.
func insertValue(node any, path []segment, leaf string) any {
	if len(path) == 0 {
		return leaf
	}
	seg, rest := path[0], path[1:]
	if seg.idx < 0 {
		object, ok := node.(map[string]any)
		if !ok {
			object = map[string]any{}
		}
		object[seg.key] = insertValue(object[seg.key], rest, leaf)
		return object
	}
	array, _ := node.([]any)
	if len(array) <= seg.idx {
		array = append(array, make([]any, seg.idx+1-len(array))...)
	}
	array[seg.idx] = insertValue(array[seg.idx], rest, leaf)
	return array
}

// mergeValues overlays over onto base and returns the result. Objects merge by key and arrays by index; a nil in over
// means "no override" (sparse array padding), anything else replaces.
func mergeValues(base, over any) any {
	switch over := over.(type) {
	case nil:
		return base
	case map[string]any:
		if base, ok := base.(map[string]any); ok {
			for key, value := range over {
				base[key] = mergeValues(base[key], value)
			}
			return base
		}
	case []any:
		if base, ok := base.([]any); ok {
			for i, value := range over {
				if i < len(base) {
					base[i] = mergeValues(base[i], value)
				} else {
					base = append(base, value)
				}
			}
			return base
		}
	}
	return over
}

func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, b := range []byte(text) {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}
