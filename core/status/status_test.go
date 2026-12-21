package status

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

// writeStage creates a file and stages it, failing the test on any error.
func writeStage(t *testing.T, r *repo.Repo, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
}

func TestRunEmptyRepo(t *testing.T) {
	r := setup(t)
	out := capture(t, func() error { return Run(r) })
	if !strings.Contains(out, "On branch master") {
		t.Errorf("output missing branch line: %q", out)
	}
	if !strings.Contains(out, "No commits yet") {
		t.Errorf("output missing 'No commits yet': %q", out)
	}
}

func TestRunReportsStagedChanges(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	_, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	writeStage(t, r, "b.txt", "B\n")
	out := capture(t, func() error { return Run(r) })
	if !strings.Contains(out, "Changes staged for the next commit:") {
		t.Errorf("output missing staged section: %q", out)
	}
	if !strings.Contains(out, "new: b.txt") {
		t.Errorf("output missing 'new: b.txt': %q", out)
	}
}

// A file that was committed, then modified in the working tree without
// staging must appear under "not staged" only — never under "staged".
func TestRunWorkingFileDiffersFromCommitted(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "one\n")
	_, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("a.txt", []byte("two\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r) })
	if !strings.Contains(out, "Changes not staged") {
		t.Errorf("output missing unstaged section: %q", out)
	}
	if !strings.Contains(out, "modified: a.txt") {
		t.Errorf("output missing 'modified: a.txt': %q", out)
	}
	if strings.Contains(out, "Changes staged for the next commit") {
		t.Errorf("nothing is staged, but output has a staged section: %q", out)
	}
}

// Deleting a file from the index (add with the file gone) stages its
// removal; it must appear under "staged" and not under "not staged".
func TestRunStagedDeletionIsReported(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "one\n")
	_, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := add.StagePath(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r) })
	if !strings.Contains(out, "Changes staged for the next commit:") {
		t.Errorf("output missing staged section: %q", out)
	}
	if !strings.Contains(out, "deleted: a.txt") {
		t.Errorf("output missing 'deleted: a.txt': %q", out)
	}
	if strings.Contains(out, "Changes not staged") {
		t.Errorf("deletion is staged, but output reports it as unstaged: %q", out)
	}
}

func TestRunCleanIndexAndWorktree(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	_, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r) })
	if !strings.Contains(out, "Nothing to report") {
		t.Errorf("clean repo should say nothing to report, got: %q", out)
	}
}
