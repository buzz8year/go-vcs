// Package checkout switches the working tree and index to a branch or a
// commit. It refuses to run while staged or local changes would be lost —
// the old silent overwrite of uncommitted edits is gone — and rebuilds the
// index so the staged content matches the checked-out commit exactly.
// Switching to a raw commit id detaches HEAD; switching to a branch name
// makes that branch current.
package checkout

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/file"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
	"go-vcs/storage/store"
)

// CommitExists checks whether a commit ID is valid (present in object store or
// legacy commit directory).
func CommitExists(r *repo.Repo, id string) bool {
	if len(id) == 40 {
		h, err := object.ParseHash(id)
		if err == nil && store.Exists(r, h) {
			return true
		}
	}
	// Legacy: directory exists
	return file.Exists(filepath.Join(r.CommitDir, id))
}

// SwitchTo applies commitID's snapshot to the working tree, rebuilds the
// index to match it, then records branch as the current branch.
func SwitchTo(r *repo.Repo, branch, commitID string) error {
	prevID, err := r.HEAD()
	if err != nil {
		return err
	}
	dirty, reason, err := commit.LocalChanges(r)
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("local changes would be lost: %s; commit or unstage them first", reason)
	}

	files, err := commit.SnapshotFiles(r, commitID)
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

	entries := make([]add.Entry, 0, len(files))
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
					entries = append(entries, add.Entry{Path: path, Hash: blobHash.String()})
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
		entries = append(entries, add.Entry{Path: path, Hash: h.String()})
	}

	// Remove files from the base commit that aren't in the target
	baseID := commit.BaseCommitID(r)
	baseFiles, err := commit.SnapshotFiles(r, baseID)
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

	if err := add.Save(r, entries); err != nil {
		return err
	}
	if err := r.SetHEADReason(commitID, checkoutReason(prevID, commitID)); err != nil {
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

// checkoutReason words a HEAD reflog entry the way git words its checkout
// entries — "checkout: moving from <old> to <new>", using short ids so the line
// stays readable. The old value is what the user is leaving behind, so it is the
// id they would need to get back.
func checkoutReason(oldID, newID string) string {
	return "checkout: moving from " + shortID(oldID) + " to " + shortID(newID)
}

// shortID renders an id for a reflog line, tolerating an empty or short value.
func shortID(id string) string {
	if len(id) >= 12 {
		return id[:12]
	}
	return id
}
