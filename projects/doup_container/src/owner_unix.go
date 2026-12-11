//go:build unix

package src

import (
	"os"
	"strconv"
	"syscall"
)

// OwnerOf is the `uid:gid` owning path, for Spec.User, so what a container writes to a mount stays owned by the
// mount's owner, not root. It's empty when path can't be read, & on platforms (eg: Windows) where Docker Desktop maps
// ownership itself.
func OwnerOf(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return strconv.FormatUint(uint64(stat.Uid), 10) + ":" + strconv.FormatUint(uint64(stat.Gid), 10)
}
