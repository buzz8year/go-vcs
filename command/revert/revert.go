// Package revert undoes the changes a commit introduced by writing a NEW
// commit that applies the inverse of that commit's diff. Unlike "reset", it
// never moves a branch backwards — history stays append-only — so it is the
// safe way to undo a commit that is already part of the log. The reverted
// commit remains in history; the new commit records what it undid.
//
// The inverse is applied onto the current HEAD. If a file the target commit
// changed has since been modified further on HEAD, revert reports a conflict
// and makes no change rather than silently overwriting that later work.
package revert

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	logcmd "go-vcs/command/log"
	"go-vcs/file"
	"go-vcs/object"
	"go-vcs/repo"
)

// Run handles "revert <commit>". The target may be a branch name, "HEAD", a
// full commit id, or a unique commit-id prefix.
func Run(r *repo.Repo, args []string) error {
	if len(args) < 2 || args[1] == "" {
		return fmt.Errorf("usage: go-vcs revert <commit>")
	}
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-") {
			return fmt.Errorf("unknown flag %q (revert takes no flags)", a)
		}
	}
	if len(args) > 2 {
		return fmt.Errorf("expected exactly one commit, got %q", strings.Join(args[1:], " "))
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
	if hasChanges, reason, err := commitcmd.LocalChanges(r); err != nil {
		return err
	} else if hasChanges {
		return fmt.Errorf("working tree is not clean (%s); commit your changes first", reason)
	}

	targetID, err := resolveTarget(r, args[1])
	if err != nil {
		return err
	}
	rec, found, err := logcmd.Find(r, targetID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("commit %q not found in history", shortID(targetID))
	}
	if len(rec.Parents) > 1 {
		return fmt.Errorf("revert of merge commit %s is not supported (no parent selection)", shortID(targetID))
	}
	parentID := ""
	if len(rec.Parents) == 1 {
		parentID = rec.Parents[0]
	}

	baseID := commitcmd.BaseCommitID(r)
	before, err := loadTree(r, parentID) // content as it was before the commit
	if err != nil {
		return err
	}
	after, err := loadTree(r, targetID) // content the commit produced
	if err != nil {
		return err
	}
	base, err := loadTree(r, baseID) // current HEAD content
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
	for path := range unionKeys(before, after) {
		if contentEqual(before, after, path) {
			continue // this path is not part of the commit's change
		}
		// The inverse assumes HEAD still holds the post-commit content for
		// this path; if it diverged, undoing would clobber later work.
		if !contentEqual(base, after, path) {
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
	if treeEqual(newTree, base) {
		return fmt.Errorf("nothing to revert (commit %s changed no files)", shortID(targetID))
	}

	// Make the working files match the new tree, then stage the whole tree and
	// commit it onto HEAD.
	for _, path := range changedPaths(newTree, base) {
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
	if err := rebuildIndex(r, newTree); err != nil {
		return err
	}

	message := fmt.Sprintf("Revert %q (undo commit %s)", rec.Message, shortID(targetID))
	newID, err := commitcmd.Create(r, message)
	if err != nil {
		return err
	}
	fmt.Printf("reverted %s as %s\n", shortID(targetID), shortID(newID))
	return nil
}

// rebuildIndex writes the given tree into the index, storing each file's
// content as a blob.
func rebuildIndex(r *repo.Repo, tree map[string][]byte) error {
	paths := make([]string, 0, len(tree))
	for path := range tree {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	entries := make([]addcmd.Entry, 0, len(paths))
	for _, path := range paths {
		h, err := object.Write(r, object.TypeBlob, tree[path])
		if err != nil {
			return err
		}
		entries = append(entries, addcmd.Entry{Path: path, Hash: h.String()})
	}
	return addcmd.Save(r, entries)
}

// loadTree reads a commit's full tree into a map of path to content. An empty
// id yields an empty tree.
func loadTree(r *repo.Repo, id string) (map[string][]byte, error) {
	if id == "" {
		return map[string][]byte{}, nil
	}
	// Try new object model
	h, err := object.ParseHash(id)
	if err == nil {
		c, err := object.ReadCommit(r, h)
		if err == nil {
			fileMap, err := object.ListFiles(r, c.Tree)
			if err == nil {
				m := make(map[string][]byte, len(fileMap))
				for path, blobHash := range fileMap {
					_, content, err := object.Read(r, blobHash)
					if err == nil {
						m[path] = content
					}
				}
				return m, nil
			}
		}
	}
	// Legacy fallback: read from commit directory
	files, err := commitcmd.SnapshotFiles(r, id)
	if err != nil {
		return nil, err
	}
	m := make(map[string][]byte, len(files))
	for _, path := range files {
		content, _, err := commitcmd.FileContent(r, id, path)
		if err != nil {
			return nil, err
		}
		m[path] = content
	}
	return m, nil
}

func unionKeys(a, b map[string][]byte) map[string]bool {
	out := make(map[string]bool, len(a)+len(b))
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// changedPaths lists the paths where two trees differ (added, modified or
// deleted).
func changedPaths(a, b map[string][]byte) []string {
	var out []string
	for path := range unionKeys(a, b) {
		if !contentEqual(a, b, path) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// treeEqual reports whether two trees name exactly the same paths with the
// same content.
func treeEqual(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for path := range a {
		if !contentEqual(a, b, path) {
			return false
		}
	}
	return true
}

// contentEqual reports whether two trees agree on path, treating a missing
// path and a differing byte slice as unequal.
func contentEqual(a, b map[string][]byte, path string) bool {
	av, okA := a[path]
	bv, okB := b[path]
	if okA != okB {
		return false
	}
	if !okA {
		return true
	}
	return bytes.Equal(av, bv)
}

// resolveTarget turns a branch name, "HEAD", a full commit id, or a unique
// commit-id prefix into a commit id.
func resolveTarget(r *repo.Repo, arg string) (string, error) {
	if arg == "HEAD" {
		head, err := r.HEAD()
		if err != nil {
			return "", err
		}
		if head == "" {
			return "", fmt.Errorf("HEAD points at no commit")
		}
		return head, nil
	}

	names, err := r.BranchNames()
	if err != nil {
		return "", err
	}
	if slices.Contains(names, arg) {
		tip, err := r.BranchTip(arg)
		if err != nil {
			return "", err
		}
		if tip == "" {
			return "", fmt.Errorf("branch %q has no commits", arg)
		}
		if !commitExists(r, tip) {
			return "", fmt.Errorf("branch %q points at unknown commit %q", arg, shortID(tip))
		}
		return tip, nil
	}

	if logcmd.ValidID(arg) {
		if _, found, err := logcmd.Find(r, arg); err != nil {
			return "", err
		} else if found {
			return arg, nil
		}
		return "", fmt.Errorf("no commit with id %q", arg)
	}
	return resolvePrefix(r, arg)
}

// resolvePrefix finds the unique commit whose id starts with prefix, walking
// the recorded log rather than a directory scan so it works with the object
// store.
func resolvePrefix(r *repo.Repo, prefix string) (string, error) {
	entries, err := logcmd.All(r)
	if err != nil {
		return "", err
	}
	var match string
	for _, e := range entries {
		if strings.HasPrefix(e.CommitID, prefix) {
			if match != "" && match != e.CommitID {
				return "", fmt.Errorf("commit prefix %q is ambiguous", prefix)
			}
			match = e.CommitID
		}
	}
	if match == "" {
		return "", fmt.Errorf("no commit with id starting %q", prefix)
	}
	return match, nil
}

// commitExists reports whether a commit object is present in the store (or,
// for legacy repositories, has a full-copy directory).
func commitExists(r *repo.Repo, id string) bool {
	if id == "" {
		return false
	}
	if h, err := object.ParseHash(id); err == nil {
		if c, err := object.ReadCommit(r, h); err == nil && !c.Tree.IsZero() {
			return true
		}
	}
	return file.Exists(filepath.Join(r.CommitDir, id))
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
