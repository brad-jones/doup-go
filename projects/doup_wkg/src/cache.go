package src

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// CacheDirEnv names doup's cache dir, packages are cached in its `plugins` subdir.
const CacheDirEnv = "DOUP_CACHE_DIR"

// DefaultCacheDir is `$DOUP_CACHE_DIR/plugins`, else `<the OS's cache dir>/doup/plugins`, eg: `~/.cache/doup/plugins`.
func DefaultCacheDir() (string, error) {
	if dir := os.Getenv(CacheDirEnv); dir != "" {
		return filepath.Join(dir, "plugins"), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoCacheDir, err)
	}
	return filepath.Join(base, "doup", "plugins"), nil
}

// packageCache is a content addressed cache of packages, shared by every doup process on the machine, at
// `<root>/sha256/<hex>.wasm`. Content is written to a temp file in the same dir & renamed into place once complete,
// so a reader never sees half a file. Safe for concurrent use, in & out of process.
type packageCache struct {
	root   string
	logger *slog.Logger
}

func (c *packageCache) path(d digest) string {
	return filepath.Join(c.root, "sha256", d.hex+".wasm")
}

// get is the path & size of the content with digest d, ok being false when it isn't cached. The content is re-hashed
// first, so a corrupt entry is never used: it's deleted instead, so that it's downloaded again.
func (c *packageCache) get(d digest) (path string, size uint64, ok bool, err error) {
	path = c.path(d)
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	hasher := sha256.New()
	n, err := io.Copy(hasher, file)
	_ = file.Close()
	if err != nil {
		return "", 0, false, err
	}
	if actual := hex.EncodeToString(hasher.Sum(nil)); actual != d.hex {
		c.logger.Warn("discarding a corrupt cached package",
			"path", path, "expected", d.String(), "actual", "sha256:"+actual)
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", 0, false, err
		}
		return "", 0, false, nil
	}
	return path, uint64(n), true, nil
}

// writer starts writing the content with digest d, which is only in the cache once its cacheWriter is finished.
func (c *packageCache) writer(d digest) (*cacheWriter, error) {
	path := c.path(d)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// In the same dir, so it can be renamed into place atomically. Its name never looks like an entry.
	file, err := os.CreateTemp(filepath.Dir(path), "."+d.hex+"-*.tmp")
	if err != nil {
		return nil, err
	}
	return &cacheWriter{file: file, path: path, hasher: sha256.New()}, nil
}

// cacheWriter writes content into the cache, see packageCache.writer. Abort it unless it's finished.
type cacheWriter struct {
	file   *os.File
	path   string
	hasher hash.Hash
	done   bool
}

func (w *cacheWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	w.hasher.Write(p[:n])
	return n, err
}

// digest is the digest of what's been written.
func (w *cacheWriter) digest() digest {
	return digest{hex: hex.EncodeToString(w.hasher.Sum(nil))}
}

// finish moves the content into place, returning its path. The caller must have checked its digest.
func (w *cacheWriter) finish() (string, error) {
	w.done = true
	temp := w.file.Name()
	err := errors.Join(w.file.Chmod(0o644), w.file.Sync(), w.file.Close())
	if err == nil {
		err = os.Rename(temp, w.path)
	}
	if err != nil {
		_ = os.Remove(temp)
		// Another process cached the same content first (eg: on Windows, where it can't be replaced while in use),
		// which is just as good.
		if info, statErr := os.Stat(w.path); statErr == nil && info.Mode().IsRegular() {
			return w.path, nil
		}
		return "", err
	}
	return w.path, nil
}

// abort discards what's been written, unless it's been finished.
func (w *cacheWriter) abort() {
	if w.done {
		return
	}
	w.done = true
	_ = w.file.Close()
	_ = os.Remove(w.file.Name())
}
