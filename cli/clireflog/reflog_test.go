package clireflog

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/object"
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
	if err := r.SetUsername("tester"); err != nil {
		t.Fatal(err)
	}
	return r
}

// commitFile stages one new file and commits it, returning the commit id.
func commitFile(t *testing.T, r *repo.Repo, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.Root(), name), []byte(content+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	blob, err := object.Write(r, object.TypeBlob, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := add.Save(r, []add.Entry{{Path: name, Hash: blob.String()}}); err != nil {
		t.Fatal(err)
	}
	id, err := commit.Create(r, "add "+name)
	if err != nil {
		t.Fatalf("commit %q: %v", name, err)
	}
	return id
}

// captureOutput redirects stdout for the duration of fn and returns it.
func captureOutput(t *testing.T, fn func() error) string {
	t.Helper()
	old := os.Stdout
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wr
	runErr := fn()
	wr.Close()
	os.Stdout = old
	out, err := io.ReadAll(rd)
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("unexpected error: %v", runErr)
	}
	return string(out)
}

// TestRunHeadReflog exercises the default HEAD reflog path end to end.
func TestRunHeadReflog(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A")
	got := captureOutput(t, func() error { return Run(r, []string{"reflog"}) })
	if !strings.Contains(got, "HEAD@{0}") {
		t.Errorf("expected HEAD@{0} in reflog output, got:\n%s", got)
	}
}

// TestRunEmptyRepo covers the no-entries branch: a fresh repo prints a note.
func TestRunEmptyRepo(t *testing.T) {
	r := setup(t)
	got := captureOutput(t, func() error { return Run(r, []string{"reflog"}) })
	if !strings.Contains(got, "no reflog entries") {
		t.Errorf("expected empty note for a fresh repo, got:\n%s", got)
	}
}
