// Package checkout switches the working tree and index to a branch or a
// commit. It refuses to run while staged or local changes would be lost —
// the old silent overwrite of uncommitted edits is gone — and rebuilds the
// index so the staged content matches the checked-out commit exactly.
// Switching to a raw commit id detaches HEAD; switching to a branch name
// makes that branch current.
package checkout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	logcmd "go-vcs/command/log"
	"go-vcs/file"
	"go-vcs/object"
	"go-vcs/repo"
	"go-vcs/store"
)

// Run handles "checkout <branch|commit>" and "checkout -b <new-branch>".
func Run(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return errors.New(`usage: go-vcs checkout <branch|commit-id> | go-vcs checkout -b <new-branch>`)
	}

	if args[1] == "-b" {
		if len(args) < 3 {
			return errors.New("usage: go-vcs checkout -b <new-branch>")
		}
		name := args[2]
		baseID := commitcmd.BaseCommitID(r)
		if baseID == "" {
			return errors.New("cannot create a branch in a repository without commits")
		}
		names, err := r.BranchNames()
		if err != nil {
			return err
		}
		if slices.Contains(names, name) {
			return fmt.Errorf("branch %q already exists", name)
		}
		if err := r.SetBranchTip(name, baseID); err != nil {
			return err
		}
		return switchTo(r, name, baseID)
	}

	target := args[1]
	if logcmd.ValidID(target) {
		if !commitExists(r, target) {
			return fmt.Errorf("unknown commit %q", target)
		}
		return switchTo(r, repo.DetachedBranch, target)
	}

	names, err := r.BranchNames()
	if err != nil {
		return err
	}
	if !slices.Contains(names, target) {
		return fmt.Errorf("%q is neither a branch nor a commit id", target)
	}
	tip, err := r.BranchTip(target)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("branch %q has no commits", target)
	}
	if !commitExists(r, tip) {
		return fmt.Errorf("branch %q points at unknown commit %q", target, tip)
	}
	return switchTo(r, target, tip)
}

// commitExists checks whether a commit ID is valid (present in object store or
// legacy commit directory).
func commitExists(r *repo.Repo, id string) bool {
	if len(id) == 40 {
		h, err := object.ParseHash(id)
		if err == nil && store.Exists(r, h) {
			return true
		}
	}
	// Legacy: directory exists
	return file.Exists(filepath.Join(r.CommitDir, id))
}

// switchTo applies commitID's snapshot to the working tree, rebuilds the
// index to match it, then records branch as the current branch.
func switchTo(r *repo.Repo, branch, commitID string) error {
	dirty, reason, err := commitcmd.LocalChanges(r)
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("local changes would be lost: %s; commit or unstage them first", reason)
	}

	files, err := commitcmd.SnapshotFiles(r, commitID)
	if err != nil {
		return err
	}

	// Get the commit's tree for blob lookup
	commitHash, _ := object.ParseHash(commitID)
	var treeFiles map[string]object.Hash
	if !commitHash.IsZero() {
		c, err := object.ReadCommit(r, commitHash)
		if err == nil {
			treeFiles, _ = object.ListFiles(r, c.Tree)
		}
	}

	entries := make([]addcmd.Entry, 0, len(files))
	for _, path := range files {
		var content []byte
		// Try new object model first
		if treeFiles != nil {
			if blobHash, ok := treeFiles[path]; ok {
				_, content, err = object.Read(r, blobHash)
				if err != nil {
					// Try packs
					_, content, err = store.Read(r, blobHash)
				}
				if err == nil {
					dst := filepath.Join(r.Root(), path)
					if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
						return fmt.Errorf("create directory for %q: %w", path, err)
					}
					if err := file.WriteAtomic(dst, content); err != nil {
						return err
					}
					entries = append(entries, addcmd.Entry{Path: path, Hash: blobHash.String()})
					continue
				}
			}
		}
		// Legacy fallback
		content, err = os.ReadFile(filepath.Join(r.CommitDir, commitID, path))
		if err != nil {
			return err
		}
		dst := filepath.Join(r.Root(), path)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("create directory for %q: %w", path, err)
		}
		if err := file.WriteAtomic(dst, content); err != nil {
			return err
		}
		h, err := object.Write(r, object.TypeBlob, content)
		if err != nil {
			return err
		}
		entries = append(entries, addcmd.Entry{Path: path, Hash: h.String()})
	}

	// Remove files from the base commit that aren't in the target
	baseID := commitcmd.BaseCommitID(r)
	baseFiles, err := commitcmd.SnapshotFiles(r, baseID)
	if err != nil {
		return err
	}
	for _, path := range baseFiles {
		if slices.Contains(files, path) {
			continue
		}
		if err := os.Remove(filepath.Join(r.Root(), path)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %q: %w", path, err)
		}
	}

	if err := addcmd.Save(r, entries); err != nil {
		return err
	}
	if err := r.SetHEAD(commitID); err != nil {
		return err
	}
	if err := r.SetBranch(branch); err != nil {
		return err
	}

	if branch == repo.DetachedBranch {
		fmt.Printf("Checked out %s… (detached HEAD)\n", commitID[:12])
	} else {
		fmt.Printf("Switched to branch %q at %s…\n", branch, commitID[:12])
	}
	return nil
}
