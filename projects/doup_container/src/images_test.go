package src

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pullDaemon is an Engine whose daemon has no images & records the X-Registry-Auth of every pull.
func pullDaemon(t *testing.T, release <-chan struct{}) (*Engine, *pulls) {
	t.Helper()
	recorded := &pulls{}
	engine := fakeDaemon(t, Options{Reaper: ReaperOptions{Disabled: true}},
		func(w http.ResponseWriter, r *http.Request, path string) {
			switch {
			case strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/json"):
				recorded.inspects.Add(1)
				notFound(w)
			case path == "/images/create":
				recorded.add(r.URL.Query().Get("fromImage"), r.Header.Get("X-Registry-Auth"))
				if release != nil {
					<-release
				}
				_, _ = w.Write([]byte(`{"status":"Downloaded newer image"}` + "\n"))
			default:
				notFound(w)
			}
		})
	return engine, recorded
}

type pulls struct {
	mu       sync.Mutex
	images   []string
	auths    []string
	inspects atomic.Int32
}

func (p *pulls) add(image, auth string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.images = append(p.images, image)
	p.auths = append(p.auths, auth)
}

func (p *pulls) snapshot() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.images...), append([]string(nil), p.auths...)
}

func TestPullsUseTheDockerConfigsCredentials(t *testing.T) {
	credentials := base64.StdEncoding.EncodeToString([]byte("robot:s3cret"))
	dockerConfig(t, `{"auths":{"registry.example.com":{"auth":"`+credentials+`"}}}`, nil)
	engine, recorded := pullDaemon(t, nil)

	require.NoError(t, engine.ensureImage(t.Context(), "registry.example.com/team/app:1"))
	require.NoError(t, engine.ensureImage(t.Context(), "docker.io/library/busybox:stable"))

	images, auths := recorded.snapshot()
	assert.Equal(t, []string{"registry.example.com/team/app", "docker.io/library/busybox"}, images)
	decoded, err := base64.URLEncoding.DecodeString(auths[0])
	require.NoError(t, err)
	var auth struct{ Username, Password, ServerAddress string }
	require.NoError(t, json.Unmarshal(decoded, &auth))
	assert.Equal(t, "robot", auth.Username)
	assert.Equal(t, "s3cret", auth.Password)
	assert.Equal(t, "registry.example.com", auth.ServerAddress)
	assert.Empty(t, auths[1], "no credentials for docker.io, so pulled anonymously")
}

func TestConcurrentPullsOfAnImageAreShared(t *testing.T) {
	dockerConfig(t, `{}`, nil)
	release := make(chan struct{})
	engine, recorded := pullDaemon(t, release)

	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			assert.NoError(t, engine.ensureImage(t.Context(), "busybox:stable"))
		})
	}
	require.Eventually(t, func() bool { return recorded.inspects.Load() == 3 }, 5*time.Second, time.Millisecond)
	// Gives the callers a moment to join the pull in flight, once they've found the image missing.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	images, _ := recorded.snapshot()
	assert.Len(t, images, 1)
}

func TestAFailedPullIsAnImagePullError(t *testing.T) {
	dockerConfig(t, `{}`, nil)
	engine := fakeDaemon(t, Options{Reaper: ReaperOptions{Disabled: true}},
		func(w http.ResponseWriter, _ *http.Request, path string) {
			if path == "/images/create" {
				_, _ = w.Write([]byte(`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}` + "\n"))
				return
			}
			notFound(w)
		})

	err := engine.ensureImage(t.Context(), "busybox:nope")
	var pullErr *ImagePullError
	require.ErrorAs(t, err, &pullErr)
	assert.Equal(t, "busybox:nope", pullErr.Image)
	assert.ErrorContains(t, err, "manifest unknown")
}
