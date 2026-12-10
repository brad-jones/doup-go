package src

import (
	"bytes"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

const fakeKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----"

func TestAuthIsRedactedByEveryVerbAndSlog(t *testing.T) {
	https := HTTPSAuth{User: "me", Pass: "hunter2"}
	ssh := SSHAuth{Key: fakeKey}
	repo := &ClonedRepo{path: "/r", url: "https://u:secret@github.com/a/b.git", auth: https}
	local := LocalRepo{Root: "/r", Origin: "https://u:secret@github.com/a/b.git"}
	worktree := &Worktree{repo: repo, branch: "doup/x", path: "/w"}

	for _, value := range []any{https, &https, ssh, &ssh, Auth(https), repo, *repo, local, &local, worktree} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			out := fmt.Sprintf(format, value)
			assert.NotContains(t, out, "hunter2", format)
			assert.NotContains(t, out, "OPENSSH", format)
			assert.NotContains(t, out, "secret", format)
		}
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "value", value)
		assert.NotContains(t, buf.String(), "hunter2")
		assert.NotContains(t, buf.String(), "OPENSSH")
		assert.NotContains(t, buf.String(), "secret")
	}
	assert.Contains(t, fmt.Sprint(https), "me")
}

func TestNormalizeAuthDereferencesPointers(t *testing.T) {
	https := HTTPSAuth{User: "u", Pass: "p"}
	ssh := SSHAuth{Key: "k"}
	assert.Equal(t, Auth(https), normalizeAuth(&https))
	assert.Equal(t, Auth(ssh), normalizeAuth(&ssh))
	assert.Equal(t, Auth(https), normalizeAuth(https))
	assert.Nil(t, normalizeAuth((*HTTPSAuth)(nil)))
	assert.Nil(t, normalizeAuth((*SSHAuth)(nil)))
	assert.Nil(t, normalizeAuth(nil))
}

func TestBasicAuthHeaderIsBase64UserColonPass(t *testing.T) {
	assert.Equal(t, "Authorization: Basic dXNlcjpwYXNz", basicAuthHeader("user", "pass"))
}
