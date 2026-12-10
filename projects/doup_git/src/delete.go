package src

import (
	"context"
	"errors"
)

// DeleteRemoteBranch deletes branch on origin, like `git push --force-with-lease origin :<branch>`, unless someone
// has pushed to it since doup last looked at it.
//
// The lease is the tip last fetched into the clone's `refs/remotes/origin/<branch>` (eg: by BranchStatus), so a
// branch vetted before deleting it is only deleted while it still holds what was vetted. A branch that was never
// fetched is leased at the tip origin has just before deleting it. The clone's `refs/remotes/origin/<branch>` is
// deleted too, if it has one, as push only prunes it when the fetch refspec covers it, which a shallow (so
// single-branch) clone's does not.
//
// A branch that does not exist on origin, or that someone else deletes meanwhile, is not an error: there is nothing
// left to delete. `pre-push` hooks never run.
//
// Fails with:
//   - ErrEmptyBranch or an InvalidBranchError when branch is not a valid name.
//   - A DeleteDefaultBranchError when branch is origin's default branch.
//   - A StaleLeaseError when origin's branch has moved since it was last fetched.
//   - A PushRejectedError when origin refuses the deletion, eg: it is protected.
func (r *ClonedRepo) DeleteRemoteBranch(ctx context.Context, branch string) error {
	if err := validateBranch(ctx, branch); err != nil {
		return err
	}
	tips, err := r.remoteTips(ctx, branch)
	if err != nil {
		return err
	}
	if tips.defaultBranch == branch {
		return &DeleteDefaultBranchError{Branch: branch}
	}
	if tips.branchTip == "" {
		return nil
	}
	lease, fetched, err := r.trackingTip(ctx, branch)
	if err != nil {
		return err
	}
	if !fetched {
		lease = tips.branchTip
	}
	return r.deleteRemoteBranchAt(ctx, branch, lease)
}

// DeleteRemoteBranchAt is DeleteRemoteBranch with the lease given rather than looked up: origin's branch is only
// deleted while it is still at lease. Pass the tip the branch was vetted at, eg: by BranchStatusIsolated.
//
// origin is only reached to push the deletion (& to check the branch is gone, should the lease fail), so origin's
// default branch is not looked up & refused here, unlike DeleteRemoteBranch. Most remotes refuse to delete it
// themselves. The clone is only written to when it has a tracking ref for branch to delete.
func (r *ClonedRepo) DeleteRemoteBranchAt(ctx context.Context, branch, lease string) error {
	if err := validateBranch(ctx, branch); err != nil {
		return err
	}
	return r.deleteRemoteBranchAt(ctx, branch, lease)
}

func (r *ClonedRepo) deleteRemoteBranchAt(ctx context.Context, branch, lease string) error {
	err := r.deleteRemoteBranch(ctx, branch, lease)
	if _, stale := errors.AsType[*StaleLeaseError](err); !stale {
		return err
	}
	// A lease also fails when the branch is already gone, which is what was wanted.
	tips, tipsErr := r.remoteTips(ctx, branch)
	if tipsErr != nil {
		return tipsErr
	}
	if tips.branchTip == "" {
		return nil
	}
	return err
}

// deleteRemoteBranch deletes branch on origin as long as it is still at lease, then the clone's
// `refs/remotes/origin/<branch>` if it has it.
func (r *ClonedRepo) deleteRemoteBranch(ctx context.Context, branch, lease string) error {
	build := func(repo *ClonedRepo, agent *sshAgent) (invocation, error) {
		return deleteInvocation(repo, branch, lease, agent)
	}
	if _, err := r.runRemote(ctx, build, classifyPushFailure(r.url, branch)); err != nil {
		return err
	}
	// Only deleted when there is one, as deleting a ref locks `packed-refs`, which concurrent deletes would fight over.
	if _, tracked, err := r.trackingTip(ctx, branch); err != nil || !tracked {
		return err
	}
	_, err := run(ctx, localInvocation(r, "update-ref", "-d", "refs/remotes/origin/"+branch), nil)
	return err
}
