package checkout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	addcmd "go-vcs/command/add"
	commit "go-vcs/command/commit"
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

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func stageAndCommit(t *testing.T, r *repo.Repo, message string, paths ...string) string {
	t.Helper()
	for _, p := range paths {
		if err := addcmd.AppendTrackedFile(r, p); err != nil {
			t.Fatal(err)
		}
	}
	id, err := commit.Create(r, message)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRestoresAndSetsHEAD(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "init", "a.txt")
	write(t, "a.txt", "modified")
	secondID := stageAndCommit(t, r, "next", "a.txt")
	if secondID == firstID {
		t.Fatal("second commit should differ")
	}

	if err := Run(r, []string{"checkout", firstID}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "A" {
		t.Fatalf("a.txt not restored: %q", b)
	}
	head, _ := r.HEAD()
	if head != firstID {
		t.Fatalf("HEAD not updated: %q != %q", head, firstID)
	}
	branch, _ := r.Branch()
	if branch != repo.DetachedBranch {
		t.Fatalf("checkout by id should detach, branch=%q", branch)
	}
}

func TestRejectsUncommittedChanges(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "init", "a.txt")

	// Staged but uncommitted work makes a switch destructive: refuse.
	write(t, "c.txt", "NEW")
	if err := addcmd.AppendTrackedFile(r, "c.txt"); err != nil {
		t.Fatal(err)
	}
	err := Run(r, []string{"checkout", firstID})
	if err == nil {
		t.Fatal("expected refusal with staged changes")
	}
	if !strings.Contains(err.Error(), "local changes would be lost") {
		t.Fatalf("error=%q, want local-changes message", err)
	}

	// A working edit that was never staged also blocks the switch.
	if err := addcmd.StageDeletion(r, "c.txt"); err != nil {
		t.Fatal(err)
	}
	write(t, "a.txt", "dirty")
	if err := Run(r, []string{"checkout", firstID}); err == nil {
		t.Fatal("expected refusal with unstaged edits")
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "dirty" {
		t.Fatalf("refused checkout must not touch the working file: %q", b)
	}
}

func TestCheckoutRemovesStaleFiles(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "init", "a.txt")
	write(t, "c.txt", "NEW")
	stageAndCommit(t, r, "with-c", "a.txt", "c.txt")

	if err := Run(r, []string{"checkout", firstID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile("c.txt"); !os.IsNotExist(err) {
		t.Fatalf("c.txt should be removed when switching to a commit without it: %v", err)
	}
	entries, err := addcmd.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Fatalf("index after checkout=%v, want only a.txt", entries)
	}
}

func TestUnknownCommitError(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"checkout", "deadbeef"}); err == nil {
		t.Fatal("expected error for unknown commit")
	}
}

func TestNestedRestore(t *testing.T) {
	r := setup(t)
	write(t, "src/a.txt", "SRC")
	write(t, "lib/a.txt", "LIB")
	id := stageAndCommit(t, r, "nested", "src/a.txt", "lib/a.txt")
	write(t, "src/a.txt", "BBBB")
	write(t, "lib/a.txt", "CCCC")
	stageAndCommit(t, r, "nested-edited", "src/a.txt", "lib/a.txt")

	if err := Run(r, []string{"checkout", id}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("src/a.txt"); string(b) != "SRC" {
		t.Fatalf("src/a.txt=%q", b)
	}
	if b, _ := os.ReadFile("lib/a.txt"); string(b) != "LIB" {
		t.Fatalf("lib/a.txt=%q", b)
	}
}

func TestRunRejectsInvalidID(t *testing.T) {
	r := setup(t)
	for _, id := range []string{"", "../../evil", "not-a-commit-id", "0123456789abcdef0123456789abcdef012345!"} {
		if err := Run(r, []string{"checkout", id}); err == nil {
			t.Errorf("Run(checkout %q) = nil, want error for malformed target", id)
		}
	}
}

func TestCreateBranchAndSwitchBack(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "init", "a.txt")

	if err := Run(r, []string{"checkout", "-b", "feature"}); err != nil {
		t.Fatal(err)
	}
	branch, _ := r.Branch()
	if branch != "feature" {
		t.Fatalf("branch=%q, want feature", branch)
	}
	tip, _ := r.BranchTip("feature")
	if tip != firstID {
		t.Fatalf("feature tip=%q want %q", tip, firstID)
	}

	write(t, "a.txt", "B")
	featureID := stageAndCommit(t, r, "on feature", "a.txt")

	if err := Run(r, []string{"checkout", repo.DefaultBranch}); err != nil {
		t.Fatal(err)
	}
	branch, _ = r.Branch()
	if branch != repo.DefaultBranch {
		t.Fatalf("branch=%q, want master", branch)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "A" {
		t.Fatalf("a.txt should be restored to A on master: %q", b)
	}

	if err := Run(r, []string{"checkout", "feature"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "B" {
		t.Fatalf("a.txt should be B on feature: %q", b)
	}
	head, _ := r.HEAD()
	if head != featureID {
		t.Fatalf("HEAD=%q want %q", head, featureID)
	}
}
