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

func writeStage(t *testing.T, r *repo.Repo, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
}

func TestStagedDiff(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "one\ntwo\n")
	if _, err := commit.Create(r, "base"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r, []string{"diff"}) })
	if !strings.Contains(out, "No differences.") {
		t.Fatalf("output=%q", out)
	}

	writeStage(t, r, "a.txt", "one\ntwo changed\nthree\n")
	out = capture(t, func() error { return Run(r, []string{"diff"}) })
	if !strings.Contains(out, "-two") || !strings.Contains(out, "+two changed") || !strings.Contains(out, "+three") {
		t.Fatalf("staged diff=%q, want removed and added lines", out)
	}
	// Unstaged working edits must not appear in the staged diff.
	if err := os.WriteFile("a.txt", []byte("working only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = capture(t, func() error { return Run(r, []string{"diff"}) })
	if strings.Contains(out, "working only") {
		t.Fatalf("staged diff leaked working changes: %q", out)
	}
}

func TestWorktreeDiff(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	if _, err := commit.Create(r, "base"); err != nil {
		t.Fatal(err)
	}
	writeStage(t, r, "a.txt", "B\n")
	if err := os.WriteFile("a.txt", []byte("C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r, []string{"diff", "--worktree"}) })
	if !strings.Contains(out, "-B") || !strings.Contains(out, "+C") {
		t.Fatalf("worktree diff=%q, want staged vs working", out)
	}
	if strings.Contains(out, "-A") {
		t.Fatalf("worktree diff should not mention base content: %q", out)
	}
}

// The -w short flag must behave identically to --worktree.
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
		t.Fatalf("-w diff=%q, want staged vs working (same as --worktree)", out)
	}
}

func TestStagedDeletionShowsAsRemoval(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "keep\n")
	writeStage(t, r, "b.txt", "gone\n")
	if _, err := commit.Create(r, "base"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := add.StagePath(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r, []string{"diff"}) })
	if !strings.Contains(out, "b.txt") || !strings.Contains(out, "-gone") {
		t.Fatalf("diff=%q, want staged deletion of b.txt", out)
	}
}

func TestUnknownOption(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"diff", "--bogus"}); err == nil {
		t.Fatal("expected error for unknown option")
	}
}
