package src

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Masterminds/semver/v3"
)

// wellKnownPath is where a registry serves its metadata, see registryMetadata.
const wellKnownPath = "/.well-known/wasm-pkg/registry.json"

// metadataTimeout bounds fetching a registry's metadata.
const metadataTimeout = 30 * time.Second

// source is where a package's releases come from: an OCI registry or a local dir.
type source interface {
	// versions is every published version of a package. Fails wrapping ErrPackageNotFound when there's no such package.
	versions(ctx context.Context, name packageName) ([]versionInfo, error)
	// release is the digest & size (-1 when unknown) of a version's content.
	release(ctx context.Context, name packageName, version *semver.Version) (digest, int64, error)
	// open streams the content of a release, size being -1 when unknown. The caller checks the digest & size.
	open(ctx context.Context, name packageName, version *semver.Version, d digest, size int64) (io.ReadCloser, error)
}

// versionInfo is a published version.
type versionInfo struct {
	version *semver.Version
	yanked  bool
}

// resolver turns a config's mapping into a source, the way wasm-pkg-client does.
type resolver struct {
	httpClient *http.Client
	logger     *slog.Logger
}

// resolve is where name's releases come from under config. Fails with a context error when ctx is done.
func (r *resolver) resolve(ctx context.Context, config *Config, name packageName) (source, error) {
	mapping, ok := config.resolve(name)
	if !ok {
		return nil, fmt.Errorf("no registry is configured for the namespace %q", name.namespace)
	}
	registryConfig := config.registryConfig(mapping.registry)
	oci, ociErr := registryConfig.oci()

	backend := registryConfig.backend()
	var metadata registryMetadata
	var err error
	switch {
	case mapping.metadata != nil:
		metadata = *mapping.metadata
	case backend == localProtocol:
	default:
		metadata, err = r.fetchMetadata(ctx, mapping.registry, oci.plainHTTP)
		if err != nil {
			return nil, err
		}
	}
	if backend == "" {
		backend = metadata.protocol()
		if backend == localProtocol {
			return nil, fmt.Errorf("the metadata of registry %q may not use the local protocol", mapping.registry)
		}
		if backend == "" {
			backend = ociProtocol
		}
	}

	switch backend {
	case localProtocol:
		root, err := registryConfig.localRoot()
		if err != nil {
			return nil, fmt.Errorf("registry %q: %w", mapping.registry, err)
		}
		return &localSource{root: root}, nil
	case ociProtocol:
		if ociErr != nil {
			return nil, fmt.Errorf("registry %q: %w", mapping.registry, ociErr)
		}
		registry, prefix, err := metadata.oci()
		if err != nil {
			return nil, fmt.Errorf("the metadata of registry %q: %w", mapping.registry, err)
		}
		if registry == "" {
			registry = mapping.registry
		}
		if err := validateRegistry(registry); err != nil {
			return nil, fmt.Errorf("the metadata of registry %q: %w", mapping.registry, err)
		}
		return newOCISource(registry, prefix, oci, r.httpClient, r.logger), nil
	default:
		return nil, fmt.Errorf("registry %q uses the %q protocol, only oci & local are supported",
			mapping.registry, backend)
	}
}

// fetchMetadata fetches `https://<registry>/.well-known/wasm-pkg/registry.json` (plain HTTP when the registry's oci
// config says so). Like wasm-pkg-client, a registry without metadata, or whose metadata can't be fetched (which is
// logged), has none. Fails only when ctx is done.
func (r *resolver) fetchMetadata(ctx context.Context, registry string, plainHTTP bool) (registryMetadata, error) {
	scheme := "https"
	if plainHTTP {
		scheme = "http"
	}
	url := scheme + "://" + registry + wellKnownPath
	logger := r.logger.With("registry", registry, "url", url)
	logger.Debug("fetching registry metadata")

	metadata, err := func() (registryMetadata, error) {
		ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return registryMetadata{}, err
		}
		response, err := r.httpClient.Do(request)
		if err != nil {
			return registryMetadata{}, err
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode == http.StatusNotFound {
			logger.Debug("the registry has no metadata")
			return registryMetadata{}, nil
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			return registryMetadata{}, fmt.Errorf("response status %s", response.Status)
		}
		var parsed map[string]any
		if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&parsed); err != nil {
			return registryMetadata{}, err
		}
		return parseMetadata(parsed)
	}()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return registryMetadata{}, ctxErr
	}
	if err != nil {
		logger.Warn("failed to fetch registry metadata, using its defaults", "error", err)
		return registryMetadata{}, nil
	}
	return metadata, nil
}
