//go:build !unix

package src

// OwnerOf is the `uid:gid` owning path, for Spec.User, so what a container writes to a mount stays owned by the
// mount's owner, not root. It's empty when path can't be read, & on platforms (eg: Windows) where Docker Desktop maps
// ownership itself.
func OwnerOf(string) string {
	return ""
}
