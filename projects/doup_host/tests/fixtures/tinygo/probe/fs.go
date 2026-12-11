package probe

import (
	"fmt"
	"strings"

	"go.bytecodealliance.org/cm"

	"github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/wasi/filesystem/preopens"
	fstypes "github.com/brad-jones/doup-go/projects/doup_host/tests/fixtures/tinygo/gen/wasi/filesystem/types"
)

// TinyGo's os package reads & writes files with wasi:filesystem's descriptor.read & descriptor.write, which wazy's
// WASI 0.2 host doesn't implement (yet), so the probes do their file I/O through read-via-stream & write-via-stream
// instead, see ../../README.md.

// ReadFile reads the file at path, an absolute path within a preopened dir.
func ReadFile(path string) ([]byte, error) {
	dir, rel, err := preopen(path)
	if err != nil {
		return nil, err
	}
	opened := dir.OpenAt(fstypes.PathFlagsSymlinkFollow, rel, 0, fstypes.DescriptorFlagsRead)
	if opened.IsErr() {
		return nil, fmt.Errorf("open %s: %s", path, opened.Err().String())
	}
	file := *opened.OK()
	defer file.ResourceDrop()
	stream := file.ReadViaStream(0)
	if stream.IsErr() {
		return nil, fmt.Errorf("read %s: %s", path, stream.Err().String())
	}
	defer stream.OK().ResourceDrop()
	var data []byte
	for {
		chunk := stream.OK().BlockingRead(64 * 1024)
		if chunk.IsErr() {
			if chunk.Err().Closed() {
				return data, nil
			}
			return nil, fmt.Errorf("read %s failed", path)
		}
		data = append(data, chunk.OK().Slice()...)
	}
}

// WriteFile creates or truncates the file at path, an absolute path within a preopened dir, & writes data to it.
func WriteFile(path string, data []byte) error {
	dir, rel, err := preopen(path)
	if err != nil {
		return err
	}
	opened := dir.OpenAt(
		fstypes.PathFlagsSymlinkFollow,
		rel,
		fstypes.OpenFlagsCreate|fstypes.OpenFlagsTruncate,
		fstypes.DescriptorFlagsWrite,
	)
	if opened.IsErr() {
		return fmt.Errorf("open %s: %s", path, opened.Err().String())
	}
	file := *opened.OK()
	defer file.ResourceDrop()
	stream := file.WriteViaStream(0)
	if stream.IsErr() {
		return fmt.Errorf("write %s: %s", path, stream.Err().String())
	}
	defer stream.OK().ResourceDrop()
	// blocking-write-and-flush takes at most 4096 bytes at a time.
	for len(data) > 0 {
		n := min(len(data), 4096)
		if written := stream.OK().BlockingWriteAndFlush(cm.ToList(data[:n])); written.IsErr() {
			return fmt.Errorf("write %s failed", path)
		}
		data = data[n:]
	}
	return nil
}

// preopen is the preopened dir path is in & path relative to it.
func preopen(path string) (fstypes.Descriptor, string, error) {
	for _, entry := range preopens.GetDirectories().Slice() {
		dir, name := entry.F0, entry.F1
		if rel, ok := strings.CutPrefix(path, strings.TrimSuffix(name, "/")+"/"); ok {
			return dir, rel, nil
		}
	}
	return 0, "", fmt.Errorf("%s is not in a preopened dir", path)
}
