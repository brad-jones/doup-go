package src

import (
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPackageNamesAreNamespaceColonName(t *testing.T) {
	parsed, err := parsePackageName("doup:ecosystem-plugin-cargo")
	require.NoError(t, err)
	assert.Equal(t, packageName{namespace: "doup", name: "ecosystem-plugin-cargo"}, parsed)
	for _, invalid := range []string{"doup", ":x", "x:", "Doup:x", "a:b:c", "a:-b", "a:b-", "a b:c", "a:1b", "a:b--c"} {
		_, err := parsePackageName(invalid)
		assert.Error(t, err, invalid)
	}
}

func TestPackagesStringLikeDoupConfigsPackageSpec(t *testing.T) {
	requirement, err := semver.NewConstraint("^0.1")
	require.NoError(t, err)
	assert.Equal(t, "doup:x@^0.1", Package{Name: "doup:x", Requirement: requirement}.String())
	assert.Equal(t, "doup:x@* (from ghcr.io/acme)", Package{Name: "doup:x", Registry: "ghcr.io/acme"}.String())
}

func TestDigestsAreSha256Hex(t *testing.T) {
	hex := strings.Repeat("ab", 32)
	parsed, err := parseDigest("sha256:" + hex)
	require.NoError(t, err)
	assert.Equal(t, "sha256:"+hex, parsed.String())
	for _, invalid := range []string{
		"", "not-a-digest", hex, "sha512:" + hex, "sha256:" + hex[1:], "sha256:" + strings.ToUpper(hex),
		"sha256:" + strings.Repeat("zz", 32),
	} {
		_, err := parseDigest(invalid)
		assert.Error(t, err, invalid)
	}
}
