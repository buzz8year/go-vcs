// Package cliCheckout is the CLI layer for the "checkout" command: it parses
// the argument slice, validates the requested target, and delegates the actual
// switch to the core go-vcs/checkout package.
package clicheckout

import (
	"errors"
	"fmt"
	"slices"

	"go-vcs/core/checkout"
	"go-vcs/core/commit"
	"go-vcs/core/log"
	"go-vcs/storage/repo"
)

// Run handles "checkout <branch|commit>" and "checkout -b <new-branch>".
// It refuses to overwrite tracked files whose working copy differs from the
// index (dirty files); untracked files are left alone and may remain on disk
// after the switch.
func Run(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: go-vcs checkout <branch|commit> | checkout -b <new-branch>")
	}

	// "checkout -b <name>" creates the branch at the current commit, then
	// switches to it.
	if args[1] == "-b" {
		if len(args) != 3 {
			return errors.New("usage: go-vcs checkout -b <new-branch>")
		}
		newBranch := args[2]
		names, err := r.BranchNames()
		if err != nil {
			return err
		}
		if slices.Contains(names, newBranch) {
			return fmt.Errorf("branch %q already exists", newBranch)
		}
		base := commit.BaseCommitID(r)
		if base == "" {
			return errors.New("your current branch doesn't point at any commits yet")
		}
		if err := r.SetBranchTipReason(newBranch, base, "branch: Created from "+base[:12]); err != nil {
			return err
		}
		if err := checkout.SwitchTo(r, newBranch, base); err != nil {
			return err
		}
		fmt.Printf("Switched to a new branch '%s'\n", newBranch)
		return nil
	}

	if len(args) != 2 {
		return errors.New("checkout takes only one branch or commit ID")
	}
	target := args[1]

	// A commit ID switches the repository to a detached HEAD.
	if log.ValidID(target) {
		if !checkout.CommitExists(r, target) {
			return fmt.Errorf("object %q is not a commit", target)
		}
		if err := checkout.SwitchTo(r, repo.DetachedBranch, target); err != nil {
			return err
		}
		fmt.Printf("Note: switching to '%s'.\n\nYou are in 'detached HEAD' state.\n", target)
		return nil
	}

	// Otherwise the target must be an existing branch.
	names, err := r.BranchNames()
	if err != nil {
		return err
	}
	if !slices.Contains(names, target) {
		return fmt.Errorf("invalid reference: %s", target)
	}
	tip, err := r.BranchTip(target)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("branch %q doesn't point at any commits yet", target)
	}
	if !checkout.CommitExists(r, tip) {
		return fmt.Errorf("branch %q points at a missing commit", target)
	}
	return checkout.SwitchTo(r, target, tip)
}
