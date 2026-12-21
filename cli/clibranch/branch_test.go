package clibranch

import (
	"io"
	"os"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/repo"
)

// These tests cover only the CLI layer: argument parsing and routing to the
// core branch operations. The business rules (tip selection, duplicate/invalid
// name rejection, list formatting, delete semantics) live in
// core/branch/branch_test.go.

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

func commitFile(t *testing.T, r *repo.Repo, path, content, message string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
	id, err := commit.Create(r, message)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// capture runs fn with os.Stdout redirected and returns everything it wrote.
func capture(t *testing.T, fn func() error) string {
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

func TestRunDispatches(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")

	// "branch <name>" must route to branch.Create.
	if err := Run(r, []string{"branch", "tmp"}); err != nil {
		t.Fatal(err)
	}
	tip, err := r.BranchTip("tmp")
	if err != nil {
		t.Fatal(err)
	}
	if tip == "" {
		t.Fatal("branch tmp was not created")
	}

	// "branch" must route to branch.List and print the branches.
	out := capture(t, func() error { return Run(r, []string{"branch"}) })
	if !strings.Contains(out, "master") {
		t.Fatalf("list output missing master:\n%s", out)
	}

	// "branch -d <name>" must route to branch.Delete.
	if err := Run(r, []string{"branch", "-d", "tmp"}); err != nil {
		t.Fatal(err)
	}
	names, err := r.BranchNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == "tmp" {
			t.Fatalf("tmp should be deleted, got %v", names)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	r := setup(t)
	// "-d" with no branch name is a malformed command.
	if err := Run(r, []string{"branch", "-d"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error for 'branch -d' with no name, got %v", err)
	}
	// More than the supported forms is a malformed command.
	if err := Run(r, []string{"branch", "a", "b", "c"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error for too many arguments, got %v", err)
	}
}
