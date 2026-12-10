package src

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// BranchStatus is who has committed to one of origin's branches & how it relates to the default branch, see
// ClonedRepo.BranchStatus.
type BranchStatus struct {
	// Authors is the email addresses of the authors of the branch's own commits (those not on the default branch),
	// sorted & free of duplicates, like `git log --format=%ae` without applying a mailmap. Empty when the branch has no
	// commits of its own.
	Authors []string

	// Behind is whether the branch does not contain the default branch's tip, so a pull request from it is not tested
	// against the latest default branch. A branch is not behind when its tip is the default branch's tip, or when one
	// of its own commits has the default branch's tip as a parent (built on top of it, or merged it in). Every other
	// branch is behind, including one with no commits of its own (eg: merged).
	Behind bool
}

// BranchStatus fetches the commits origin's branch has on top of origin's default branch, then reports who authored
// them & whether the branch is behind, whatever state the clone is in (shallow, single-branch, branch created or
// force-pushed since cloning).
//
// Only those commits are fetched, & without file contents, into `refs/remotes/origin/<branch>`: like `git fetch
// --filter=blob:none --shallow-exclude=refs/heads/<default>`. The clone therefore becomes a partial clone
// (`remote.origin.promisor`). Shallow boundaries are per commit, so a merge of the default branch into the branch is a
// boundary & the commits behind it are not fetched: the merge's author is listed, the authors before it are not.
//
// When the branch's tip is the default branch's tip (including the default branch itself) nothing is fetched. A
// branch strictly behind the default branch is not an error: it has no authors & is behind.
//
// Fails with ErrEmptyBranch for a blank branch, or a BranchNotFoundError when origin has no such branch.
func (r *ClonedRepo) BranchStatus(ctx context.Context, branch string) (BranchStatus, error) {
	if isBlank(branch) {
		return BranchStatus{}, ErrEmptyBranch
	}
	tips, err := r.remoteTips(ctx, branch)
	if err != nil {
		return BranchStatus{}, err
	}
	return r.statusAt(ctx, branch, tips)
}

// BranchStatusIsolated is BranchStatus with the tips heads (from RemoteHeads) has, fetching into a throwaway
// repository rather than this clone, which is left untouched. So, unlike every other operation, it may run alongside
// anything else, including other calls to it & operations on this clone.
//
// The throwaway repository reaches origin with this clone's URL & credentials, & is deleted before returning. Nothing
// is created, or fetched, when branch is at the default branch's tip. As no tracking ref is left behind to lease a
// later deletion, pass the tip in heads to DeleteRemoteBranchAt.
//
// When branch has moved since heads was listed, its new commits are what's fetched, but whether it is behind is still
// judged against the default branch's tip in heads.
//
// Fails as BranchStatus does, with a BranchNotFoundError when heads has no such branch, or it has been deleted since.
func (r *ClonedRepo) BranchStatusIsolated(ctx context.Context, branch string, heads RemoteHeads) (BranchStatus, error) {
	if isBlank(branch) {
		return BranchStatus{}, ErrEmptyBranch
	}
	tips := heads.tips(branch)
	if tips.branchTip == "" {
		return BranchStatus{}, &BranchNotFoundError{Branch: branch}
	}
	if tips.branchTip == tips.defaultTip {
		return BranchStatus{}, nil
	}
	dir, err := os.MkdirTemp("", "doup-inspect-")
	if err != nil {
		return BranchStatus{}, fmt.Errorf("create a scratch repository: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	scratch, err := r.initScratch(ctx, dir)
	if err != nil {
		return BranchStatus{}, err
	}
	return scratch.statusAt(ctx, branch, tips)
}

// initScratch creates an empty repository at dir whose origin is this clone's & whose object format is this clone's,
// with nothing checked out. Like `git init --object-format=<this clone's> <dir>` then `git remote add origin <url>`.
func (r *ClonedRepo) initScratch(ctx context.Context, dir string) (*ClonedRepo, error) {
	format, err := run(ctx, localInvocation(r, "rev-parse", "--show-object-format"), nil)
	if err != nil {
		return nil, err
	}
	scratch := &ClonedRepo{path: dir, url: r.url, auth: r.auth, identity: r.identity}
	// A clone records a relative local path as an absolute one, so the scratch reaches it from anywhere.
	if isLocalRelative(r.url, filepath.IsAbs) {
		if scratch.url, err = filepath.Abs(r.url); err != nil {
			return nil, fmt.Errorf("resolve the clone's origin: %w", err)
		}
	}
	// No template, so none of the user's hooks are installed to run while fetching.
	formatArg := "--object-format=" + strings.TrimSpace(string(format))
	if _, err := run(ctx, localInvocation(r, "init", "--quiet", "--template=", formatArg, "--", dir), nil); err != nil {
		return nil, err
	}
	if _, err := run(ctx, localInvocation(scratch, "remote", "add", "--", "origin", scratch.url), nil); err != nil {
		return nil, err
	}
	return scratch, nil
}

func (r *ClonedRepo) statusAt(ctx context.Context, branch string, tips remoteTips) (BranchStatus, error) {
	if tips.branchTip == "" {
		return BranchStatus{}, &BranchNotFoundError{Branch: branch}
	}
	if tips.branchTip == tips.defaultTip {
		return BranchStatus{}, nil
	}
	err := r.fetchBranch(ctx, branch, tips.defaultBranch)
	if _, merged := errors.AsType[*noUniqueCommitsError](err); merged {
		return BranchStatus{Behind: true}, nil
	}
	if err != nil {
		return BranchStatus{}, err
	}
	commits, err := r.branchCommits(ctx, branch)
	if err != nil {
		return BranchStatus{}, err
	}
	// The fetch stops where the branch leaves the default branch, but raw commits keep their parent ids, so a commit
	// built on (or merging in) the current default tip still names it.
	status := BranchStatus{Behind: true}
	for _, commit := range commits {
		status.Authors = append(status.Authors, commit.authorEmail)
		if slices.Contains(commit.parents, tips.defaultTip) {
			status.Behind = false
		}
	}
	slices.Sort(status.Authors)
	status.Authors = slices.Compact(status.Authors)
	return status, nil
}

// fetchBranch fetches the commits on origin's branch that are not on its exclude branch, without file contents, into
// `refs/remotes/origin/<branch>`.
func (r *ClonedRepo) fetchBranch(ctx context.Context, branch, exclude string) error {
	build := func(repo *ClonedRepo, agent *sshAgent) (invocation, error) {
		return fetchBranchInvocation(repo, branch, exclude, agent)
	}
	_, err := r.runRemote(ctx, build, classifyFetchBranchFailure(r.url, branch))
	return err
}

// branchCommits lists the commits reachable from the clone's `refs/remotes/origin/<branch>`, newest first like `git
// rev-list`, without reaching origin.
func (r *ClonedRepo) branchCommits(ctx context.Context, branch string) ([]commit, error) {
	ids, err := run(ctx, localInvocation(r, "rev-list", "refs/remotes/origin/"+branch, "--"), nil)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	// Raw objects, as `git log` hides the parents of commits on a shallow boundary.
	inv := localInvocation(r, "cat-file", "--batch")
	inv.stdin = ids
	objects, err := run(ctx, inv, nil)
	if err != nil {
		return nil, err
	}
	return parseCatFileBatch(objects)
}
