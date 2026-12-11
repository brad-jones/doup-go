package src

const (
	// ManagedLabel is on every container & network doup creates, eg: `docker ps -a --filter label=dev.doup.managed`.
	ManagedLabel = "dev.doup.managed"

	// SessionLabel holds the session (one per Engine) that created a container or network.
	SessionLabel = "dev.doup.session"

	// ReaperLabel is on reaper containers only, holding the session they reap. Reapers don't carry SessionLabel, so a
	// reaper never reaps itself & Prune can tell which sessions still have a live reaper.
	ReaperLabel = "dev.doup.reaper"

	// roleLabel says what a resource is for, it's only informative.
	roleLabel = "dev.doup.role"
)

const (
	roleJob     = "job"
	roleGateway = "gateway"
	roleSandbox = "sandbox"
)

// labels for a resource of session, with role.
func labels(session, role string) map[string]string {
	return map[string]string{ManagedLabel: "true", SessionLabel: session, roleLabel: role}
}
