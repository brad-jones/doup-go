package src

import (
	"errors"
	"io"
	"io/fs"
	"sync/atomic"

	"github.com/samyfodil/wazy/sys"
)

// errNotGranted is what any I/O gets before a session is granted its policy, ie: within `configure`.
var errNotGranted = errors.New("doup: no I/O is permitted in configure")

// gate holds a session's I/O back until it's granted, once the plugin's `configure` has returned. Everything a
// session's guest can reach (its stdio, HTTP, files & host-api.run) checks it on every use, as wazy's WASI config is
// fixed when an instance is made.
type gate struct {
	granted atomic.Bool
}

func (g *gate) grant() {
	g.granted.Store(true)
}

func (g *gate) open() bool {
	return g.granted.Load()
}

// gatedWriter is a guest's stdout or stderr. Until the gate is open what's written is discarded rather than failed,
// as wazy's WASI 0.2 host traps the guest when its stdout fails.
type gatedWriter struct {
	gate *gate
	w    io.Writer
}

func (w *gatedWriter) Write(p []byte) (int, error) {
	if !w.gate.open() {
		return len(p), nil
	}
	return w.w.Write(p)
}

// mountFS is a dir mounted into a guest: refused (EACCES) until the gate is open & read-only when asked, refusing
// any open that would write as open(2) on a read-only file system does.
//
// The one exception is a stat of the mount itself, which before the gate opens is a bare directory (see rootStat).
type mountFS struct {
	fs       sys.FS
	gate     *gate
	readOnly bool
}

var _ sys.FS = (*mountFS)(nil)

func (m *mountFS) check(write bool) sys.Errno {
	if !m.gate.open() {
		return sys.EACCES
	}
	if write && m.readOnly {
		return sys.EROFS
	}
	return 0
}

func (m *mountFS) OpenFile(path string, flag sys.Oflag, perm fs.FileMode) (sys.File, sys.Errno) {
	if errno := m.check(false); errno != 0 {
		return nil, errno
	}
	if !m.readOnly {
		return m.fs.OpenFile(path, flag, perm)
	}
	switch flag & (sys.O_RDONLY | sys.O_WRONLY | sys.O_RDWR) {
	case sys.O_WRONLY, sys.O_RDWR:
		if flag&sys.O_DIRECTORY != 0 {
			return nil, sys.EISDIR
		}
		return nil, sys.EROFS
	}
	if flag&sys.O_TRUNC != 0 {
		return nil, sys.EROFS
	}
	creat, excl := flag&sys.O_CREAT != 0, flag&sys.O_EXCL != 0
	file, errno := m.fs.OpenFile(path, flag&^(sys.O_CREAT|sys.O_EXCL), perm)
	switch {
	case errno == sys.ENOENT && creat:
		return nil, sys.EROFS
	case errno != 0:
		return nil, errno
	case creat && excl:
		_ = file.Close()
		return nil, sys.EEXIST
	}
	return file, 0
}

// rootStat is what a stat of the mount itself gets before the gate opens: only that it's a directory, nothing about
// the real one. WASI 0.2's preview1 adapter (which componentize-go's Go components run on) checks the type of every
// preopen the first time the guest touches a file descriptor, & Go's runtime does so as it starts, ie: when the
// instance is made, before `configure`. The adapter traps when that check fails.
func (m *mountFS) rootStat(path string) (sys.Stat_t, bool) {
	if m.gate.open() || (path != "." && path != "") {
		return sys.Stat_t{}, false
	}
	return sys.Stat_t{Mode: fs.ModeDir | 0o555}, true
}

func (m *mountFS) Lstat(path string) (sys.Stat_t, sys.Errno) {
	if st, ok := m.rootStat(path); ok {
		return st, 0
	}
	if errno := m.check(false); errno != 0 {
		return sys.Stat_t{}, errno
	}
	return m.fs.Lstat(path)
}

func (m *mountFS) Stat(path string) (sys.Stat_t, sys.Errno) {
	if st, ok := m.rootStat(path); ok {
		return st, 0
	}
	if errno := m.check(false); errno != 0 {
		return sys.Stat_t{}, errno
	}
	return m.fs.Stat(path)
}

func (m *mountFS) Readlink(path string) (string, sys.Errno) {
	if errno := m.check(false); errno != 0 {
		return "", errno
	}
	return m.fs.Readlink(path)
}

func (m *mountFS) Mkdir(path string, perm fs.FileMode) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Mkdir(path, perm)
}

func (m *mountFS) Chmod(path string, perm fs.FileMode) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Chmod(path, perm)
}

func (m *mountFS) Rename(from, to string) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Rename(from, to)
}

func (m *mountFS) Rmdir(path string) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Rmdir(path)
}

func (m *mountFS) Link(oldPath, newPath string) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Link(oldPath, newPath)
}

func (m *mountFS) Symlink(oldPath, linkName string) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Symlink(oldPath, linkName)
}

func (m *mountFS) Unlink(path string) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Unlink(path)
}

func (m *mountFS) Utimens(path string, atim, mtim int64) sys.Errno {
	if errno := m.check(true); errno != 0 {
		return errno
	}
	return m.fs.Utimens(path, atim, mtim)
}
