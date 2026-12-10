package src

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// String values may reference env vars:
//
//   - `${env:NAME}` is replaced by the value of NAME. It is an UnsetEnvVarError for NAME to be unset.
//   - `${env:NAME:-default}` falls back to default when NAME is unset or empty, as in a POSIX shell. The default is
//     taken literally & ends at the first `}`.
//   - `$${env:` gives a literal `${env:`.
//
// NAME must match `[A-Za-z_][A-Za-z0-9_]*`. Anything else starting with `${` (eg: `${{ x }}` or `${FOO}`) is left as
// it is. Resolution is a single pass, so a var's value is never itself scanned for references. Only values are
// resolved, never object keys.
//
// The repo config's `with` may also reference the bot config's secrets as `${secret:NAME}`, see ResolvePlugin. These
// are never resolved here, & `${secret:` in the value of an env var is escaped as it's inserted (to `$${secret:`), so
// an env var can never smuggle in a secret reference. `$${secret:` gives a literal `${secret:`.

const (
	envOpen           = "${env:"
	escapedEnvOpen    = "$${env:"
	secretOpen        = "${secret:"
	escapedSecretOpen = "$${secret:"
)

// vars is where `${env:...}` references are resolved from.
type vars struct {
	lookup func(name string) (string, bool)
	// allow, when set, limits which vars may be referenced. A reference to a var that is not allowed is treated as
	// unset when it has a default, & is otherwise an EnvVarNotAllowedError, so the var is never read.
	allow func(name string) bool
}

// hasRefs reports whether text uses the `${env:` syntax at all, escaped or not.
func hasRefs(text string) bool {
	return strings.Contains(text, envOpen)
}

// interpolationProblem is why a string could not be rendered, turned into an error naming its pointer by walkStrings.
type interpolationProblem struct {
	unset, notAllowed string
	invalid           string
	err               error
}

// resolveRefs replaces every `${env:...}` reference in every string of value, in place where it can, returning the
// result. With escapeSecretRefs, `${secret:` in a var's value is escaped.
func resolveRefs(value any, v vars, escapeSecretRefs bool) (any, error) {
	return walkStrings(value, "", func(text, _ string) (string, *interpolationProblem) {
		return renderEnv(text, v, escapeSecretRefs)
	})
}

// checkRefs checks every `${env:...}` reference in value is well formed, without resolving any of them.
func checkRefs(value any) error {
	present := vars{lookup: func(string) (string, bool) { return "", true }}
	_, err := walkStrings(value, "", func(text, _ string) (string, *interpolationProblem) {
		_, problem := renderEnv(text, present, false)
		return text, problem
	})
	return err
}

// replaceSecretRefs replaces every `${secret:NAME}` reference in every string of value with what replace returns for
// its NAME & the JSON pointer of the string holding it. pointer is the JSON pointer of value itself.
func replaceSecretRefs(value any, pointer string, replace func(name, pointer string) (string, error)) (any, error) {
	return walkStrings(value, pointer, func(text, pointer string) (string, *interpolationProblem) {
		return renderSecrets(text, func(name string) (string, error) { return replace(name, pointer) })
	})
}

// checkSecretRefs checks every `${secret:NAME}` reference in value is well formed, without replacing any of them.
func checkSecretRefs(value any, pointer string) error {
	_, err := replaceSecretRefs(cloneValue(value), pointer, func(string, string) (string, error) { return "", nil })
	return err
}

// isValidSecretName reports whether name may name a secret: snake_case, like every other key.
func isValidSecretName(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, b := range []byte(name) {
		if (b < 'a' || b > 'z') && (b < '0' || b > '9') && b != '_' {
			return false
		}
	}
	return true
}

