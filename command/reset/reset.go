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

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	logcmd "go-vcs/command/log"
	"go-vcs/file"
	"go-vcs/object"
	"go-vcs/repo"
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
		id, err = resolveTarget(r, target)
		if err != nil {
			return err
		}
	}

	branch, err := r.Branch()
	if err != nil {
		return err
	}
	if branch == repo.DetachedBranch {
		if err := r.SetHEAD(id); err != nil {
			return err
		}
	} else {
		if err := r.SetBranchTip(branch, id); err != nil {
			return err
		}
		if err := r.SetHEAD(id); err != nil {
			return err
		}
	}

	// Capture which files were tracked before the index is rebuilt.
	var oldTracked []string
	if mode != "soft" {
		entries, err := addcmd.Load(r)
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
		if err := rebuildIndex(r, id); err != nil {
			return err
		}
	case "hard":
		if err := rebuildIndex(r, id); err != nil {
			return err
		}
		if err := writeWorktree(r, id, oldTracked); err != nil {
			return err
		}
	}

	if branch == repo.DetachedBranch {
		fmt.Printf("HEAD detached at %s (%s)\n", shortID(id), mode)
	} else {
		fmt.Printf("Reset %s branch %s to %s (%s)\n", mode, branch, shortID(id), mode)
	}
	return nil
}

// rebuildIndex replaces the staged index with the files as they exist in the
// target commit. Each file's content is written as a blob and its object id
// recorded, so the index reads as "staged and matching HEAD" for that commit.
func rebuildIndex(r *repo.Repo, id string) error {
	files, err := commitcmd.SnapshotFiles(r, id)
	if err != nil {
		return err
	}
	var entries []addcmd.Entry
	for _, path := range files {
		content, _, err := commitcmd.FileContent(r, id, path)
		if err != nil {
			return err
		}
		h, err := object.Write(r, object.TypeBlob, content)
		if err != nil {
			return err
		}
		entries = append(entries, addcmd.Entry{Path: path, Hash: h.String()})
	}
	return addcmd.Save(r, entries)
}

// writeWorktree makes the working files match the target commit: it writes
// every file in the target tree and removes previously tracked files the
// target does not contain. Untracked files are left in place.
func writeWorktree(r *repo.Repo, id string, oldTracked []string) error {
	files, err := commitcmd.SnapshotFiles(r, id)
	if err != nil {
		return err
	}
	inTarget := make(map[string]bool, len(files))
	for _, path := range files {
		content, _, err := commitcmd.FileContent(r, id, path)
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

func resolveTarget(r *repo.Repo, arg string) (string, error) {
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
	if logcmd.ValidID(arg) {
		if _, found, err := logcmd.Find(r, arg); err != nil {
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
	matches, err := logcmd.All(r)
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

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
