package src

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// localSource is a local registry, a dir with each release at `<root>/<namespace>/<name>/<version>.wasm`. It has no
// yanking, & its digests are computed from the content.
type localSource struct {
	root string
}

func (s *localSource) dir(name packageName) string {
	return filepath.Join(s.root, name.namespace, name.name)
}

func (s *localSource) path(name packageName, version *semver.Version) string {
	return filepath.Join(s.dir(name), version.String()+".wasm")
}

func (s *localSource) versions(_ context.Context, name packageName) ([]versionInfo, error) {
	entries, err := os.ReadDir(s.dir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.dir(name), ErrPackageNotFound)
	}
	if err != nil {
		return nil, err
	}
	var versions []versionInfo
	for _, entry := range entries {
		stem, ok := strings.CutSuffix(entry.Name(), ".wasm")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		if version, err := semver.StrictNewVersion(stem); err == nil {
			versions = append(versions, versionInfo{version: version})
		}
	}
	return versions, nil
}

func (s *localSource) release(ctx context.Context, name packageName, version *semver.Version) (digest, int64, error) {
	content, err := s.open(ctx, name, version, digest{}, -1)
	if err != nil {
		return digest{}, 0, err
	}
	defer func() { _ = content.Close() }()
	hasher := sha256.New()
	size, err := io.Copy(hasher, content)
	if err != nil {
		return digest{}, 0, err
	}
	return digest{hex: hex.EncodeToString(hasher.Sum(nil))}, size, nil
}

func (s *localSource) open(
	_ context.Context, name packageName, version *semver.Version, _ digest, _ int64,
) (io.ReadCloser, error) {
	file, err := os.Open(s.path(name, version))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", s.path(name, version), ErrPackageNotFound)
	}
	if err != nil {
		return nil, err
	}
	return file, nil
}
