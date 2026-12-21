package cliadd

import (
	"os"
	"testing"

	"go-vcs/core/add"
	"go-vcs/storage/repo"
)

func setup(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunStagesAndLists(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("b.txt", []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	// "add b.txt" stages it.
	if err := Run(r, []string{"add", "b.txt"}); err != nil {
		t.Fatal(err)
	}
	files, _ := add.GetTrackedFiles(r)
	if len(files) != 1 || files[0] != "b.txt" {
		t.Fatalf("got %v", files)
	}
	// "add" with no files lists tracked files and leaves the index unchanged.
	if err := Run(r, []string{"add"}); err != nil {
		t.Fatal(err)
	}
	files, _ = add.GetTrackedFiles(r)
	if len(files) != 1 {
		t.Fatalf("listing changed index: %v", files)
	}
}

func TestUntrack(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Untrack(r, []string{"untrack", "a.txt"}); err != nil {
		t.Fatal(err)
	}
	files, _ := add.GetTrackedFiles(r)
	if len(files) != 0 {
		t.Fatalf("a.txt still tracked: %v", files)
	}
	// The working file stays on disk.
	if _, err := os.Stat("a.txt"); err != nil {
		t.Fatalf("working file removed: %v", err)
	}
}
