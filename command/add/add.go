// Package add manages the index: the set of files staged for the next
// commit, together with the exact content each staged file carries. Every
// index row pairs a tracked path with the address of a blob holding the
// staged bytes, so "commit" records what "add" captured — not whatever the
// working files happen to contain when commit runs. Editing or deleting a
// working file after staging cannot silently change what will be committed;
// status reports those differences instead.
package add

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go-vcs/file"
	"go-vcs/object"
	"go-vcs/repo"
)

// hashSep separates a tracked path from its staged blob address inside one
// index row. Paths cannot contain a tab or a newline because
// ValidateTrackedPath rejects control characters; leading and trailing
// whitespace is trimmed by file.ReadLines, so such paths are also rejected.
const hashSep = "\t"

// Entry is one index row: a tracked path and the address of the blob holding
// its staged content. Hash is "" only for rows written by pre-staging
// versions of go-vcs; such legacy rows commit the working file's content,
// matching the old behaviour.
type Entry struct {
	Path string
	Hash string
}

// Load reads the index rows in file order.
func Load(r *repo.Repo) ([]Entry, error) {
	lines, err := file.ReadLines(r.Path(repo.IndexFile))
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(lines))
	for _, line := range lines {
		path, hash, _ := strings.Cut(line, hashSep)
		entries = append(entries, Entry{Path: path, Hash: hash})
	}
	return entries, nil
}

// Save rewrites the whole index atomically.
func Save(r *repo.Repo, entries []Entry) error {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Hash == "" {
			lines = append(lines, e.Path)
		} else {
			lines = append(lines, e.Path+hashSep+e.Hash)
		}
	}
	return file.WriteLines(r.Path(repo.IndexFile), lines)
}

// GetTrackedFiles returns every tracked path, sorted for stable display.
func GetTrackedFiles(r *repo.Repo) ([]string, error) {
	entries, err := Load(r)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		files = append(files, e.Path)
	}
	slices.Sort(files)
	return files, nil
}

// Tracked reports whether filePath has an index row.
func Tracked(r *repo.Repo, filePath string) (bool, error) {
	files, err := GetTrackedFiles(r)
	if err != nil {
		return false, err
	}
	return slices.Contains(files, filepath.Clean(filePath)), nil
}

// Run handles "add": with no files it lists what is tracked; with files it
// stages each one. A tracked file whose working copy has gone is staged for
// deletion — its row leaves the index, so the next commit records the
// removal. An unknown, missing path is an error.
func Run(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return PrintTrackedFiles(r)
	}
	for _, filePath := range args[1:] {
		if err := StagePath(r, filePath); err != nil {
			return err
		}
	}
	return nil
}

// StagePath captures the working copy of filePath into the index.
func StagePath(r *repo.Repo, filePath string) error {
	if err := r.ValidateTrackedPath(filePath); err != nil {
		return err
	}
	name := filepath.Clean(filePath)
	work := filepath.Join(r.Root(), name)
	if !file.Exists(work) {
		tracked, err := Tracked(r, name)
		if err != nil {
			return err
		}
		if !tracked {
			return fmt.Errorf("cannot find %q: nothing to stage", name)
		}
		return StageDeletion(r, name)
	}
	content, err := os.ReadFile(work)
	if err != nil {
		return fmt.Errorf("read %q: %w", name, err)
	}
	if err := StageContent(r, name, content); err != nil {
		return err
	}
	fmt.Printf("Staged %q.\n", name)
	return nil
}

// StageContent writes content as a blob object and points filePath's index
// row at it, adding the row when the path is new.
func StageContent(r *repo.Repo, filePath string, content []byte) error {
	h, err := object.Write(r, object.TypeBlob, content)
	if err != nil {
		return err
	}
	hash := h.String()
	entries, err := Load(r)
	if err != nil {
		return err
	}
	name := filepath.Clean(filePath)
	updated := false
	for i := range entries {
		if entries[i].Path == name {
			entries[i].Hash = hash
			updated = true
			break
		}
	}
	if !updated {
		entries = append(entries, Entry{Path: name, Hash: hash})
	}
	if err := Save(r, entries); err != nil {
		return err
	}
	return nil
}

// StageDeletion removes filePath's index row, staging its removal for the
// next commit. Removing an untracked path is a no-op.
func StageDeletion(r *repo.Repo, filePath string) error {
	name := filepath.Clean(filePath)
	entries, err := Load(r)
	if err != nil {
		return err
	}
	kept := make([]Entry, 0, len(entries))
	removed := false
	for _, e := range entries {
		if e.Path == name {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	if !removed {
		return nil
	}
	if err := Save(r, kept); err != nil {
		return err
	}
	fmt.Printf("Staged deletion of %q.\n", name)
	return nil
}

// AppendTrackedFile stages the working copy of filePath, keeping the helper
// used by checkout to rebuild an index from a commit's snapshot. A missing
// working file is an error here (checkout restores the file first).
func AppendTrackedFile(r *repo.Repo, filePath string) error {
	if err := r.ValidateTrackedPath(filePath); err != nil {
		return err
	}
	name := filepath.Clean(filePath)
	info, err := os.Stat(filepath.Join(r.Root(), name))
	if err != nil {
		return fmt.Errorf("cannot find %q: %w", name, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%q is a directory; add files, not directories", name)
	}
	content, err := os.ReadFile(filepath.Join(r.Root(), name))
	if err != nil {
		return fmt.Errorf("read %q: %w", name, err)
	}
	return StageContent(r, name, content)
}

// Untrack removes index rows for the given paths, leaving the working files
// untouched. Untracked files are no longer committed, restored, or reported
// by status.
func Untrack(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: go-vcs untrack <file> [file...]")
	}
	entries, err := Load(r)
	if err != nil {
		return err
	}
	remove := map[string]bool{}
	for _, filePath := range args[1:] {
		if err := r.ValidateTrackedPath(filePath); err != nil {
			return err
		}
		remove[filepath.Clean(filePath)] = true
	}
	kept := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if remove[e.Path] {
			continue
		}
		kept = append(kept, e)
	}
	if err := Save(r, kept); err != nil {
		return err
	}
	for filePath := range remove {
		fmt.Printf("Untracked %q.\n", filePath)
	}
	return nil
}

// PrintTrackedFiles lists every tracked path, one per line.
func PrintTrackedFiles(r *repo.Repo) error {
	files, err := GetTrackedFiles(r)
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Println(f)
	}
	return nil
}
