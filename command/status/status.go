// Package status reports the state of the working tree and the index
// against the commit HEAD points at. With the git-compatible object model,
// staged-vs-base comparisons use blob hashes (same hash = same content),
// while working-tree-vs-staged needs actual bytes.
package status

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	"go-vcs/object"
	"go-vcs/repo"
	"go-vcs/store"
)

// Run prints the branch, the current commit, and the staged / unstaged
// changes grouped for readability.
func Run(r *repo.Repo, args []string) error {
	branch, err := r.Branch()
	if err != nil {
		return err
	}
	if branch == repo.DetachedBranch {
		fmt.Println("Not on any branch (detached HEAD)")
	} else {
		fmt.Printf("On branch %s\n", branch)
	}

	baseID := commitcmd.BaseCommitID(r)
	if baseID == "" {
		fmt.Println("No commits yet.")
	} else {
		fmt.Printf("HEAD: %s\n", baseID)
	}

	entries, err := addcmd.Load(r)
	if err != nil {
		return err
	}

	// Load the base commit's tree: path → blob hash
	baseTree := loadBaseTree(r, baseID)

	tracked := make([]string, 0, len(entries))
	var stagedChanges, unstagedChanges []string
	for _, e := range entries {
		tracked = append(tracked, e.Path)

		// Read staged content hash
		var stagedHash *object.Hash
		if e.Hash != "" && e.Hash != commitcmd.DeletedSentinel {
			h, err := object.ParseHash(e.Hash)
			if err == nil {
				stagedHash = &h
			}
		}

		// Read working tree content
		work, err := os.ReadFile(filepath.Join(r.Root(), e.Path))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		workExists := err == nil

		// Compare staged vs base (hash comparison)
		baseHash := baseTree[e.Path]
		if stagedHash != nil {
			if baseHash.IsZero() {
				stagedChanges = append(stagedChanges, fmt.Sprintf("  new: %s", e.Path))
			} else if *stagedHash != baseHash {
				stagedChanges = append(stagedChanges, fmt.Sprintf("  modified: %s", e.Path))
			}
		} else if !workExists && !baseHash.IsZero() {
			// File deleted in working tree but base had it
			stagedChanges = append(stagedChanges, fmt.Sprintf("  deleted: %s", e.Path))
		}

		// Compare working vs staged (content comparison)
		if stagedHash != nil {
			_, stagedContent, err := store.Read(r, *stagedHash)
			if err != nil {
				// Can't read staged blob; skip comparison
			} else if !workExists {
				unstagedChanges = append(unstagedChanges, fmt.Sprintf("  deleted: %s", e.Path))
			} else if !bytes.Equal(work, stagedContent) {
				unstagedChanges = append(unstagedChanges, fmt.Sprintf("  modified: %s", e.Path))
			}
		}

		// If no staged hash, check working vs base content
		if stagedHash == nil && workExists && !baseHash.IsZero() {
			_, baseContent, err := store.Read(r, baseHash)
			if err == nil && !bytes.Equal(work, baseContent) {
				unstagedChanges = append(unstagedChanges, fmt.Sprintf("  modified: %s", e.Path))
			}
		}
	}

	// Files in the base commit that the index no longer tracks are staged
	// deletions.
	baseFiles, err := commitcmd.SnapshotFiles(r, baseID)
	if err != nil {
		return err
	}
	for _, path := range baseFiles {
		if !contains(tracked, path) {
			stagedChanges = append(stagedChanges, fmt.Sprintf("  deleted: %s", path))
		}
	}

	if len(stagedChanges) == 0 && len(unstagedChanges) == 0 {
		fmt.Println("Nothing to report: the index matches the working tree and the base commit.")
		return nil
	}
	if len(stagedChanges) > 0 {
		fmt.Println("Changes staged for the next commit:")
		for _, line := range stagedChanges {
			fmt.Println(line)
		}
	}
	if len(unstagedChanges) > 0 {
		fmt.Println("Changes not staged (run go-vcs add to stage them):")
		for _, line := range unstagedChanges {
			fmt.Println(line)
		}
	}
	return nil
}

// loadBaseTree loads the base commit's tree as path → blob-hash map.
func loadBaseTree(r *repo.Repo, baseID string) map[string]object.Hash {
	out := make(map[string]object.Hash)
	if baseID == "" {
		return out
	}
	h, err := object.ParseHash(baseID)
	if err != nil {
		return out
	}
	c, err := object.ReadCommit(r, h)
	if err != nil {
		return out
	}
	files, err := object.ListFiles(r, c.Tree)
	if err != nil {
		return out
	}
	return files
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
