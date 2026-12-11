package src

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// secret is a session's secret, as far as finding its placeholder, where it may be sent & its value go.
type secret struct {
	name        string
	placeholder string
	hosts       []Rule
	value       string
	oidc        *OIDCToken
}

// replacement swaps from for to.
type replacement struct {
	from string
	to   string
}

// InvalidHeaderError is why a secret could not be put in a header. It never holds the secret.
type InvalidHeaderError struct {
	Header string
}

func (e *InvalidHeaderError) Error() string {
	return "the value of a secret can't be used in the '" + e.Header + "' header, it holds characters a header can't"
}

// usedSecrets are the secrets whose placeholder is in any of header's values, found as is or within a base64 (or
// base64url) encoded part of a value, eg: the credentials of `Authorization: Basic dXNlcjpkb3VwXy4uLg==`.
func usedSecrets(header http.Header, secrets []*secret) []*secret {
	if len(secrets) == 0 {
		return nil
	}
	type scanned struct {
		value string
		runs  []encodedRun
	}
	var values []scanned
	for _, vs := range header {
		for _, value := range vs {
			values = append(values, scanned{value, encodedRuns(value)})
		}
	}
	var used []*secret
	for _, secret := range secrets {
		for _, value := range values {
			if hasPlaceholder(value.value, value.runs, secret.placeholder) {
				used = append(used, secret)
				break
			}
		}
	}
	return used
}

// checkHosts returns why the first of used that may not be sent to dest can't be, empty when they all may.
func checkHosts(used []*secret, dest Destination) string {
	for _, secret := range used {
		if _, ok := firstMatch(secret.hosts, dest, false); !ok {
			host := dest.Host
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			return "secret " + secret.name + " may not be sent to " + host + ":" + strconv.Itoa(int(dest.Port))
		}
	}
	return ""
}

// injectSecrets replaces every placeholder in header's values with its secret. Fails with an *InvalidHeaderError when
// a secret would make a header invalid, eg: it holds a newline.
func injectSecrets(header http.Header, replacements []replacement) error {
	if len(replacements) == 0 {
		return nil
	}
	for name, values := range header {
		for i, value := range values {
			runs := encodedRuns(value)
			var found []replacement
			for _, r := range replacements {
				if hasPlaceholder(value, runs, r.from) {
					found = append(found, r)
				}
			}
			if len(found) == 0 {
				continue
			}

			var rewritten strings.Builder
			last := 0
			for _, run := range runs {
				decoded := run.decoded
				for _, r := range found {
					decoded = strings.ReplaceAll(decoded, r.from, r.to)
				}
				if decoded == run.decoded {
					continue
				}
				rewritten.WriteString(value[last:run.start])
				rewritten.WriteString(run.encode(decoded))
				last = run.end
			}
			rewritten.WriteString(value[last:])
			out := rewritten.String()
			for _, r := range found {
				out = strings.ReplaceAll(out, r.from, r.to)
			}

			if !httpguts.ValidHeaderFieldValue(out) {
				return &InvalidHeaderError{Header: name}
			}
			values[i] = out
		}
	}
	return nil
}

// scrubSecrets replaces real secret values in response headers with their placeholders, eg: when a server echoes a
// token back, so the plugin never sees it. Each replacement is from the secret to its placeholder.
func scrubSecrets(header http.Header, reals []replacement) {
	// Very short values would mangle unrelated headers & can't meaningfully leak anyway.
	var long []replacement
	for _, r := range reals {
		if len(r.from) >= 4 {
			long = append(long, r)
		}
	}
	if len(long) == 0 {
		return
	}
	for _, values := range header {
		for i, value := range values {
			out := value
			for _, r := range long {
				out = strings.ReplaceAll(out, r.from, r.to)
			}
			if out != value && httpguts.ValidHeaderFieldValue(out) {
				values[i] = out
			}
		}
	}
}

// encodedRun is a run of base64/base64url characters in a header value, that decodes & re-encodes to itself.
type encodedRun struct {
	start, end int
	url        bool
	padded     bool
	decoded    string
}

func (r encodedRun) encode(decoded string) string {
	encoding := base64.RawStdEncoding
	if r.url {
		encoding = base64.RawURLEncoding
	}
	body := encoding.EncodeToString([]byte(decoded))
	if r.padded {
		body += strings.Repeat("=", (4-len(body)%4)%4)
	}
	return body
}

func isBase64(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '+' || b == '/' || b == '_' ||
		b == '-'
}

// encodedRuns are every run of 8 or more base64 characters (plus up to 2 `=`) in value that's really base64, rather
// than a word.
func encodedRuns(value string) []encodedRun {
	var runs []encodedRun
	for i := 0; i < len(value); {
		if !isBase64(value[i]) {
			i++
			continue
		}
		start := i
		for i < len(value) && isBase64(value[i]) {
			i++
		}
		bodyEnd := i
		if bodyEnd-start < 8 {
			continue
		}
		for i < len(value) && value[i] == '=' && i-bodyEnd < 2 {
			i++
		}
		body := value[start:bodyEnd]
		url := strings.ContainsAny(body, "-_")
		if url && strings.ContainsAny(body, "+/") {
			continue
		}
		encoding := base64.RawStdEncoding
		if url {
			encoding = base64.RawURLEncoding
		}
		// Only treat it as base64 when it round-trips, otherwise it is just a word.
		decoded, err := encoding.DecodeString(body)
		if err != nil || encoding.EncodeToString(decoded) != body {
			continue
		}
		// Padded base64 is always a multiple of 4 long, so one that is (padding or not) is taken to be padded.
		runs = append(runs, encodedRun{start: start, end: i, url: url, padded: (i-start)%4 == 0, decoded: string(decoded)})
	}
	return runs
}

func hasPlaceholder(value string, runs []encodedRun, placeholder string) bool {
	if placeholder == "" {
		return false
	}
	if strings.Contains(value, placeholder) {
		return true
	}
	for _, run := range runs {
		if strings.Contains(run.decoded, placeholder) {
			return true
		}
	}
	return false
}