func isValidEnvName(name string) bool {
	if name == "" || isDigit(name[0]) {
		return false
	}
	for _, b := range []byte(name) {
		if !isDigit(b) && (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && b != '_' {
			return false
		}
	}
	return true
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// renderEnv renders the `${env:...}` references in text.
func renderEnv(text string, v vars, escapeSecretRefs bool) (string, *interpolationProblem) {
	if !hasRefs(text) {
		return text, nil
	}
	var out strings.Builder
	rest := text
	for {
		start := strings.IndexByte(rest, '$')
		if start < 0 {
			break
		}
		out.WriteString(rest[:start])
		rest = rest[start:]
		if after, ok := strings.CutPrefix(rest, escapedEnvOpen); ok {
			out.WriteString(envOpen)
			rest = after
			continue
		}
		after, ok := strings.CutPrefix(rest, envOpen)
		if !ok {
			out.WriteByte('$')
			rest = rest[1:]
			continue
		}
		body, remainder, ok := strings.Cut(after, "}")
		if !ok {
			return "", &interpolationProblem{invalid: "a `${env:` reference is missing its closing `}`"}
		}
		name, fallback, hasDefault := strings.Cut(body, ":-")
		if !isValidEnvName(name) {
			return "", &interpolationProblem{
				invalid: "a `${env:NAME}` reference needs a NAME matching `[A-Za-z_][A-Za-z0-9_]*`",
			}
		}
		allowed := v.allow == nil || v.allow(name)
		var value string
		var set bool
		if allowed {
			value, set = v.lookup(name)
		}
		switch {
		case set && (!hasDefault || value != ""):
			if escapeSecretRefs {
				value = strings.ReplaceAll(value, secretOpen, escapedSecretOpen)
			}
			out.WriteString(value)
		case hasDefault:
			out.WriteString(fallback)
		case !allowed:
			return "", &interpolationProblem{notAllowed: name}
		default:
			return "", &interpolationProblem{unset: name}
		}
		rest = remainder
	}
	out.WriteString(rest)
	return out.String(), nil
}

// renderSecrets renders the `${secret:...}` references in text.
func renderSecrets(text string, replace func(name string) (string, error)) (string, *interpolationProblem) {
	if !strings.Contains(text, secretOpen) {
		return text, nil
	}
	var out strings.Builder
	rest := text
	for {
		start := strings.IndexByte(rest, '$')
		if start < 0 {
			break
		}
		out.WriteString(rest[:start])
		rest = rest[start:]
		if after, ok := strings.CutPrefix(rest, escapedSecretOpen); ok {
			out.WriteString(secretOpen)
			rest = after
			continue
		}
		after, ok := strings.CutPrefix(rest, secretOpen)
		if !ok {
			out.WriteByte('$')
			rest = rest[1:]
			continue
		}
		name, remainder, ok := strings.Cut(after, "}")
		if !ok {
			return "", &interpolationProblem{invalid: "a `${secret:` reference is missing its closing `}`"}
		}
		if !isValidSecretName(name) {
			return "", &interpolationProblem{
				invalid: "a `${secret:NAME}` reference needs a NAME matching `[a-z][a-z0-9_]*`",
			}
		}
		replacement, err := replace(name)
		if err != nil {
			return "", &interpolationProblem{err: err}
		}
		out.WriteString(replacement)
		rest = remainder
	}
	out.WriteString(rest)
	return out.String(), nil
}

// walkStrings visits every string in value, replacing it with what render returns, & returns the updated value. Maps
// & slices are updated in place. pointer is the JSON pointer of value, used to say where any problem is.
func walkStrings(
	value any, pointer string, render func(text, pointer string) (string, *interpolationProblem),
) (any, error) {
	switch value := value.(type) {
	case string:
		rendered, problem := render(value, pointer)
		if problem != nil {
			return nil, problem.toError(pointer)
		}
		return rendered, nil
	case []any:
		for i, item := range value {
			rendered, err := walkStrings(item, pointer+"/"+strconv.Itoa(i), render)
			if err != nil {
				return nil, err
			}
			value[i] = rendered
		}
	case map[string]any:
		// Sorted so the first problem reported is deterministic.
		for _, key := range slices.Sorted(maps.Keys(value)) {
			rendered, err := walkStrings(value[key], pointer+"/"+escapePointer(key), render)
			if err != nil {
				return nil, err
			}
			value[key] = rendered
		}
	}
	return value, nil
}

func (p *interpolationProblem) toError(pointer string) error {
	switch {
	case p.err != nil:
		return p.err
	case p.unset != "":
		return &UnsetEnvVarError{Name: p.unset, Pointer: pointer}
	case p.notAllowed != "":
		return &EnvVarNotAllowedError{Name: p.notAllowed, Pointer: pointer}
	}
	return &InvalidInterpolationError{Pointer: pointer, Reason: p.invalid}
}

// escapePointer escapes a JSON pointer segment as per RFC 6901.
func escapePointer(segment string) string {
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~", "~0"), "/", "~1")
}

// joinPointer builds a JSON pointer from its segments.
func joinPointer(segments []string) string {
	var b strings.Builder
	for _, segment := range segments {
		b.WriteByte('/')
		b.WriteString(escapePointer(segment))
	}
	return b.String()
}
