package status

import (
	"io"
	"os"
	"strings"
	"testing"

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	"go-vcs/repo"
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

func TestRunEmptyRepo(t *testing.T) {
	r := setup(t)
	out := capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "No commits yet") {
		t.Fatalf("output=%q, want mention of missing commits", out)
	}
}

func TestRunReportsStagedChanges(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := commitcmd.Create(r, "first"); err != nil {
		t.Fatal(err)
	}

	out := capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "matches") {
		t.Fatalf("clean tree should report nothing, got %q", out)
	}

	// Stage a change without touching the working file again.
	if err := os.WriteFile("a.txt", []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	out = capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "Changes staged for the next commit:") || !strings.Contains(out, "modified: a.txt") {
		t.Fatalf("output=%q, want staged modification", out)
	}
	if strings.Contains(out, "Changes not staged") {
		t.Fatalf("output=%q, must not list unstaged changes", out)
	}
}

func TestRunSeparatesStagedFromUnstaged(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := commitcmd.Create(r, "first"); err != nil {
		t.Fatal(err)
	}

	// Stage B, then edit the working file to C without re-staging.
	if err := os.WriteFile("a.txt", []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("a.txt", []byte("C\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "Changes staged for the next commit:") {
		t.Fatalf("output=%q, want staged section", out)
	}
	if !strings.Contains(out, "Changes not staged") {
		t.Fatalf("output=%q, want unstaged section", out)
	}
	stagedPart, rest, _ := strings.Cut(out, "Changes not staged")
	if strings.Count(stagedPart, "modified: a.txt") != 1 || strings.Count(rest, "modified: a.txt") != 1 {
		t.Fatalf("output=%q, want one modified line in each section", out)
	}
}

func TestRunReportsWorkingDeletion(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := commitcmd.Create(r, "first"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("a.txt"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "deleted: a.txt") {
		t.Fatalf("output=%q, want working deletion", out)
	}

	// Staging the deletion moves it into the staged section.
	if err := addcmd.StagePath(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	out = capture(t, func() error { return Run(r, []string{"status"}) })
	if !strings.Contains(out, "Changes staged for the next commit:") || !strings.Contains(out, "deleted: a.txt") {
		t.Fatalf("output=%q, want staged deletion", out)
	}
	if strings.Contains(out, "Changes not staged") {
		t.Fatalf("output=%q, deletion is staged, nothing should remain unstaged", out)
	}
}
