package commit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/log"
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

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyMessageRejected(t *testing.T) {
	r := setup(t)
	if _, err := Create(r, ""); err == nil {
		t.Fatal("expected error for empty message")
	}
}

func TestFirstCommitSetsHEAD(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	id, err := Create(r, "first")
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("Create returned empty commit id")
	}
	head, err := r.HEAD()
	if err != nil {
		t.Fatal(err)
	}
	if head != id {
		t.Fatalf("HEAD=%q want %q", head, id)
	}
	if !log.ValidID(head) {
		t.Fatalf("HEAD=%q, want a 40-hex-char commit id", head)
	}
	tip, err := r.BranchTip(repo.DefaultBranch)
	if err != nil || tip != id {
		t.Fatalf("master tip=%q want %q (err=%v)", tip, id, err)
	}
	// Content lives in the object store, reachable via the commit's tree.
	if got := readCommitFile(r, head, "a.txt"); string(got) != "A" {
		t.Errorf("committed content = %q, want %q", got, "A")
	}
}

// A file staged with new content is committed with that content, not whatever
// happens to be in the working tree at commit time.
func TestStagedContentWins(t *testing.T) {
	r := setup(t)
	const content = "staged content\n"
	if err := add.StageContent(r, "a.txt", []byte(content)); err != nil {
		t.Fatalf("StageContent: %v", err)
	}
	if _, err := Create(r, "from staged"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Make the working tree differ from what was staged.
	if err := os.WriteFile(filepath.Join(r.Root(), "a.txt"), []byte("working tree content\n"), 0o644); err != nil {
		t.Fatalf("write worktree: %v", err)
	}
	head, err := r.HEAD()
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	got := readCommitFile(r, head, "a.txt")
	if string(got) != content {
		t.Errorf("committed content = %q, want staged %q", got, content)
	}
}

func TestNoChangeRejected(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(r, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(r, "noop"); err != nil {
		t.Fatal(err)
	}
	lines, err := log.GetAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatalf("expected 1 commit, got %d", len(lines))
	}
}

func TestHasChangesDetectsStaged(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	write(t, "src/b.txt", "B")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, "src/b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(r, "init"); err != nil {
		t.Fatal(err)
	}
	baseID, _ := r.HEAD()

	unchanged, err := hasChangesFor(r, baseID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged {
		t.Fatal("expected no changes right after a commit")
	}

	// A working edit that is staged counts as a change.
	write(t, "a.txt", "modified")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	changed, err := hasChangesFor(r, baseID)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected staged change to be detected")
	}

	// A new staged file counts as a change.
	write(t, "c.txt", "NEW")
	if err := add.AppendTrackedFile(r, "c.txt"); err != nil {
		t.Fatal(err)
	}
	changed, err = hasChangesFor(r, baseID)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected new file to be detected")
	}
}

func TestStagedDeletionCommitted(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	write(t, "b.txt", "B")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(r, "both"); err != nil {
		t.Fatal(err)
	}

	// Delete a tracked file's working copy, then stage the deletion.
	if err := os.Remove("b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := add.StagePath(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	id, err := Create(r, "drop b")
	if err != nil {
		t.Fatal(err)
	}
	files, err := SnapshotFiles(r, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "b.txt" {
			t.Fatal("b.txt should not be in the new commit snapshot")
		}
	}
	line, err := log.GetLast(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "Parent: ") {
		t.Fatalf("log line missing parent: %q", line)
	}
}

func TestParentLinkage(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	firstID, err := Create(r, "first")
	if err != nil {
		t.Fatal(err)
	}
	write(t, "a.txt", "B")
	if err := add.AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(r, "second"); err != nil {
		t.Fatal(err)
	}
	lines, err := log.GetAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 commits, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "Parent: "+firstID) {
		t.Fatalf("second commit line missing parent: %q", lines[0])
	}
}
