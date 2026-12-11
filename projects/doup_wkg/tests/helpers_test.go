package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/google/go-containerregistry/pkg/registry"
	godigest "github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"

	doupwkg "github.com/brad-jones/doup-go/projects/doup_wkg"
)

// TestMain isolates the tests from the docker credentials & wkg config of whoever runs them.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "doup-wkg-tests-")
	if err != nil {
		log.Fatal(err)
	}
	for key, value := range map[string]string{
		"DOCKER_CONFIG":       dir,
		"XDG_CONFIG_HOME":     dir,
		"APPDATA":             dir,
		doupwkg.ConfigFileEnv: "",
	} {
		if err := os.Setenv(key, value); err != nil {
			log.Fatal(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// testRegistry is an in-process OCI registry.
type testRegistry struct {
	server *httptest.Server
	// host is the registry's `host:port`.
	host string
	// tls is whether it's served over HTTPS, trusted by client.
	tls    bool
	client *http.Client
	// auth is what publish logs in with, when not empty.
	username, password string
}

// newRegistry serves an OCI registry over plain HTTP, wrapped by middleware when it isn't nil.
func newRegistry(t *testing.T, middleware func(http.Handler) http.Handler) *testRegistry {
	t.Helper()
	server := httptest.NewServer(wrap(registryHandler(), middleware))
	t.Cleanup(server.Close)
	return &testRegistry{server: server, host: strings.TrimPrefix(server.URL, "http://"), client: server.Client()}
}

// newTLSRegistry serves an OCI registry over HTTPS, wrapped by middleware when it isn't nil. Only its client trusts it.
func newTLSRegistry(t *testing.T, middleware func(http.Handler) http.Handler) *testRegistry {
	t.Helper()
	server := httptest.NewTLSServer(wrap(registryHandler(), middleware))
	t.Cleanup(server.Close)
	return &testRegistry{
		server: server, host: strings.TrimPrefix(server.URL, "https://"), tls: true, client: server.Client(),
	}
}

func registryHandler() http.Handler {
	return registry.New(registry.Logger(log.New(io.Discard, "", 0)))
}

func wrap(handler http.Handler, middleware func(http.Handler) http.Handler) http.Handler {
	if middleware == nil {
		return handler
	}
	return middleware(handler)
}

// config is a wkg config for the registry: plain HTTP unless it's TLS, with credentials when it has them.
func (r *testRegistry) config(t *testing.T) *doupwkg.Config {
	t.Helper()
	var text string
	if !r.tls {
		text += "protocol = \"http\"\n"
	}
	if r.username != "" {
		text += fmt.Sprintf("auth = { username = %q, password = %q }\n", r.username, r.password)
	}
	// An oci table, even an empty one, makes oci the registry's backend whatever its metadata says.
	if text != "" {
		text = fmt.Sprintf("[registry.%q.oci]\n", r.host) + text
	}
	config, err := doupwkg.ParseConfig([]byte(text))
	require.NoError(t, err)
	return config
}

// publish pushes content as `<repository>:<tag>`, in the shape wkg publishes a package: an OCI image manifest with a
// wasm config & one `application/wasm` layer. Returns the layer's digest.
func (r *testRegistry) publish(t *testing.T, repository, tag string, data []byte) string {
	t.Helper()
	ctx := t.Context()
	repo, err := remote.NewRepository(r.host + "/" + repository)
	require.NoError(t, err)
	repo.PlainHTTP = !r.tls
	repo.Client = &auth.Client{
		Client:     r.client,
		Credential: auth.StaticCredential(r.host, auth.Credential{Username: r.username, Password: r.password}),
	}

	layer := content.NewDescriptorFromBytes("application/wasm", data)
	layer.Annotations = map[string]string{ocispec.AnnotationTitle: "plugin.wasm"}
	config, err := json.Marshal(map[string]any{
		"architecture": "wasm", "os": "wasip2", "layerDigests": []string{layer.Digest.String()},
	})
	require.NoError(t, err)
	configDescriptor := content.NewDescriptorFromBytes("application/vnd.wasm.config.v0+json", config)
	manifest, err := json.Marshal(ocispec.Manifest{
		Versioned:   specs.Versioned{SchemaVersion: 2},
		MediaType:   ocispec.MediaTypeImageManifest,
		Config:      configDescriptor,
		Layers:      []ocispec.Descriptor{layer},
		Annotations: map[string]string{ocispec.AnnotationVersion: tag},
	})
	require.NoError(t, err)
	manifestDescriptor := content.NewDescriptorFromBytes(ocispec.MediaTypeImageManifest, manifest)

	require.NoError(t, push(ctx, repo, configDescriptor, config))
	require.NoError(t, push(ctx, repo, layer, data))
	require.NoError(t, repo.PushReference(ctx, manifestDescriptor, bytes.NewReader(manifest), tag))
	return layer.Digest.String()
}

func push(ctx context.Context, repo *remote.Repository, descriptor ocispec.Descriptor, data []byte) error {
	return repo.Blobs().Push(ctx, descriptor, bytes.NewReader(data))
}

// tag tags something that isn't a package version, as signatures & `latest` tags are.
func (r *testRegistry) tag(t *testing.T, repository, tag string) {
	t.Helper()
	repo, err := remote.NewRepository(r.host + "/" + repository)
	require.NoError(t, err)
	repo.PlainHTTP = !r.tls
	repo.Client = &auth.Client{
		Client:     r.client,
		Credential: auth.StaticCredential(r.host, auth.Credential{Username: r.username, Password: r.password}),
	}
	data := []byte(`{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"` + emptyDigest + `","size":2},"layers":[]}`)
	require.NoError(t, push(t.Context(), repo, ocispec.Descriptor{
		MediaType: "application/vnd.oci.empty.v1+json", Digest: emptyDigest, Size: 2,
	}, []byte("{}")))
	descriptor := content.NewDescriptorFromBytes(ocispec.MediaTypeImageManifest, data)
	require.NoError(t, repo.PushReference(t.Context(), descriptor, bytes.NewReader(data), tag))
}

const emptyDigest = godigest.Digest("sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a")

// digestOf is `sha256:<hex>` of content.
func digestOf(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// requirement parses a version requirement.
func requirement(t *testing.T, text string) *semver.Constraints {
	t.Helper()
	constraints, err := semver.NewConstraint(text)
	require.NoError(t, err)
	return constraints
}

// publishLocal publishes content as `test:<name>@<version>` to the local registry at root.
func publishLocal(t *testing.T, root, name, version string, content []byte) {
	t.Helper()
	dir := filepath.Join(root, "test", name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, version+".wasm"), content, 0o644))
}

// localConfig is a config whose `test` namespace resolves to the local registry at root.
func localConfig(t *testing.T, root string) *doupwkg.Config {
	t.Helper()
	config, err := doupwkg.ParseConfig(fmt.Appendf(nil, `
		[namespace_registries]
		test = "local.test"

		[registry."local.test"]
		default = "local"

		[registry."local.test".local]
		root = %q
	`, root))
	require.NoError(t, err)
	return config
}
