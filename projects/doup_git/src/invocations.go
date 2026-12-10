package src

import (
	"strconv"
)

// Secrets only ever go in git's environment, never in its args where `ps` can show them.

// authEnv is the environment that makes git reach url with auth, through agent for SSHAuth.
func authEnv(url string, auth Auth, agent *sshAgent) ([]string, error) {
	var env []string
	if https, ok := auth.(HTTPSAuth); ok {
		remote, err := parseRemoteURL(url)
		if err != nil {
			return nil, err
		}
		key := remote.extraHeaderKey()
		if key == "" {
			return nil, &InvalidURLError{URL: RedactURL(url)}
		}
		env = append(env,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0="+key,
			"GIT_CONFIG_VALUE_0="+basicAuthHeader(https.User, https.Pass),
		)
	}
	if agent != nil {
		sshEnv, err := agent.env()
		if err != nil {
			return nil, err
		}
		env = append(env, sshEnv...)
	}
	return env, nil
}

// remoteInvocation runs args in repo with what it takes to reach its origin.
func remoteInvocation(repo *ClonedRepo, agent *sshAgent, args ...string) (invocation, error) {
	env, err := authEnv(repo.url, repo.auth, agent)
	if err != nil {
		return invocation{}, err
	}
	return invocation{args: args, env: env, dir: repo.path}, nil
}

// localInvocation runs args in repo, without reaching its origin.
func localInvocation(repo *ClonedRepo, args ...string) invocation {
	return invocation{args: args, dir: repo.path}
}

func cloneInvocation(options CloneOptions, agent *sshAgent) (invocation, error) {
	args := []string{"clone", "--quiet"}
	if options.Depth > 0 {
		args = append(args, "--depth="+strconv.Itoa(options.Depth))
	}
	args = append(args, "--", options.URL, options.Destination)
	env, err := authEnv(options.URL, options.Auth, agent)
	if err != nil {
		return invocation{}, err
	}
	return invocation{args: args, env: env}, nil
}

// lsRemoteTipsInvocation asks origin for its HEAD & the tip of branch, unless it is empty.
func lsRemoteTipsInvocation(repo *ClonedRepo, branch string, agent *sshAgent) (invocation, error) {
	args := []string{"ls-remote", "--symref", "origin", "HEAD"}
	if branch != "" {
		args = append(args, "refs/heads/"+branch)
	}
	return remoteInvocation(repo, agent, args...)
}

func lsRemoteHeadsInvocation(repo *ClonedRepo, agent *sshAgent) (invocation, error) {
	return remoteInvocation(repo, agent, "ls-remote", "--symref", "origin", "HEAD", "refs/heads/*")
}

// fetchBranchInvocation fetches the commits on branch that are not on exclude, without file contents.
func fetchBranchInvocation(repo *ClonedRepo, branch, exclude string, agent *sshAgent) (invocation, error) {
	return remoteInvocation(repo, agent,
		"fetch",
		"--quiet",
		"--no-tags",
		"--filter=blob:none",
		"--shallow-exclude=refs/heads/"+exclude,
		"origin",
		"+refs/heads/"+branch+":refs/remotes/origin/"+branch,
	)
}

// deleteInvocation deletes branch on origin while it is at lease. `--no-verify` as the user's `pre-push` hook (eg:
// from a global `core.hooksPath`) must never run.
func deleteInvocation(repo *ClonedRepo, branch, lease string, agent *sshAgent) (invocation, error) {
	dst := "refs/heads/" + branch
	return remoteInvocation(repo, agent,
		"push", "--quiet", "--no-verify", "--force-with-lease="+dst+":"+lease, "origin", ":"+dst,
	)
}

// worktreeInvocation runs args in worktree as the clone's identity, with an empty hooks path so none of the user's
// hooks run.
func worktreeInvocation(worktree *Worktree, args ...string) invocation {
	return invocation{
		args: append([]string{"-c", "core.hooksPath=" + worktree.hooksPath()}, args...),
		env:  worktree.repo.identity.env(),
		dir:  worktree.path,
	}
}

func worktreeAddInvocation(worktree *Worktree) invocation {
	inv := worktreeInvocation(worktree,
		"worktree", "add", "--quiet", "--no-track", "-B", worktree.branch, worktree.path, "HEAD",
	)
	inv.dir = worktree.repo.path
	return inv
}

func worktreeRemoveInvocation(worktree *Worktree) invocation {
	inv := worktreeInvocation(worktree, "worktree", "remove", "--force", worktree.path)
	inv.dir = worktree.repo.path
	return inv
}

func commitInvocation(worktree *Worktree, message string) invocation {
	return worktreeInvocation(worktree,
		"-c", "commit.gpgsign=false", "commit", "--quiet", "--no-verify", "--message="+message,
	)
}

// pushInvocation pushes the exact commit id to the worktree's branch on origin, as long as origin's branch is still
// at lease, or does not exist when lease is empty.
func pushInvocation(worktree *Worktree, id, lease string, agent *sshAgent) (invocation, error) {
	dst := "refs/heads/" + worktree.branch
	inv := worktreeInvocation(worktree,
		"push", "--quiet", "--no-verify", "--force-with-lease="+dst+":"+lease, "origin", id+":"+dst,
	)
	env, err := authEnv(worktree.repo.url, worktree.repo.auth, agent)
	if err != nil {
		return invocation{}, err
	}
	inv.env = append(inv.env, env...)
	return inv, nil
}
