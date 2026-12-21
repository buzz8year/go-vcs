// Package status reports the state of the working tree and the index
// against the commit HEAD points at. With the git-compatible object model,
// staged-vs-base comparisons use blob hashes (same hash = same content),
// while working-tree-vs-staged needs actual bytes.
package status

import (
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// loadBaseTree loads the base commit's tree as path → blob-hash map.
func LoadBaseTree(r *repo.Repo, baseID string) map[string]object.Hash {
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

func Contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
