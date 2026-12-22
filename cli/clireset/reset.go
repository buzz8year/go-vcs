package clireset

import (
	"errors"
	"fmt"
	"strings"

	"go-vcs/core/add"
	"go-vcs/core/reset"
	"go-vcs/storage/repo"
)

// Run executes `go-vcs reset [--soft|--mixed|--hard] [<commit>]`.
func Run(r *repo.Repo, args []string) error {
	mode := "mixed"
	target := ""
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--soft", "--mixed", "--hard":
			mode = strings.TrimPrefix(args[i], "--")
		default:
			if target == "" {
				target = args[i]
			} else {
				return fmt.Errorf("unexpected argument %q (only one commit may be given)", args[i])
			}
		}
	}

	headID, err := r.HEAD()
	if err != nil {
		return err
	}

	var id string
	if target == "" {
		if headID == "" {
			return errors.New("HEAD does not point at a commit")
		}
		id = headID
	} else {
		id, err = reset.ResolveTarget(r, target)
		if err != nil {
			return err
		}
	}

	branch, err := r.Branch()
	if err != nil {
		return err
	}
	// The tip moves are logged so the commit reset rewinds past stays named in
	// the reflog and recoverable until gc's grace period passes.
	reason := "reset: moving to " + id[:12]
	if branch == repo.DetachedBranch {
		if err := r.SetHEADReason(id, reason); err != nil {
			return err
		}
	} else {
		if err := r.SetBranchTipReason(branch, id, reason); err != nil {
			return err
		}
		if err := r.SetHEADReason(id, reason); err != nil {
			return err
		}
	}

	// Capture which files were tracked before the index is rebuilt.
	var oldTracked []string
	if mode != "soft" {
		entries, err := add.Load(r)
		if err != nil {
			return err
		}
		for _, e := range entries {
			oldTracked = append(oldTracked, e.Path)
		}
	}

	switch mode {
	case "soft":
		// Index and working files are left untouched.
	case "mixed":
		if err := reset.RebuildIndex(r, id); err != nil {
			return err
		}
	case "hard":
		if err := reset.RebuildIndex(r, id); err != nil {
			return err
		}
		if err := reset.WriteWorktree(r, id, oldTracked); err != nil {
			return err
		}
	}

	if branch == repo.DetachedBranch {
		fmt.Printf("HEAD detached at %s (%s)\n", reset.ShortID(id), mode)
	} else {
		fmt.Printf("Reset %s branch %s to %s (%s)\n", mode, branch, reset.ShortID(id), mode)
	}
	return nil
}
