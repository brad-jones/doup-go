package src

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUpdateBranchMatchesTheRustNames(t *testing.T) {
	// From the Rust crate's tests, so branches doup already pushed keep their names.
	assert.Equal(t, "doup/cargo/next/anyhow-dd405dc2", UpdateBranch{Plugin: "cargo", Dependency: "anyhow"}.String())
	assert.Equal(t, "doup/cargo/latest/anyhow-47f1ac8f",
		UpdateBranch{Plugin: "cargo", Dependency: "anyhow", Registry: "https://my.registry/index", Latest: true}.String())
	assert.Equal(t, "doup/cargo/latest/serde-4ef397e7",
		UpdateBranch{Plugin: "cargo", Dependency: "serde", Latest: true}.String())
}

func TestUpdateBranchNextAndLatestDifferOnlyByKind(t *testing.T) {
	next := UpdateBranch{Plugin: "cargo", Dependency: "serde"}
	latest := next
	latest.Latest = true
	assert.Equal(t, strings.Replace(next.String(), "/next/", "/latest/", 1), latest.String())
}

func TestUpdateBranchHashesEveryPartOfTheIdentity(t *testing.T) {
	hashes := map[string]bool{}
	for _, branch := range []UpdateBranch{
		{Plugin: "cargo", Dependency: "serde"},
		{Plugin: "npm", Dependency: "serde"},
		{Plugin: "cargo", Dependency: "serde_json"},
		{Plugin: "cargo", Dependency: "serde", Registry: "https://my.registry/index"},
	} {
		name := branch.String()
		hashes[name[strings.LastIndexByte(name, '-')+1:]] = true
	}
	assert.Len(t, hashes, 4)
}

func TestUpdateBranchDistinguishesNamesThatLookAlike(t *testing.T) {
	for _, pair := range [][2]UpdateBranch{
		{{Plugin: "npm", Dependency: "a/b"}, {Plugin: "npm", Dependency: "a-b"}},
		{{Plugin: "npm", Dependency: "a b"}, {Plugin: "npm", Dependency: "a~b"}},
		{{Plugin: "ns:pkg", Dependency: "a"}, {Plugin: "ns-pkg", Dependency: "a"}},
		{{Plugin: "cargo", Dependency: "foo_latest"}, {Plugin: "cargo", Dependency: "foo", Latest: true}},
	} {
		assert.NotEqual(t, pair[0].String(), pair[1].String())
	}
}

func TestUpdateBranchNeverNests(t *testing.T) {
	for _, branch := range []UpdateBranch{
		{Plugin: "go", Dependency: "github.com/foo/bar"},
		{Plugin: "go", Dependency: "github.com/foo/bar/v2", Latest: true},
	} {
		assert.Equal(t, 3, strings.Count(branch.String(), "/"), branch.String())
	}
}

func TestUpdateBranchTruncatesLongSegments(t *testing.T) {
	long := strings.Repeat("ü", 200)
	segments := strings.Split(UpdateBranch{Plugin: long, Dependency: long}.String(), "/")
	assert.LessOrEqual(t, len(segments[1]), maxSegmentLen)
	assert.LessOrEqual(t, len(segments[3]), maxSegmentLen+1+hashBytes*2)
	assert.True(t, strings.HasPrefix(segments[1], "üü"))

	// Truncating right after a `.` must not leave a segment ending in one.
	dotted := strings.Repeat("a", maxSegmentLen-1) + "." + strings.Repeat("b", 10)
	assert.Equal(t, strings.Repeat("a", maxSegmentLen-1)+"-", branchSegment(dotted))
}

func TestSanitizeRefName(t *testing.T) {
	for in, want := range map[string]string{
		"serde":       "serde",
		"ns:pkg":      "ns-pkg",
		"..":          "-",
		".hidden":     "-hidden",
		"trailing.":   "trailing-",
		"x.lock":      "x",
		"x.lock.lock": "x",
		"a..b":        "a.b",
		"@":           "-",
		"@{u}":        "@-u}",
		"*":           "-",
		"":            "-",
		`a\b`:         "a-b",
		"ü?":          "ü-",
		"a b~c^d[e":   "a-b-c-d-e",
		"tab\there":   "tab-here",
		"a/b":         "a/b",
		"/a//b/":      "a/b",
		"a/.b":        "a/-b",
		"a.lock/b":    "a/b",
	} {
		assert.Equal(t, want, sanitizeRefName(in), "%q", in)
	}
}
