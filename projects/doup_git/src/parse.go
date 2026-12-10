package src

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// RemoteHeads is what origin says about its default branch and every one of its branches, all from one request, see
// ClonedRepo.RemoteHeads.
type RemoteHeads struct {
	// DefaultBranch is the short name of the branch origin's `HEAD` points at, eg: `main`.
	DefaultBranch string
	// DefaultTip is the full hex id of the commit at the tip of the default branch.
	DefaultTip string
	// BranchTips is the full hex id of the commit at the tip of every branch, by short name, the default branch
	// included.
	BranchTips map[string]string
}

// Branches is the short names of every branch on origin, sorted.
func (h RemoteHeads) Branches() []string {
	return slices.Sorted(maps.Keys(h.BranchTips))
}

// remoteTips is what origin says about its default branch and, optionally, one other branch.
type remoteTips struct {
	defaultBranch string
	defaultTip    string
	// branchTip is the tip of the requested branch, empty when it does not exist.
	branchTip string
}

// tips narrows these heads down to the default branch & branch.
func (h RemoteHeads) tips(branch string) remoteTips {
	return remoteTips{defaultBranch: h.DefaultBranch, defaultTip: h.DefaultTip, branchTip: h.BranchTips[branch]}
}

// parseRemoteHeads reads `git ls-remote --symref origin HEAD <patterns>...` output, false when `HEAD` does not point
// at a branch with a commit.
func parseRemoteHeads(stdout string) (RemoteHeads, bool) {
	heads := RemoteHeads{BranchTips: map[string]string{}}
	var hasDefaultBranch, hasDefaultTip bool
	for line := range strings.Lines(stdout) {
		value, name, ok := strings.Cut(strings.TrimRight(line, " \t\r\n"), "\t")
		if !ok {
			continue
		}
		if target, isSymref := strings.CutPrefix(value, "ref: "); isSymref {
			if name == "HEAD" {
				heads.DefaultBranch, hasDefaultBranch = strings.CutPrefix(target, "refs/heads/")
			}
		} else if name == "HEAD" {
			heads.DefaultTip, hasDefaultTip = value, true
		} else if branch, isBranch := strings.CutPrefix(name, "refs/heads/"); isBranch {
			heads.BranchTips[branch] = value
		}
	}
	return heads, hasDefaultBranch && hasDefaultTip
}

// commit is the part of a raw commit object doup needs, see parseCommit.
type commit struct {
	authorEmail string
	parents     []string
}

// parseCommit reads the raw bytes of commit object id: its headers, a blank line, then its message.
//
// The parents are read from the object itself, so they are known even for a commit on a shallow boundary, whose
// parents were never fetched (& which `git log` shows without parents).
func parseCommit(id string, raw []byte) (commit, error) {
	headers, _, _ := bytes.Cut(raw, []byte("\n\n"))
	var parsed commit
	var author []byte
	// Continuation lines of multi-line headers (eg: `gpgsig`) start with a space, so never match.
	for line := range bytes.Lines(headers) {
		line = bytes.TrimSuffix(line, []byte("\n"))
		if parent, ok := bytes.CutPrefix(line, []byte("parent ")); ok {
			parsed.parents = append(parsed.parents, strings.TrimSpace(string(parent)))
		} else if ident, ok := bytes.CutPrefix(line, []byte("author ")); ok && author == nil {
			author = ident
		}
	}
	// The email runs from the first `<` to the next `>`, as git reads it.
	_, rest, hasOpen := bytes.Cut(author, []byte("<"))
	email, _, hasClose := bytes.Cut(rest, []byte(">"))
	if !hasOpen || !hasClose {
		return commit{}, &InvalidCommitError{ID: id}
	}
	parsed.authorEmail = strings.ToValidUTF8(string(email), "\uFFFD")
	return parsed, nil
}

// parseCatFileBatch reads `git cat-file --batch` output: per object, `<id> <type> <size>\n<content>\n`.
func parseCatFileBatch(stdout []byte) ([]commit, error) {
	var commits []commit
	for len(stdout) > 0 {
		header, rest, _ := bytes.Cut(stdout, []byte("\n"))
		fields := strings.Split(string(header), " ")
		id := fields[0]
		if len(fields) != 3 || fields[1] != "commit" {
			return nil, &InvalidCommitError{ID: id}
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size > len(rest) {
			return nil, &InvalidCommitError{ID: id}
		}
		parsed, err := parseCommit(id, rest[:size])
		if err != nil {
			return nil, err
		}
		commits = append(commits, parsed)
		stdout = rest[size:]
		stdout = stdout[min(1, len(stdout)):]
	}
	return commits, nil
}
