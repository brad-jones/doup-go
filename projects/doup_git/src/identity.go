package src

// Identity is who commits made by doup are attributed to, as both author and committer.
type Identity struct {
	Name  string
	Email string
}

// DefaultIdentity is `doup[bot] <doup[bot]@users.noreply.github.com>`, the identity every clone commits as.
func DefaultIdentity() Identity {
	return Identity{Name: "doup[bot]", Email: "doup[bot]@users.noreply.github.com"}
}

// env is the environment that makes git record this identity, whatever the user's config says.
func (i Identity) env() []string {
	return []string{
		"GIT_AUTHOR_NAME=" + i.Name,
		"GIT_AUTHOR_EMAIL=" + i.Email,
		"GIT_COMMITTER_NAME=" + i.Name,
		"GIT_COMMITTER_EMAIL=" + i.Email,
	}
}
