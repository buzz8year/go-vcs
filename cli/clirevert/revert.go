package clirevert

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go-vcs/core/commit"
	"go-vcs/core/log"
	"go-vcs/core/revert"

	"go-vcs/storage/file"
	"go-vcs/storage/repo"
)

// Run handles "revert [-m <parent-number>] <commit>". The target may be a
// branch name, "HEAD", a full commit id, or a unique commit-id prefix. When the
// target is a merge commit, -m selects which parent's history the inverse diff
// is computed against (git's "mainline" semantics): the changes the merge
// introduced relative to that parent are undone.
func Run(r *repo.Repo, args []string) error {
	// Parse flags and the target commit in one pass.
	var parentNum int // 0 means "-m" was not given
	var target string
	for i := 1; i < len(args); {
		a := args[i]
		switch {
		case a == "-m":
			if i+1 >= len(args) {
				return fmt.Errorf("revert: -m requires a parent number")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("revert: -m requires a number, got %q", args[i])
			}
			if n < 1 {
				return fmt.Errorf("revert: -m requires a parent number >= 1")
			}
			parentNum = n
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown flag %q", a)
		default:
			if target != "" {
				return fmt.Errorf("expected exactly one commit, got %q and %q", target, a)
			}
			target = a
		}
		i++
	}
	if target == "" {
		return fmt.Errorf("usage: go-vcs revert [-m <parent-number>] <commit>")
	}

	branch, err := r.Branch()
	if err != nil {
		return err
	}
	if branch == "" || branch == repo.DetachedBranch {
		return errors.New("revert needs a branch to commit onto (check out a branch first)")
	}

	// Revert rewrites the working files and commits, so any staged or local
	// work would be entangled or lost. Require a clean state first.
	if hasChanges, reason, err := commit.LocalChanges(r); err != nil {
		return err
	} else if hasChanges {
		return fmt.Errorf("working tree is not clean (%s); commit your changes first", reason)
	}

	targetID, err := revert.ResolveTarget(r, target)
	if err != nil {
		return err
	}
	rec, found, err := log.Find(r, targetID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("commit %q not found in history", revert.ShortID(targetID))
	}

	// Determine the "before" tree: the parent the inverse diff is computed
	// against. For a non-merge commit that is the single parent. For a merge
	// commit, -m selects which parent's history to revert against.
	var parentID string
	if parentNum > 0 {
		if parentNum > len(rec.Parents) {
			return fmt.Errorf("commit %s has only %d parent(s), cannot use -m %d", revert.ShortID(targetID), len(rec.Parents), parentNum)
		}
		parentID = rec.Parents[parentNum-1]
	} else {
		if len(rec.Parents) > 1 {
			return fmt.Errorf("revert of merge commit %s requires -m <parent-number>", revert.ShortID(targetID))
		}
		if len(rec.Parents) == 1 {
			parentID = rec.Parents[0]
		}
	}

	baseID := commit.BaseCommitID(r)
	before, err := revert.LoadTree(r, parentID) // content as it was before the commit
	if err != nil {
		return err
	}
	after, err := revert.LoadTree(r, targetID) // content the commit produced
	if err != nil {
		return err
	}
	base, err := revert.LoadTree(r, baseID) // current HEAD content
	if err != nil {
		return err
	}

	// Build the inverse: start from the current tree and, for each path the
	// commit changed, restore what was there before it (or delete a file the
	// commit added).
	newTree := make(map[string][]byte, len(base))
	for path, content := range base {
		newTree[path] = content
	}
	var conflicts []string
	for path := range revert.UnionKeys(before, after) {
		if revert.ContentEqual(before, after, path) {
			continue // this path is not part of the commit's change
		}
		// The inverse assumes HEAD still holds the post-commit content for
		// this path; if it diverged, undoing would clobber later work.
		if !revert.ContentEqual(base, after, path) {
			conflicts = append(conflicts, path)
			continue
		}
		if b, ok := before[path]; ok {
			newTree[path] = b
		} else {
			delete(newTree, path)
		}
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return fmt.Errorf("revert conflicts with later changes to: %s (resolve manually)", strings.Join(conflicts, ", "))
	}
	if revert.TreeEqual(newTree, base) {
		return fmt.Errorf("nothing to revert (commit %s changed no files)", revert.ShortID(targetID))
	}

	// Make the working files match the new tree, then stage the whole tree and
	// commit it onto HEAD.
	for _, path := range revert.ChangedPaths(newTree, base) {
		if content, ok := newTree[path]; ok {
			dst := filepath.Join(r.Root(), path)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := file.WriteAtomic(dst, content); err != nil {
				return err
			}
		} else {
			if err := os.Remove(filepath.Join(r.Root(), path)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	if err := revert.RebuildIndex(r, newTree); err != nil {
		return err
	}

	message := fmt.Sprintf("Revert %q (undo commit %s)", rec.Message, revert.ShortID(targetID))
	newID, err := commit.Create(r, message)
	if err != nil {
		return err
	}
	fmt.Printf("reverted %s as %s\n", revert.ShortID(targetID), revert.ShortID(newID))
	return nil
}
