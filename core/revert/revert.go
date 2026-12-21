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
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/core/log"

	"go-vcs/storage/file"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// RebuildIndex writes the given tree into the index, storing each file's
// content as a blob.
func RebuildIndex(r *repo.Repo, tree map[string][]byte) error {
	paths := make([]string, 0, len(tree))
	for path := range tree {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	entries := make([]add.Entry, 0, len(paths))
	for _, path := range paths {
		h, err := object.Write(r, object.TypeBlob, tree[path])
		if err != nil {
			return err
		}
		entries = append(entries, add.Entry{Path: path, Hash: h.String()})
	}
	return add.Save(r, entries)
}

// LoadTree reads a commit's full tree into a map of path to content. An empty
// id yields an empty tree.
func LoadTree(r *repo.Repo, id string) (map[string][]byte, error) {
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
	files, err := commit.SnapshotFiles(r, id)
	if err != nil {
		return nil, err
	}
	m := make(map[string][]byte, len(files))
	for _, path := range files {
		content, _, err := commit.FileContent(r, id, path)
		if err != nil {
			return nil, err
		}
		m[path] = content
	}
	return m, nil
}

func UnionKeys(a, b map[string][]byte) map[string]bool {
	out := make(map[string]bool, len(a)+len(b))
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// ChangedPaths lists the paths where two trees differ (added, modified or
// deleted).
func ChangedPaths(a, b map[string][]byte) []string {
	var out []string
	for path := range UnionKeys(a, b) {
		if !ContentEqual(a, b, path) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// TreeEqual reports whether two trees name exactly the same paths with the
// same content.
func TreeEqual(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for path := range a {
		if !ContentEqual(a, b, path) {
			return false
		}
	}
	return true
}

// ContentEqual reports whether two trees agree on path, treating a missing
// path and a differing byte slice as unequal.
func ContentEqual(a, b map[string][]byte, path string) bool {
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

// ResolveTarget turns a branch name, "HEAD", a full commit id, or a unique
// commit-id prefix into a commit id.
func ResolveTarget(r *repo.Repo, arg string) (string, error) {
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
		if !CommitExists(r, tip) {
			return "", fmt.Errorf("branch %q points at unknown commit %q", arg, ShortID(tip))
		}
		return tip, nil
	}

	if log.ValidID(arg) {
		if _, found, err := log.Find(r, arg); err != nil {
			return "", err
		} else if found {
			return arg, nil
		}
		return "", fmt.Errorf("no commit with id %q", arg)
	}
	return ResolvePrefix(r, arg)
}

// ResolvePrefix finds the unique commit whose id starts with prefix, walking
// the recorded log rather than a directory scan so it works with the object
// store.
func ResolvePrefix(r *repo.Repo, prefix string) (string, error) {
	entries, err := log.All(r)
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

// CommitExists reports whether a commit object is present in the store (or,
// for legacy repositories, has a full-copy directory).
func CommitExists(r *repo.Repo, id string) bool {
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

func ShortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
