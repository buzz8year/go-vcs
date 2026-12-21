package clireset

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

func setup(t *testing.T) (*repo.Repo, string) {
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

// capture runs fn with stdout redirected and returns what it printed.
func capture(t *testing.T, fn func() error) string {
	t.Helper()
	old := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = write
	runErr := fn()
	os.Stdout = old
	write.Close()
	out, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("Run returned error: %v", runErr)
	}
	return string(out)
}

// commitTree writes every path to the worktree, replaces the staged index with
// exactly those files, and commits on top of HEAD, returning the new commit id.
func commitTree(t *testing.T, r *repo.Repo, files map[string]string) string {
	t.Helper()
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var entries []add.Entry
	for _, p := range paths {
		if err := os.WriteFile(filepath.Join(".", p), []byte(files[p]), 0o644); err != nil {
			t.Fatal(err)
		}
		h, err := object.Write(r, object.TypeBlob, []byte(files[p]))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, add.Entry{Path: p, Hash: h.String()})
	}
	if err := add.Save(r, entries); err != nil {
		t.Fatal(err)
	}
	id, err := commit.Create(r, "commit")
	if err != nil {
		t.Fatalf("commit.Create: %v", err)
	}
	return id
}

// Bad invocations are rejected before any repo state is touched.
func TestRunValidation(t *testing.T) {
	t.Run("two commits", func(t *testing.T) {
		r, _ := setup(t)
		if err := Run(r, []string{"reset", "a", "b"}); err == nil {
			t.Error("expected error for two commits, got nil")
		}
	})
	t.Run("empty repo, no target", func(t *testing.T) {
		r, _ := setup(t)
		if err := Run(r, []string{"reset"}); err == nil {
			t.Error("expected error resetting with no HEAD, got nil")
		}
	})
	t.Run("unknown commit", func(t *testing.T) {
		r, _ := setup(t)
		commitTree(t, r, map[string]string{"a.txt": "one"})
		if err := Run(r, []string{"reset", "ffffffffffffffffffffffffffffffffffffffff"}); err == nil {
			t.Error("expected error for unknown commit, got nil")
		}
	})
}

// A soft reset moves the branch/HEAD but leaves the index and worktree alone,
// so previously staged files stay staged.
func TestRunSoft(t *testing.T) {
	r, _ := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})

	out := capture(t, func() error { return Run(r, []string{"reset", "--soft", id1}) })
	if !strings.Contains(out, "Reset soft") || !strings.Contains(out, "master") {
		t.Fatalf("output = %q, want 'Reset soft ... master'", out)
	}
	if head, _ := r.HEAD(); head != id1 {
		t.Errorf("HEAD = %s, want %s", head, id1)
	}
	entries, err := add.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	// Soft leaves the index as it was (two entries from the later commit).
	if len(entries) != 2 {
		t.Errorf("index after soft reset = %+v, want 2 untouched entries", entries)
	}
	if _, err := os.Stat("b.txt"); err != nil {
		t.Error("soft reset should not touch the working tree, but b.txt is gone")
	}
}

// A mixed reset rebuilds the index to match the target but leaves files on disk.
func TestRunMixed(t *testing.T) {
	r, _ := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})

	out := capture(t, func() error { return Run(r, []string{"reset", id1}) }) // default mixed
	if !strings.Contains(out, "Reset mixed") {
		t.Fatalf("output = %q, want 'Reset mixed'", out)
	}
	entries, err := add.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Errorf("index after mixed reset = %+v, want exactly a.txt", entries)
	}
	// Mixed leaves the worktree, so b.txt is still on disk.
	if _, err := os.Stat("b.txt"); err != nil {
		t.Error("mixed reset should leave b.txt on disk")
	}
}

// A hard reset rebuilds the index AND rewrites the worktree, removing tracked
// files the target commit lacks.
func TestRunHard(t *testing.T) {
	r, _ := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})

	out := capture(t, func() error { return Run(r, []string{"reset", "--hard", id1}) })
	if !strings.Contains(out, "Reset hard") {
		t.Fatalf("output = %q, want 'Reset hard'", out)
	}
	if _, err := os.Stat("b.txt"); err == nil {
		t.Error("hard reset should have removed b.txt from the working tree")
	}
	if data, err := os.ReadFile("a.txt"); err != nil || string(data) != "one" {
		t.Errorf("working tree a.txt = %q (err %v), want one", data, err)
	}
	entries, err := add.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Errorf("index after hard reset = %+v, want exactly a.txt", entries)
	}
}
