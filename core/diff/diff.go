// Package diff prints line-level changes in two forms:
//
//	go-vcs diff            staged content vs the base commit (what the
//	                       next commit would contain)
//	go-vcs diff --worktree working files vs the staged content (what "add"
//	                       has not captured yet)
//
// Deletions staged in the index appear as removals in the staged form.
package diff

import (
	"fmt"
	"os"
	"path/filepath"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/core/linediff"

	"go-vcs/storage/object"
	"go-vcs/storage/repo"
	"go-vcs/storage/store"
)

// Run computes and prints the diff. When worktree is true it compares the
// working tree against the staged index; otherwise it compares the staged
// index against the base commit (including staged deletions). Argument
// parsing (--worktree / -w and the unknown-option check) lives in the CLI
// layer, go-vcs/cli/diff.
func Run(r *repo.Repo, worktree bool) error {
	baseID := commit.BaseCommitID(r)
	entries, err := add.Load(r)
	if err != nil {
		return err
	}

	// Load base commit's tree for content comparison
	baseTree := loadBaseTree(r, baseID)

	tracked := make([]string, 0, len(entries))
	printed := false
	for _, e := range entries {
		tracked = append(tracked, e.Path)
		staged, work, err := contents(r, e)
		if err != nil {
			return err
		}
		base, err := baseContentFromTree(r, baseTree, e.Path)
		if err != nil {
			return err
		}
		var a, b []byte
		if worktree {
			a, b = staged, work
		} else {
			a, b = base, staged
		}
		text := linediff.Unified(e.Path, a, b)
		if text == "" {
			continue
		}
		printed = true
		fmt.Print(text)
	}

	// Staged deletions: tracked in the base commit, gone from the index.
	if !worktree {
		baseFiles, err := commit.SnapshotFiles(r, baseID)
		if err != nil {
			return err
		}
		for _, path := range baseFiles {
			if contains(tracked, path) {
				continue
			}
			content, err := baseContentFromTree(r, baseTree, path)
			if err != nil {
				return err
			}
			text := linediff.Unified(path, content, nil)
			if text == "" {
				continue
			}
			printed = true
			fmt.Printf("--- %s (staged deletion)\n", path)
			fmt.Print(text)
		}
	}

	if !printed {
		fmt.Println("No differences.")
	}
	return nil
}

// contents returns the staged bytes and the working bytes for an index row;
// nil means the file is absent there.
func contents(r *repo.Repo, e add.Entry) (staged, work []byte, err error) {
	work, err = os.ReadFile(filepath.Join(r.Root(), e.Path))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, nil, err
		}
		work = nil
	}
	if e.Hash != "" && e.Hash != commit.DeletedSentinel {
		h, parseErr := object.ParseHash(e.Hash)
		if parseErr == nil {
			_, staged, err = store.Read(r, h)
			return staged, work, err
		}
		// Legacy hash format (64-hex SHA-256): try old blob store
		staged, err = readLegacyBlob(r, e.Hash)
		return staged, work, err
	}
	return work, work, nil
}

// baseContentFromTree reads a file's content from the base commit's tree.
func baseContentFromTree(r *repo.Repo, tree map[string]object.Hash, path string) ([]byte, error) {
	if tree == nil {
		return nil, nil
	}
	h, ok := tree[path]
	if !ok || h.IsZero() {
		return nil, nil
	}
	_, content, err := store.Read(r, h)
	if err != nil {
		return nil, nil // file may not be readable; treat as absent
	}
	return content, nil
}

// loadBaseTree loads the base commit's tree as path → blob-hash map.
func loadBaseTree(r *repo.Repo, baseID string) map[string]object.Hash {
	if baseID == "" {
		return nil
	}
	h, err := object.ParseHash(baseID)
	if err != nil {
		return nil
	}
	c, err := object.ReadCommit(r, h)
	if err != nil {
		return nil
	}
	files, err := object.ListFiles(r, c.Tree)
	if err != nil {
		return nil
	}
	return files
}

// readLegacyBlob tries to read from the old blobs/<hash> directory.
func readLegacyBlob(r *repo.Repo, hash string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(r.Path(repo.BlobsDir), hash))
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", hash[:min(12, len(hash))], err)
	}
	return data, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
