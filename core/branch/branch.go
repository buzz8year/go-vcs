// Package branch lists, creates, and deletes named branches. A branch is
// one file under vcs/branches/<name> holding the commit id it points at;
// vcs/branch holds the current branch name (or "detached" when HEAD points
// straight at a commit).
package branch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go-vcs/core/commit"
	"go-vcs/storage/file"
	"go-vcs/storage/repo"
)

// List prints every branch with its commit id, marking the current one.
func List(r *repo.Repo) error {
	names, err := r.BranchNames()
	if err != nil {
		return err
	}
	current, err := r.Branch()
	if err != nil {
		return err
	}
	if len(names) == 0 {
		fmt.Println("No branches yet.")
		return nil
	}
	slices.Sort(names)
	for _, name := range names {
		tip, err := r.BranchTip(name)
		if err != nil {
			return err
		}
		marker := "  "
		if name == current {
			marker = "* "
		}
		if tip == "" {
			fmt.Printf("%s%s (no commits)\n", marker, name)
			continue
		}
		fmt.Printf("%s%s %s…\n", marker, name, tip[:12])
	}
	if current == repo.DetachedBranch {
		head, err := r.HEAD()
		if err != nil {
			return err
		}
		if head != "" {
			fmt.Printf("* (detached HEAD) %s…\n", head[:12])
		} else {
			fmt.Println("* (detached HEAD, no commits)")
		}
	}
	return nil
}

// Create points a new branch at the current commit.
func Create(r *repo.Repo, name string) error {
	tip := commit.BaseCommitID(r)
	if tip == "" {
		return errors.New("cannot create a branch in a repository without commits")
	}
	names, err := r.BranchNames()
	if err != nil {
		return err
	}
	if slices.Contains(names, name) {
		return fmt.Errorf("branch %q already exists", name)
	}
	if err := r.SetBranchTipReason(name, tip, "branch: Created from "+tip[:12]); err != nil {
		return err
	}
	fmt.Printf("Branch %q created at %s…\n", name, tip[:12])
	return nil
}

// Delete removes a branch's ref file. The current branch and the
// branch HEAD still points at cannot be deleted while checked out.
func Delete(r *repo.Repo, name string) error {
	if err := repo.ValidateBranchName(name); err != nil {
		return err
	}
	current, err := r.Branch()
	if err != nil {
		return err
	}
	if name == current {
		return fmt.Errorf("cannot delete branch %q: it is currently checked out", name)
	}
	path := filepath.Join(r.Path(repo.BranchesDir), name)
	if !file.Exists(path) {
		return fmt.Errorf("branch %q does not exist", name)
	}
	// Record the tip this deletion drops, with ZeroID as the new value, before
	// removing the ref file. The branch's reflog is kept, so the dropped commit
	// stays named — and protected from gc until its grace period passes — and can
	// still be recovered with `go-vcs checkout <id>` or `go-vcs branch <name> <id>`.
	tip, err := r.BranchTip(name)
	if err != nil {
		return err
	}
	if err := r.AppendReflog("branches/"+name, tip, repo.ZeroID, "deleted"); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	fmt.Printf("Deleted branch %q.\n", name)
	if len(tip) >= 12 {
		fmt.Printf("  Its tip was %s…; recover it with `go-vcs checkout %s` until gc's grace period passes.\n", tip[:12], tip[:12])
	}
	return nil
}
