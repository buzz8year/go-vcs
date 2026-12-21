package clidiff

import (
	"io"
	"os"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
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

// writeStage writes a file and stages it (without updating the working copy
// afterwards, unless noted).
func writeStage(t *testing.T, r *repo.Repo, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
}

// The -w short flag must behave identically to --worktree. The underlying
// worktree comparison itself is covered in go-vcs/core/diff.
func TestWorktreeShortFlag(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	if _, err := commit.Create(r, "base"); err != nil {
		t.Fatal(err)
	}
	writeStage(t, r, "a.txt", "B\n")
	if err := os.WriteFile("a.txt", []byte("C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r, []string{"diff", "-w"}) })
	if !strings.Contains(out, "-B") || !strings.Contains(out, "+C") {
		t.Fatalf("-w diff=%q, want staged vs working", out)
	}
}

func TestUnknownOption(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"diff", "--bogus"}); err == nil {
		t.Fatal("expected error for unknown option")
	}
}
