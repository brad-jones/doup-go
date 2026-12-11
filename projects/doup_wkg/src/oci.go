package src

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/Masterminds/semver/v3"
	godigest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// wasmMediaType is the media type of the layer holding a package's content, see
// https://tag-runtime.cncf.io/wgs/wasm/deliverables/wasm-oci-artifact/.
const wasmMediaType = "application/wasm"

// dockerManifestMediaType is the docker image manifest, which a registry may convert an OCI manifest to.
const dockerManifestMediaType = "application/vnd.docker.distribution.manifest.v2+json"

// ociSource is an OCI registry, with a package's releases at `<registry>/<prefix><namespace>/<name>:<version>`, as
// wasm-pkg-client publishes them. Its versions are the repository's tags that are semver, & are never yanked.
type ociSource struct {
	registry  string
	prefix    string
	plainHTTP bool
	client    *auth.Client
	logger    *slog.Logger
}

func newOCISource(registry, prefix string, config ociConfig, httpClient *http.Client, logger *slog.Logger) *ociSource {
	return &ociSource{
		registry:  registry,
		prefix:    prefix,
		plainHTTP: config.plainHTTP,
		client: &auth.Client{
			Client:     httpClient,
			Header:     http.Header{"User-Agent": {"doup"}},
			Cache:      auth.NewCache(),
			Credential: credentials(registry, config, logger),
		},
		logger: logger,
	}
}

func (s *ociSource) repository(name packageName) (*remote.Repository, error) {
	repository, err := remote.NewRepository(s.registry + "/" + s.prefix + name.namespace + "/" + name.name)
	if err != nil {
		return nil, err
	}
	repository.Client = s.client
	repository.PlainHTTP = s.plainHTTP
	return repository, nil
}

func (s *ociSource) versions(ctx context.Context, name packageName) ([]versionInfo, error) {
	repository, err := s.repository(name)
	if err != nil {
		return nil, err
	}
	var versions []versionInfo
	err = repository.Tags(ctx, "", func(tags []string) error {
		for _, tag := range tags {
			version, err := semver.StrictNewVersion(tag)
			if err != nil {
				s.logger.Debug("ignoring a tag that isn't a version", "repository", repository.Reference, "tag", tag)
				continue
			}
			versions = append(versions, versionInfo{version: version})
		}
		return nil
	})
	if err != nil {
		return nil, notFound(err)
	}
	return versions, nil
}

func (s *ociSource) release(ctx context.Context, name packageName, version *semver.Version) (digest, int64, error) {
	repository, err := s.repository(name)
	if err != nil {
		return digest{}, 0, err
	}
	tag := version.Original()
	if tag == "" {
		tag = version.String()
	}
	descriptor, content, err := oras.FetchBytes(ctx, repository, tag, oras.DefaultFetchBytesOptions)
	if err != nil {
		return digest{}, 0, notFound(err)
	}
	if descriptor.MediaType != ocispec.MediaTypeImageManifest && descriptor.MediaType != dockerManifestMediaType {
		return digest{}, 0, fmt.Errorf("%s:%s is a %s, not an image manifest", repository.Reference, tag,
			descriptor.MediaType)
	}
	var manifest ocispec.Manifest
	if err := json.Unmarshal(content, &manifest); err != nil {
		return digest{}, 0, fmt.Errorf("the manifest of %s:%s is invalid: %w", repository.Reference, tag, err)
	}
	layer, err := contentLayer(manifest)
	if err != nil {
		return digest{}, 0, fmt.Errorf("the manifest of %s:%s: %w", repository.Reference, tag, err)
	}
	d, err := parseDigest(layer.Digest.String())
	if err != nil {
		return digest{}, 0, fmt.Errorf("the manifest of %s:%s: %w", repository.Reference, tag, err)
	}
	return d, layer.Size, nil
}

// contentLayer is the layer holding a package's content: its `application/wasm` layer, else its first, as
// wasm-pkg-client takes the first.
func contentLayer(manifest ocispec.Manifest) (ocispec.Descriptor, error) {
	if len(manifest.Layers) == 0 {
		return ocispec.Descriptor{}, errors.New("it has no layers")
	}
	for _, layer := range manifest.Layers {
		if layer.MediaType == wasmMediaType {
			return layer, nil
		}
	}
	return manifest.Layers[0], nil
}

func (s *ociSource) open(
	ctx context.Context, name packageName, _ *semver.Version, d digest, size int64,
) (io.ReadCloser, error) {
	repository, err := s.repository(name)
	if err != nil {
		return nil, err
	}
	content, err := repository.Blobs().Fetch(ctx, ocispec.Descriptor{
		MediaType: wasmMediaType,
		Digest:    godigest.Digest(d.String()),
		Size:      size,
	})
	if err != nil {
		return nil, notFound(err)
	}
	return content, nil
}

// notFound wraps err with ErrPackageNotFound when it's the registry saying it doesn't have something.
func notFound(err error) error {
	var response *errcode.ErrorResponse
	if errors.Is(err, errdef.ErrNotFound) || (errors.As(err, &response) && response.StatusCode == http.StatusNotFound) {
		return fmt.Errorf("%w: %w", ErrPackageNotFound, err)
	}
	return err
}
