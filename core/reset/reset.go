// Package reset moves the current branch (or detached HEAD) back to an
// earlier commit, "undoing" the commits after it. Like git, it offers three
// modes that control what happens to the staged index and the working files:
//
//	--soft   move the pointer only; keep the index and working files, so the
//	         undone changes stay staged for a fresh commit.
//	--mixed  (default) move the pointer and rebuild the index to match the
//	         target commit; leave the working files, so the undone changes
//	         reappear as unstaged edits.
//	--hard   move the pointer and reset both the index and the working files
//	         to the target commit, discarding local changes.
//
// The commits themselves are not deleted — they remain in the log and in the
// object store, so a reset can be undone by pointing the branch back at them.
package reset

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/core/log"

	"go-vcs/storage/file"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// rebuildIndex replaces the staged index with the files as they exist in the
// target commit. Each file's content is written as a blob and its object id
// recorded, so the index reads as "staged and matching HEAD" for that commit.
func RebuildIndex(r *repo.Repo, id string) error {
	files, err := commit.SnapshotFiles(r, id)
	if err != nil {
		return err
	}
	var entries []add.Entry
	for _, path := range files {
		content, _, err := commit.FileContent(r, id, path)
		if err != nil {
			return err
		}
		h, err := object.Write(r, object.TypeBlob, content)
		if err != nil {
			return err
		}
		entries = append(entries, add.Entry{Path: path, Hash: h.String()})
	}
	return add.Save(r, entries)
}

// writeWorktree makes the working files match the target commit: it writes
// every file in the target tree and removes previously tracked files the
// target does not contain. Untracked files are left in place.
func WriteWorktree(r *repo.Repo, id string, oldTracked []string) error {
	files, err := commit.SnapshotFiles(r, id)
	if err != nil {
		return err
	}
	inTarget := make(map[string]bool, len(files))
	for _, path := range files {
		content, _, err := commit.FileContent(r, id, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(r.Root(), path)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := file.WriteAtomic(dst, content); err != nil {
			return err
		}
		inTarget[path] = true
	}
	for _, path := range oldTracked {
		if inTarget[path] {
			continue
		}
		if err := os.Remove(filepath.Join(r.Root(), path)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func ResolveTarget(r *repo.Repo, arg string) (string, error) {
	if arg == "" {
		return "", errors.New("no commit given (usage: go-vcs reset [--soft|--mixed|--hard] [commit])")
	}
	if arg == "HEAD" {
		head, err := r.HEAD()
		if err != nil {
			return "", err
		}
		if head == "" {
			return "", errors.New("HEAD does not point at a commit")
		}
		return head, nil
	}
	if log.ValidID(arg) {
		if _, found, err := log.Find(r, arg); err != nil {
			return "", err
		} else if found {
			return arg, nil
		}
		return "", fmt.Errorf("no commit with id %s", arg)
	}
	return resolvePrefix(r, arg)
}

// resolvePrefix finds the unique commit whose id starts with prefix. It walks
// the recorded log (not a directory scan), so it works with the object store.
func resolvePrefix(r *repo.Repo, prefix string) (string, error) {
	matches, err := log.All(r)
	if err != nil {
		return "", err
	}
	var found []string
	for _, entry := range matches {
		if strings.HasPrefix(entry.CommitID, prefix) {
			found = append(found, entry.CommitID)
		}
	}
	if len(found) == 0 {
		return "", fmt.Errorf("no commit with id starting %s", prefix)
	}
	if len(found) > 1 {
		return "", fmt.Errorf("commit prefix %s is ambiguous (%d commits match)", prefix, len(found))
	}
	return found[0], nil
}

func ShortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
