package src

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTargetsComeFromAbsoluteURLs(t *testing.T) {
	target, ok := TargetFromURL(must(url.Parse("https://Example.COM/a?b")))
	require.True(t, ok)
	assert.Equal(t, Target{Scheme: SchemeHTTPS, Host: "example.com", Port: 443}, target)
	assert.Equal(t, "example.com", target.Authority())
	assert.Equal(t, "https://example.com/a?b", target.URL("/a?b"))

	target, ok = TargetFromURL(must(url.Parse("http://[::1]:8080/")))
	require.True(t, ok)
	assert.Equal(t, "::1", target.Host)
	assert.Equal(t, "[::1]:8080", target.Authority())
	assert.Equal(t, "http://[::1]:8080", target.String())

	for _, text := range []string{"ftp://example.com/", "/relative", "http://example.com:0/", "http:///a"} {
		_, ok := TargetFromURL(must(url.Parse(text)))
		assert.False(t, ok, text)
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
