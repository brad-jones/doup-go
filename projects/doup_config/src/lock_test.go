package src

import (
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func spec(t *testing.T, name, requirement, registry string) PackageSpec {
	t.Helper()
	constraints, err := semver.NewConstraint(requirement)
	require.NoError(t, err)
	return PackageSpec{Name: name, Requirement: constraints, Registry: registry}
}

func locked(t *testing.T, requirement, version string) LockedVersion {
	t.Helper()
	constraints, err := semver.NewConstraint(requirement)
	require.NoError(t, err)
	return LockedVersion{
		Requirement: constraints,
		Version:     semver.MustParse(version),
		Digest:      "sha256:" + strings.Repeat("a", 64),
		Size:        42,
	}
}

func TestLockFindMatchesNameRegistryAndRequirement(t *testing.T) {
	var lock DoupLockFile
	lock.Insert(spec(t, "doup:cargo", "^0.1.0", ""), locked(t, "^0.1.0", "0.1.3"))
	lock.Insert(spec(t, "doup:cargo", "^0.1.0", "ghcr.io/acme"), locked(t, "^0.1.0", "0.1.1"))

	assert.Equal(t, "0.1.3", lock.Find(spec(t, "doup:cargo", "^0.1.0", "")).Version.String())
	assert.Equal(t, "0.1.1", lock.Find(spec(t, "doup:cargo", "^0.1.0", "ghcr.io/acme")).Version.String())
	assert.Nil(t, lock.Find(spec(t, "doup:cargo", "0.1.0", "")), "a bare version is a different requirement")
	assert.Nil(t, lock.Find(spec(t, "doup:cargo", "^0.2.0", "")))
	assert.Nil(t, lock.Find(spec(t, "doup:cargo", "^0.1.0", "ghcr.io/other")))
	assert.Nil(t, lock.Find(spec(t, "doup:github", "^0.1.0", "")))
}

func TestLockInsertReplacesTheSameRequirementOnly(t *testing.T) {
	var lock DoupLockFile
	assert.True(t, lock.IsEmpty())
	lock.Insert(spec(t, "doup:cargo", "^1", ""), locked(t, "^1", "1.0.0"))
	lock.Insert(spec(t, "doup:cargo", "^2", ""), locked(t, "^2", "2.0.0"))
	lock.Insert(spec(t, "doup:cargo", "^1", ""), locked(t, "^1", "1.2.0"))
	var versions []string
	for _, v := range lock.Packages()[0].Versions {
		versions = append(versions, v.Version.String())
	}
	assert.Equal(t, []string{"1.2.0", "2.0.0"}, versions)
	assert.False(t, lock.IsEmpty())
}

func TestLockRoundTripsRegardlessOfInsertionOrder(t *testing.T) {
	var a, b DoupLockFile
	a.Insert(spec(t, "doup:github", "^0.1.0", ""), locked(t, "^0.1.0", "0.1.0"))
	a.Insert(spec(t, "doup:cargo", "^0.1.0", "ghcr.io/acme"), locked(t, "^0.1.0", "0.1.0"))
	b.Insert(spec(t, "doup:cargo", "^0.1.0", "ghcr.io/acme"), locked(t, "^0.1.0", "0.1.0"))
	b.Insert(spec(t, "doup:github", "^0.1.0", ""), locked(t, "^0.1.0", "0.1.0"))

	aTOML, err := a.MarshalTOML()
	require.NoError(t, err)
	bTOML, err := b.MarshalTOML()
	require.NoError(t, err)
	assert.Equal(t, string(aTOML), string(bTOML))
	assert.True(t, strings.HasPrefix(string(aTOML), lockHeader), string(aTOML))
	assert.Contains(t, string(aTOML), "[[packages.versions]]")
	assert.Contains(t, string(aTOML), "requirement = '^0.1.0'")

	parsed, err := ParseLock(aTOML)
	require.NoError(t, err)
	again, err := parsed.MarshalTOML()
	require.NoError(t, err)
	assert.Equal(t, string(aTOML), string(again))
	assert.Equal(t, "doup:cargo", parsed.Packages()[0].Name, "sorted by name")
}

func TestLockParsesTheDocumentedFormat(t *testing.T) {
	lock, err := ParseLock([]byte(`
version = 1

[[packages]]
name = "doup:platform-plugin-github"

[[packages.versions]]
requirement = "^0.1.0"
version = "0.1.0"
digest = "sha256:91ab6f3239a5b525b7d3ddca670f4cdabc0863ad1258041845774ee1b35c7425"
size = 1416040
`))
	require.NoError(t, err)
	found := lock.Find(spec(t, "doup:platform-plugin-github", "^0.1.0", ""))
	require.NotNil(t, found)
	assert.Equal(t, uint64(1416040), found.Size)
}

func TestLockRejectsOtherVersionsAndInvalidFiles(t *testing.T) {
	_, err := ParseLock([]byte("version = 2"))
	var unsupported *UnsupportedLockVersionError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, int64(2), unsupported.Version)

	_, err = ParseLock([]byte("version = [1"))
	assert.ErrorContains(t, err, "parse lock file")
	_, err = ParseLock([]byte("version = 1\npackages = 1"))
	assert.ErrorContains(t, err, "parse lock file")
}
