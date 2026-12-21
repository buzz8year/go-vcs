// Tree object implementation. A git tree is a directory listing: a sequence
// of entries "<mode> <name>\0<20-byte sha>". Trees form a Merkle DAG — each
// commit points at a root tree, subdirectories point at their own trees, and
// files point at blobs. Identical subtrees are deduplicated automatically by
// content hash.
package object

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go-vcs/storage/repo"
)

// TreeEntry is one item in a tree: a file (blob) or subdirectory (tree).
type TreeEntry struct {
	Mode string // "100644", "100755", or "40000"
	Name string // path component (no slashes)
	Hash Hash
}

// Mode constants matching git's file modes.
const (
	ModeFile    = "100644"
	ModeExec    = "100755"
	ModeSymlink = "120000"
	ModeDir     = "40000"
)

// SerializeTree converts a sorted list of entries into the raw tree content.
func SerializeTree(entries []TreeEntry) []byte {
	var buf bytes.Buffer
	for _, e := range entries {
		fmt.Fprintf(&buf, "%s %s\x00", e.Mode, e.Name)
		buf.Write(e.Hash[:])
	}
	return buf.Bytes()
}

// ParseTree parses raw tree content into entries.
func ParseTree(content []byte) ([]TreeEntry, error) {
	var entries []TreeEntry
	for len(content) > 0 {
		space := bytes.IndexByte(content, ' ')
		if space < 0 {
			return nil, errors.New("malformed tree entry: no space")
		}
		mode := string(content[:space])
		content = content[space+1:]

		nul := bytes.IndexByte(content, 0)
		if nul < 0 {
			return nil, errors.New("malformed tree entry: no NUL after name")
		}
		name := string(content[:nul])
		content = content[nul+1:]

		if len(content) < 20 {
			return nil, errors.New("malformed tree entry: hash truncated")
		}
		var h Hash
		copy(h[:], content[:20])
		content = content[20:]

		entries = append(entries, TreeEntry{Mode: mode, Name: name, Hash: h})
	}
	return entries, nil
}

// SortEntries sorts tree entries the git way: by name, with directories
// sorted as if they had a trailing slash (git's ordering rule).
func SortEntries(entries []TreeEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return entrySortKey(entries[i]) < entrySortKey(entries[j])
	})
}

func entrySortKey(e TreeEntry) string {
	if e.Mode == ModeDir {
		return e.Name + "/"
	}
	return e.Name
}

// BuildTreeFromPaths constructs a full Merkle tree from a flat map of
// path → blob-hash pairs. Intermediate directories get their own tree objects
// stored in the repo. The root tree's hash is returned.
func BuildTreeFromPaths(r *repo.Repo, paths map[string]Hash) (Hash, error) {
	rootEntries := make(map[string]TreeEntry)
	subdirs := make(map[string]map[string]Hash)

	for path, blobHash := range paths {
		parts := strings.SplitN(path, "/", 2)
		if len(parts) == 1 {
			rootEntries[parts[0]] = TreeEntry{Mode: ModeFile, Name: parts[0], Hash: blobHash}
		} else {
			dir := parts[0]
			rest := parts[1]
			if subdirs[dir] == nil {
				subdirs[dir] = make(map[string]Hash)
			}
			subdirs[dir][rest] = blobHash
		}
	}

	for dir, subPaths := range subdirs {
		subTreeHash, err := BuildTreeFromPaths(r, subPaths)
		if err != nil {
			return Hash{}, err
		}
		rootEntries[dir] = TreeEntry{Mode: ModeDir, Name: dir, Hash: subTreeHash}
	}

	var entries []TreeEntry
	for _, e := range rootEntries {
		entries = append(entries, e)
	}
	SortEntries(entries)

	content := SerializeTree(entries)
	h, err := Write(r, TypeTree, content)
	if err != nil {
		return Hash{}, err
	}
	return h, nil
}

// LookupFile walks the tree DAG to find the blob hash for a path.
func LookupFile(r *repo.Repo, rootHash Hash, path string) (Hash, error) {
	parts := strings.Split(path, "/")
	cur := rootHash
	for i, part := range parts {
		objType, content, err := Read(r, cur)
		if err != nil {
			return Hash{}, fmt.Errorf("reading tree for %q: %w", path, err)
		}
		if objType != TypeTree {
			return Hash{}, fmt.Errorf("expected tree at %q, got %s", path, objType)
		}
		entries, err := ParseTree(content)
		if err != nil {
			return Hash{}, err
		}
		found := false
		for _, e := range entries {
			if e.Name == part {
				if i == len(parts)-1 {
					if e.Mode == ModeDir {
						return Hash{}, fmt.Errorf("%q is a directory", path)
					}
					return e.Hash, nil
				}
				cur = e.Hash
				found = true
				break
			}
		}
		if !found {
			return Hash{}, fmt.Errorf("path %q not found in tree", path)
		}
	}
	return Hash{}, fmt.Errorf("path %q not found", path)
}

// ListFiles walks the tree DAG and returns all file paths → blob hashes.
func ListFiles(r *repo.Repo, rootHash Hash) (map[string]Hash, error) {
	out := make(map[string]Hash)
	err := walkTree(r, rootHash, "", func(path string, e TreeEntry) error {
		if e.Mode != ModeDir {
			out[path] = e.Hash
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// walkTree recursively visits all entries.
func walkTree(r *repo.Repo, h Hash, prefix string, fn func(string, TreeEntry) error) error {
	_, content, err := Read(r, h)
	if err != nil {
		return err
	}
	entries, err := ParseTree(content)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := e.Name
		if prefix != "" {
			path = prefix + "/" + e.Name
		}
		if err := fn(path, e); err != nil {
			return err
		}
		if e.Mode == ModeDir {
			if err := walkTree(r, e.Hash, path, fn); err != nil {
				return err
			}
		}
	}
	return nil
}
