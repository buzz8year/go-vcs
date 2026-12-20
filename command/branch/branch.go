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

	commitcmd "go-vcs/command/commit"
	"go-vcs/file"
	"go-vcs/repo"
)

// Run handles "branch" (list), "branch <name>" (create at the current
// commit), and "branch -d <name>" (delete).
func Run(r *repo.Repo, args []string) error {
	switch {
	case len(args) == 1:
		return list(r)
	case len(args) == 2 && args[1] == "-d":
		return errors.New("usage: go-vcs branch -d <name>")
	case len(args) == 3 && args[1] == "-d":
		return deleteBranch(r, args[2])
	case len(args) == 2:
		return create(r, args[1])
	default:
		return errors.New(`usage: go-vcs branch | branch <name> | branch -d <name>`)
	}
}

// list prints every branch with its commit id, marking the current one.
func list(r *repo.Repo) error {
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

// create points a new branch at the current commit.
func create(r *repo.Repo, name string) error {
	tip := commitcmd.BaseCommitID(r)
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
	if err := r.SetBranchTip(name, tip); err != nil {
		return err
	}
	fmt.Printf("Branch %q created at %s…\n", name, tip[:12])
	return nil
}

// deleteBranch removes a branch's ref file. The current branch and the
// branch HEAD still points at cannot be deleted while checked out.
func deleteBranch(r *repo.Repo, name string) error {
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
	if err := os.Remove(path); err != nil {
		return err
	}
	fmt.Printf("Deleted branch %q.\n", name)
	return nil
}
