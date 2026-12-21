// Package cliLog is the CLI layer for the "merge" command: it parses the
// argument slice and delegates the actual merging to the core go-vcs/merge package.
package climerge

import (
	"errors"
	"fmt"

	"go-vcs/core/commit"
	"go-vcs/core/merge"
	"go-vcs/storage/repo"
)

// Run merges branch `source` into the current branch. args is the CLI argv
// slice: args[1] is the source branch or commit id.
func Run(r *repo.Repo, args []string) error {
	var source string
	if len(args) > 1 {
		source = args[1]
	}
	if err := merge.ValidateSource(r, source); err != nil {
		return err
	}

	oursID := commit.BaseCommitID(r)
	if oursID == "" {
		return errors.New("nothing to merge into (no commits on the current branch)")
	}
	theirsID, err := merge.Resolve(r, source)
	if err != nil {
		return err
	}
	if theirsID == "" {
		return fmt.Errorf("branch %q has no commits", source)
	}
	if theirsID == oursID {
		fmt.Println("Already up to date.")
		return nil
	}

	// Reject the merge if the working tree or index has uncommitted changes.
	if changed, reason, err := commit.LocalChanges(r); err != nil {
		return err
	} else if changed {
		return fmt.Errorf("local changes would be lost: %s (commit or reset them first)", reason)
	}

	branch, _ := r.Branch()
	isBranch := branch != repo.DetachedBranch

	return merge.ThreeWay(r, merge.MergeBase(r, oursID, theirsID), oursID, theirsID, source, isBranch)
}
