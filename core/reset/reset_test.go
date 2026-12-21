package reset

import (
	"os"
	"path/filepath"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"

	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// setupRepo opens a fresh state directory in a temp working tree and returns
// both the repo and its working-tree directory (reset touches the worktree).
func setupRepo(t *testing.T) (*repo.Repo, string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetUsername("tester"); err != nil {
		t.Fatal(err)
	}
	return r, dir
}

// commitFile stages a single blob at path and makes a commit, returning its id.
// Successive calls chain via commit.Create's automatic parent resolution.
func commitFile(t *testing.T, r *repo.Repo, path, content string) string {
	t.Helper()
	h, err := object.Write(r, object.TypeBlob, []byte(content))
	if err != nil {
		t.Fatalf("object.Write: %v", err)
	}
	if err := add.Save(r, []add.Entry{{Path: path, Hash: h.String()}}); err != nil {
		t.Fatalf("add.Save: %v", err)
	}
	id, err := commit.Create(r, "commit "+path)
	if err != nil {
		t.Fatalf("commit.Create: %v", err)
	}
	return id
}

// ResolveTarget with no argument is the caller's job to default (the CLI does
// it), so the package reports it as an error; a short id must resolve to the
// full hash; an unknown ref must error.
func TestResolveTarget(t *testing.T) {
	r, _ := setupRepo(t)
	id1 := commitFile(t, r, "a.txt", "one")
	commitFile(t, r, "b.txt", "two")

	if _, err := ResolveTarget(r, ""); err == nil {
		t.Error("ResolveTarget(empty): expected error, got nil")
	}

	got, err := ResolveTarget(r, id1[:7])
	if err != nil {
		t.Fatalf("ResolveTarget(short): %v", err)
	}
	if got != id1 {
		t.Errorf("ResolveTarget(%s) = %s, want %s", id1[:7], got, id1)
	}

	if _, err := ResolveTarget(r, "0000000000000000000000000000000000000000"); err == nil {
		t.Error("ResolveTarget(unknown): expected error, got nil")
	}
}

// RebuildIndex makes the index mirror the target commit's tree: only files
// present in that commit should remain.
func TestRebuildIndex(t *testing.T) {
	r, _ := setupRepo(t)
	id1 := commitFile(t, r, "a.txt", "one")
	commitFile(t, r, "b.txt", "two")

	if err := RebuildIndex(r, id1); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	entries, err := add.Load(r)
	if err != nil {
		t.Fatalf("add.Load: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Fatalf("index after reset to id1 = %+v, want exactly one a.txt entry", entries)
	}
	wantHash, _ := object.Write(r, object.TypeBlob, []byte("one"))
	if entries[0].Hash != wantHash.String() {
		t.Errorf("a.txt hash = %s, want %s", entries[0].Hash, wantHash.String())
	}
}

// WriteWorktree materialises the target commit's files onto disk.
func TestWriteWorktree(t *testing.T) {
	r, dir := setupRepo(t)
	id1 := commitFile(t, r, "a.txt", "one")

	if err := WriteWorktree(r, id1, nil); err != nil {
		t.Fatalf("WriteWorktree: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatalf("read a.txt: %v", err)
	}
	if string(data) != "one" {
		t.Errorf("a.txt = %q, want %q", data, "one")
	}
}

// WriteWorktree must also remove files listed in oldTracked that the target
// commit lacks, so a hard reset to an earlier commit doesn't leave newer files
// behind in the worktree.
func TestWriteWorktreeRemovesTrackedFile(t *testing.T) {
	r, dir := setupRepo(t)
	id1 := commitFile(t, r, "a.txt", "one")
	commitFile(t, r, "b.txt", "two")

	// Put b.txt on disk so its removal is observable.
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := WriteWorktree(r, id1, []string{"a.txt", "b.txt"}); err != nil {
		t.Fatalf("WriteWorktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
		t.Error("b.txt should have been removed from the worktree")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Errorf("a.txt should still exist: %v", err)
	}
}

// ShortID keeps the leading 12 characters, falling back to the whole string
// when it is 12 or shorter.
func TestShortID(t *testing.T) {
	long := "0123456789abcdef0123456789abcdef01234567"
	if got := ShortID(long); got != "0123456789ab" {
		t.Errorf("ShortID(long) = %q, want %q", got, "0123456789ab")
	}
	if got := ShortID("0123456789ab"); got != "0123456789ab" {
		t.Errorf("ShortID(len 12) = %q, want unchanged", got)
	}
	if got := ShortID("abc"); got != "abc" {
		t.Errorf("ShortID(short) = %q, want %q", got, "abc")
	}
}
