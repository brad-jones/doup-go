package src

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRemoteURLClassifiesHTTPURLs(t *testing.T) {
	for _, url := range []string{"https://github.com/a/b.git", "http://example.com:8080/a/b", "HTTPS://github.com/a/b"} {
		remote, err := parseRemoteURL(url)
		require.NoError(t, err, url)
		assert.Equal(t, remoteHTTP, remote.kind, url)
	}
}

func TestParseRemoteURLClassifiesSSHURLs(t *testing.T) {
	for _, url := range []string{
		"ssh://git@github.com/a/b.git",
		"git+ssh://git@github.com/a/b.git",
		"git@github.com:a/b.git",
		"github.com:a/b.git",
	} {
		remote, err := parseRemoteURL(url)
		require.NoError(t, err, url)
		assert.Equal(t, remoteSSH, remote.kind, url)
	}
}

func TestParseRemoteURLClassifiesOtherURLs(t *testing.T) {
	for _, url := range []string{
		"file:///srv/repo.git",
		"git://example.com/repo.git",
		"/srv/repo.git",
		"./repo",
		"./a:b/repo",
		`C:\repos\repo`,
		"C:/repos/repo",
	} {
		remote, err := parseRemoteURL(url)
		require.NoError(t, err, url)
		assert.Equal(t, remoteOther, remote.kind, url)
	}
}

func TestParseRemoteURLRejectsInvalidURLs(t *testing.T) {
	for _, url := range []string{"", "   ", "ftp://example.com/repo", "https://"} {
		_, err := parseRemoteURL(url)
		var invalid *InvalidURLError
		assert.ErrorAs(t, err, &invalid, url)
	}
}

func TestInvalidURLErrorIsRedacted(t *testing.T) {
	_, err := parseRemoteURL("ftp://user:secret@example.com/a")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret")
}

func TestExtraHeaderKeyUsesTheOrigin(t *testing.T) {
	key := func(url string) string {
		remote, err := parseRemoteURL(url)
		require.NoError(t, err)
		return remote.extraHeaderKey()
	}
	assert.Equal(t, "http.https://github.com/.extraheader", key("https://github.com/a/b.git"))
	assert.Equal(t, "http.https://example.com:8443/.extraheader", key("https://user@example.com:8443/a/b"))
	assert.Equal(t, "http.https://example.com/.extraheader", key("https://Example.com:443/a"))
	assert.Equal(t, "http.http://[::1]:8080/.extraheader", key("http://[::1]:8080/a"))
	assert.Equal(t, "http.http://[::1]/.extraheader", key("http://[::1]:80/a"))
	assert.Empty(t, key("git@github.com:a/b.git"))
}

func TestSameRepoIgnoresTheTransport(t *testing.T) {
	forms := []string{
		"https://github.com/a/b.git",
		"https://x-access-token:secret@GitHub.com:443/a/b/",
		"http://github.com/a/b",
		"git@github.com:a/b.git",
		"github.com:a/b",
		"ssh://git@github.com:22/a/b.git",
		"git+ssh://git@github.com/a/b",
	}
	for _, a := range forms {
		for _, b := range forms {
			assert.True(t, SameRepo(a, b), "%s vs %s", a, b)
		}
	}
}

func TestSameRepoTellsDifferentReposApart(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://github.com/a/b.git", "https://github.com/a/bc.git"},
		{"git@github.com:a/b.git", "https://gitlab.com/a/b.git"},
		{"git@github.com:a/b.git", "git@github.com:a/B.git"},
		{"git@github.com:a/b.git", "/srv/a/b.git"},
		{"file:///srv/a/b.git", "/srv/a/b.git"},
	} {
		assert.False(t, SameRepo(pair[0], pair[1]), "%s vs %s", pair[0], pair[1])
	}
	assert.True(t, SameRepo("/srv/a/b.git", "/srv/a/b/"))
	assert.True(t, SameRepo("file:///srv/a/b.git", "file:///srv/a/b"))
}

func TestParseRemoteLocationGivesTheHostAndPathOfNetworkURLsOnly(t *testing.T) {
	for _, url := range []string{
		"https://user:secret@GitHub.com:443/a/b.git/",
		"git@github.com:a/b.git",
		"ssh://git@github.com:22/a/b",
	} {
		location, ok := ParseRemoteLocation(url)
		assert.True(t, ok, url)
		assert.Equal(t, RemoteLocation{Host: "github.com", Path: "a/b"}, location, url)
	}
	location, ok := ParseRemoteLocation("https://git.example.com/group/sub/repo")
	assert.True(t, ok)
	assert.Equal(t, RemoteLocation{Host: "git.example.com", Path: "group/sub/repo"}, location)
	for _, url := range []string{"/srv/a/b.git", "file:///srv/a/b.git", "not a url://"} {
		_, ok := ParseRemoteLocation(url)
		assert.False(t, ok, url)
	}
}

func TestRedactURLRemovesPasswordsOnly(t *testing.T) {
	assert.Equal(t, "https://user@example.com/a.git", RedactURL("https://user:secret@example.com/a.git"))
	assert.Equal(t, "https://example.com/a.git", RedactURL("https://example.com/a.git"))
	assert.Equal(t, "https://user@example.com/a.git", RedactURL("https://user@example.com/a.git"))
	assert.Equal(t, "git@github.com:a/b.git", RedactURL("git@github.com:a/b.git"))
	assert.Equal(t, "/srv/a b/repo.git", RedactURL("/srv/a b/repo.git"))
}

func TestIsLocalRelative(t *testing.T) {
	isAbs := func(path string) bool { return path != "" && path[0] == '/' }
	for _, url := range []string{"../origin.git", "repo", "./a"} {
		assert.True(t, isLocalRelative(url, isAbs), url)
	}
	for _, url := range []string{"/srv/origin.git", "file://srv/origin.git", "git@github.com:a/b.git", ""} {
		assert.False(t, isLocalRelative(url, isAbs), url)
	}
}
