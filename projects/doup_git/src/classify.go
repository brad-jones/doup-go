package src

import (
	"strings"
)

// git exits 128 for nearly everything, so the cause of a failure has to be read from its stderr, which baseEnv keeps
// in English.

// classifyFailure recognises failures reaching url that any command talking to a remote can have.
func classifyFailure(url, stderr string) error {
	url = RedactURL(url)
	lower := strings.ToLower(stderr)
	has := func(needles ...string) bool {
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				return true
			}
		}
		return false
	}

	switch {
	case has(
		"authentication failed",
		"could not read username",
		"could not read password",
		"terminal prompts disabled",
		"invalid username or password",
		"permission denied (publickey",
		"returned error: 401",
		"returned error: 403",
	):
		return &AuthenticationFailedError{URL: url}
	case has("repository not found", "does not appear to be a git repository", "returned error: 404"),
		has("fatal: repository '") && has("' not found"):
		return &RepositoryNotFoundError{URL: url}
	case has(
		"could not resolve host",
		"connection refused",
		"timed out",
		"network is unreachable",
		"unable to access",
		"could not read from remote repository",
	):
		return &RemoteUnreachableError{URL: url, Reason: lastLine(stderr)}
	default:
		return nil
	}
}

// classifyCloneFailure recognises the failures only a clone can have, falling back to classifyFailure.
func classifyCloneFailure(options CloneOptions) classifier {
	return func(stderr string) error {
		if strings.Contains(strings.ToLower(stderr), "already exists and is not an empty directory") {
			return &DestinationNotEmptyError{Path: options.Destination}
		}
		return classifyFailure(options.URL, stderr)
	}
}

// classifyFetchBranchFailure recognises the failures only fetching a branch can have, falling back to
// classifyFailure.
func classifyFetchBranchFailure(url, branch string) classifier {
	return func(stderr string) error {
		lower := strings.ToLower(stderr)
		switch {
		// The first is git's own message; smart HTTP (eg: GitHub) only reports the broken response.
		case strings.Contains(lower, "no commits selected for shallow requests"),
			strings.Contains(lower, "error processing shallow info"):
			return &noUniqueCommitsError{branch: branch}
		case strings.Contains(lower, "couldn't find remote ref"):
			return &BranchNotFoundError{Branch: branch}
		default:
			return classifyFailure(url, stderr)
		}
	}
}

// classifyPushFailure recognises the failures only a push can have, falling back to classifyFailure.
//
// git reports each refused ref as ` ! [rejected] <src> -> <dst> (<reason>)`, or `[remote rejected]` when the remote
// refused it, even with `--quiet`.
func classifyPushFailure(url, branch string) classifier {
	return func(stderr string) error {
		for line := range strings.Lines(stderr) {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "! [") || !strings.Contains(line, "rejected]") {
				continue
			}
			reason := line
			if open := strings.LastIndexByte(line, '('); open >= 0 && strings.HasSuffix(line, ")") {
				reason = line[open+1 : len(line)-1]
			}
			if reason == "stale info" {
				return &StaleLeaseError{Branch: branch}
			}
			return &PushRejectedError{Branch: branch, Reason: reason}
		}
		return classifyFailure(url, stderr)
	}
}

// classifyNotARepo recognises git refusing to run outside a working tree.
func classifyNotARepo(dir string) classifier {
	return func(stderr string) error {
		lower := strings.ToLower(stderr)
		for _, message := range []string{
			"not a git repository",
			"must be run in a work tree",
			"cannot use bare repository",
		} {
			if strings.Contains(lower, message) {
				return &NotARepoError{Path: dir}
			}
		}
		return nil
	}
}

// lastLine is the last line of stderr with anything in it, without git's `fatal: ` prefix.
func lastLine(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return strings.TrimPrefix(line, "fatal: ")
		}
	}
	return ""
}
