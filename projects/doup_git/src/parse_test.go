package src

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRemoteHeads(t *testing.T) {
	stdout := "ref: refs/heads/main\tHEAD\n1111\tHEAD\n1111\trefs/heads/main\n2222\trefs/heads/x/HEAD\n" +
		"3333\trefs/heads/doup/x\r\n4444\trefs/tags/v1\n\n"
	heads, ok := parseRemoteHeads(stdout)
	require.True(t, ok)
	assert.Equal(t, "main", heads.DefaultBranch)
	assert.Equal(t, "1111", heads.DefaultTip)
	assert.Equal(t, []string{"doup/x", "main", "x/HEAD"}, heads.Branches())
	assert.Equal(t, "3333", heads.BranchTips["doup/x"])

	tips := heads.tips("doup/x")
	assert.Equal(t, remoteTips{defaultBranch: "main", defaultTip: "1111", branchTip: "3333"}, tips)
	assert.Empty(t, heads.tips("y").branchTip)

	for name, stdout := range map[string]string{
		"no HEAD":              "1111\trefs/heads/main\n",
		"detached HEAD":        "1111\tHEAD\n",
		"unborn HEAD":          "ref: refs/heads/main\tHEAD\n",
		"HEAD not at a branch": "ref: refs/tags/v1\tHEAD\n1111\tHEAD\n",
	} {
		_, ok := parseRemoteHeads(stdout)
		assert.False(t, ok, name)
	}
}

func TestParseCommit(t *testing.T) {
	parsed, err := parseCommit("abc", []byte(
		"tree t\nparent p\nauthor Jane Doe <jane@example.com> 1 +0000\ncommitter C <c@x> 1 +0000\n\nsubject\n\nbody\n",
	))
	require.NoError(t, err)
	assert.Equal(t, commit{authorEmail: "jane@example.com", parents: []string{"p"}}, parsed)
}

func TestParseCommitCountsEveryParentAndSkipsMultiLineHeaders(t *testing.T) {
	parsed, err := parseCommit("abc", []byte(
		"tree t\nparent a\nparent b\nauthor A <a@x> 1 +0000\ncommitter C <c@x> 1 +0000\n"+
			"gpgsig -----BEGIN-----\n parent c\n author B <b@x>\n -----END-----\n\nmerge\nparent d\n",
	))
	require.NoError(t, err)
	assert.Equal(t, commit{authorEmail: "a@x", parents: []string{"a", "b"}}, parsed)
}

func TestParseCommitOfARootCommitWithoutAMessage(t *testing.T) {
	parsed, err := parseCommit("abc", []byte("tree t\nauthor <> 1 +0000\ncommitter C <c@x> 1 +0000"))
	require.NoError(t, err)
	assert.Equal(t, commit{}, parsed)
}

func TestParseCommitRejectsACommitWithoutAValidAuthor(t *testing.T) {
	for _, raw := range []string{"tree t\ncommitter C <c@x> 1 +0000\n\nm\n", "tree t\nauthor nobody 1 +0000\n\nm\n"} {
		_, err := parseCommit("abc", []byte(raw))
		var invalid *InvalidCommitError
		require.ErrorAs(t, err, &invalid, raw)
		assert.Equal(t, "abc", invalid.ID)
	}
}

func TestParseCatFileBatch(t *testing.T) {
	one := "tree t\nauthor A <a@x> 1 +0000\n\none\n"
	two := "tree t\nparent p\nparent q\nauthor B <b@x> 1 +0000\n\ntwo"
	stdout := fmt.Sprintf("aaaa commit %d\n%s\nbbbb commit %d\n%s\n", len(one), one, len(two), two)
	commits, err := parseCatFileBatch([]byte(stdout))
	require.NoError(t, err)
	assert.Equal(t, []commit{{authorEmail: "a@x"}, {authorEmail: "b@x", parents: []string{"p", "q"}}}, commits)

	for _, bad := range []string{"aaaa missing\n", "aaaa blob 3\nabc\n", "aaaa commit 99\nshort\n", "aaaa commit x\n"} {
		_, err := parseCatFileBatch([]byte(bad))
		var invalid *InvalidCommitError
		require.ErrorAs(t, err, &invalid, bad)
		assert.Equal(t, "aaaa", invalid.ID, bad)
	}
}
