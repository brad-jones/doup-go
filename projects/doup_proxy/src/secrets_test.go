package src

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testPlaceholder = "doup_0123456789abcdef0123456789abcdef01234567"

func testSecrets(t *testing.T) []*secret {
	t.Helper()
	rule, err := ParseRule("api.github.com")
	require.NoError(t, err)
	return []*secret{{name: "token", placeholder: testPlaceholder, hosts: []Rule{rule}}}
}

func headers(pairs ...string) http.Header {
	header := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		header.Add(pairs[i], pairs[i+1])
	}
	return header
}

func TestReplacesPlainPlaceholders(t *testing.T) {
	header := headers("Authorization", "Bearer "+testPlaceholder, "X-Other", "keep")
	assert.Len(t, usedSecrets(header, testSecrets(t)), 1)
	require.NoError(t, injectSecrets(header, []replacement{{testPlaceholder, "ghp_real"}}))
	assert.Equal(t, "Bearer ghp_real", header.Get("Authorization"))
	assert.Equal(t, "keep", header.Get("X-Other"))
}

func TestReplacesPlaceholdersWithinBase64(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + testPlaceholder))
	header := headers("Authorization", "Basic "+encoded)
	assert.Len(t, usedSecrets(header, testSecrets(t)), 1)
	require.NoError(t, injectSecrets(header, []replacement{{testPlaceholder, "s3cr3t!"}}))
	expected := base64.StdEncoding.EncodeToString([]byte("x-access-token:s3cr3t!"))
	require.Contains(t, expected, "=", "the test needs padding")
	assert.Equal(t, "Basic "+expected, header.Get("Authorization"))

	url := base64.RawURLEncoding.EncodeToString([]byte("??>>" + testPlaceholder))
	require.True(t, strings.ContainsAny(url, "-_"), "the test needs a base64url only character")
	header = headers("X-Token", url)
	require.NoError(t, injectSecrets(header, []replacement{{testPlaceholder, "s3cr3t"}}))
	assert.Equal(t, base64.RawURLEncoding.EncodeToString([]byte("??>>s3cr3t")), header.Get("X-Token"))
}

func TestWordsAreNotMistakenForBase64(t *testing.T) {
	header := headers("User-Agent", "Mozilla/5.0 something-else")
	require.NoError(t, injectSecrets(header, []replacement{{testPlaceholder, "x"}}))
	assert.Equal(t, "Mozilla/5.0 something-else", header.Get("User-Agent"))
	assert.Empty(t, usedSecrets(header, testSecrets(t)))
}

func TestSecretsMayOnlyGoToTheirHosts(t *testing.T) {
	used := usedSecrets(headers("Authorization", "Bearer "+testPlaceholder), testSecrets(t))
	assert.Empty(t, checkHosts(used, Destination{Host: "api.github.com", Port: 443}))
	assert.Equal(t,
		"secret token may not be sent to evil.com:443",
		checkHosts(used, Destination{Host: "evil.com", Port: 443}))
	assert.Equal(t,
		"secret token may not be sent to [::1]:443",
		checkHosts(used, Destination{Host: "::1", Port: 443}))
}

func TestSecretsThatWouldBreakAHeaderAreAnError(t *testing.T) {
	header := headers("Authorization", "Bearer "+testPlaceholder)
	err := injectSecrets(header, []replacement{{testPlaceholder, "a\nb"}})
	var invalid *InvalidHeaderError
	require.ErrorAs(t, err, &invalid)
	assert.NotContains(t, err.Error(), "a\nb")
}

func TestScrubsEchoedSecrets(t *testing.T) {
	header := headers("X-Echo", "token=ghp_real", "X-Short", "abc")
	scrubSecrets(header, []replacement{{"ghp_real", testPlaceholder}, {"abc", "nope"}})
	assert.Equal(t, "token="+testPlaceholder, header.Get("X-Echo"))
	assert.Equal(t, "abc", header.Get("X-Short"))
}
