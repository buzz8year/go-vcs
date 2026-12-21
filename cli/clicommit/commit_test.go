package clicommit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	addcmd "go-vcs/core/add"
	"go-vcs/core/commit"
	logcmd "go-vcs/core/log"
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

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stage snapshots the given paths into the index without committing.
func stage(t *testing.T, r *repo.Repo, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := addcmd.AppendTrackedFile(r, p); err != nil {
			t.Fatal(err)
		}
	}
}

// committedFile reads the content of path as stored in commit commitID,
// mirroring the core object-storage read path (commit -> tree -> blob).
func committedFile(t *testing.T, r *repo.Repo, commitID, path string) string {
	t.Helper()
	h, err := object.ParseHash(commitID)
	if err != nil {
		t.Fatalf("ParseHash(%q): %v", commitID, err)
	}
	c, err := object.ReadCommit(r, h)
	if err != nil {
		t.Fatalf("ReadCommit(%q): %v", commitID, err)
	}
	blobHash, err := object.LookupFile(r, c.Tree, path)
	if err != nil {
		t.Fatalf("LookupFile(%q, %q): %v", commitID, path, err)
	}
	_, content, err := object.Read(r, blobHash)
	if err != nil {
		t.Fatalf("Read blob for %q: %v", path, err)
	}
	return string(content)
}

func logLen(t *testing.T, r *repo.Repo) int {
	t.Helper()
	lines, err := logcmd.GetAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return len(lines)
}

func TestRunFirstCommitSetsHEADAndTip(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")

	if err := Run(r, []string{"commit", "-m", "first"}); err != nil {
		t.Fatal(err)
	}
	head, _ := r.HEAD()
	if head == "" {
		t.Fatal("HEAD empty after commit")
	}
	tip, _ := r.BranchTip(repo.DefaultBranch)
	if tip != head {
		t.Fatalf("branch tip=%q want %q", tip, head)
	}
	if committedFile(t, r, head, "a.txt") != "A" {
		t.Fatalf("committed a.txt=%q want A", committedFile(t, r, head, "a.txt"))
	}
	if logLen(t, r) != 1 {
		t.Fatalf("log length=%d want 1", logLen(t, r))
	}
}

func TestRunParentLinkage(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "init", "project"}); err != nil {
		t.Fatal(err)
	}
	firstID := commit.BaseCommitID(r)

	write(t, "a.txt", "B")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "-m", "second"}); err != nil {
		t.Fatal(err)
	}
	secondID := commit.BaseCommitID(r)
	if secondID == firstID {
		t.Fatal("second commit should differ")
	}
	if logLen(t, r) != 2 {
		t.Fatalf("log length=%d want 2", logLen(t, r))
	}

	// The positional message "init project" (no -m) must not become "init".
	first, found, err := logcmd.Find(r, firstID)
	if err != nil || !found {
		t.Fatalf("first commit not in log: found=%v err=%v", found, err)
	}
	if !strings.Contains(first.Message, "init project") {
		t.Fatalf("first message=%q want 'init project'", first.Message)
	}
	if len(first.Parents) != 0 {
		t.Fatalf("first commit parents=%v want none", first.Parents)
	}

	second, found, err := logcmd.Find(r, secondID)
	if err != nil || !found {
		t.Fatalf("second commit not in log: found=%v err=%v", found, err)
	}
	if len(second.Parents) != 1 || second.Parents[0] != firstID {
		t.Fatalf("second parents=%v want [%s]", second.Parents, firstID)
	}
	if committedFile(t, r, secondID, "a.txt") != "B" {
		t.Fatalf("second a.txt=%q want B", committedFile(t, r, secondID, "a.txt"))
	}
}

func TestRunNoOpLeavesHistory(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "-m", "one"}); err != nil {
		t.Fatal(err)
	}
	firstID := commit.BaseCommitID(r)

	// Same staged tree as HEAD: the second commit is a no-op.
	if err := Run(r, []string{"commit", "-m", "two"}); err != nil {
		t.Fatal(err)
	}
	if commit.BaseCommitID(r) != firstID {
		t.Fatal("no-op commit must not advance HEAD")
	}
	if logLen(t, r) != 1 {
		t.Fatalf("log length=%d want 1 (no-op must not append)", logLen(t, r))
	}
}

func TestRunAmendKeepsParents(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "-m", "one"}); err != nil {
		t.Fatal(err)
	}
	firstID := commit.BaseCommitID(r)

	write(t, "a.txt", "B")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "-m", "two"}); err != nil {
		t.Fatal(err)
	}
	twoID := commit.BaseCommitID(r)
	if twoID == firstID {
		t.Fatal("two should differ from one")
	}

	// Amend rewrites the last commit's content/message, keeping its parent.
	write(t, "a.txt", "C")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "--amend", "-m", "two-edited"}); err != nil {
		t.Fatal(err)
	}
	amended := commit.BaseCommitID(r)
	if amended == twoID {
		t.Fatal("amend should produce a new commit id")
	}
	if committedFile(t, r, amended, "a.txt") != "C" {
		t.Fatalf("amended a.txt=%q want C", committedFile(t, r, amended, "a.txt"))
	}
	entry, found, err := logcmd.Find(r, amended)
	if err != nil || !found {
		t.Fatalf("amended commit not in log: found=%v err=%v", found, err)
	}
	if len(entry.Parents) != 1 || entry.Parents[0] != firstID {
		t.Fatalf("amended parents=%v want [%s]", entry.Parents, firstID)
	}
	if !strings.Contains(entry.Message, "two-edited") {
		t.Fatalf("amended message=%q want 'two-edited'", entry.Message)
	}
	// The replaced commit must be unreachable from HEAD. The append-only log
	// file still keeps the old "two" entry physically, but the logical chain
	// from the amended commit is two-edited -> one.
	head, _ := r.HEAD()
	if head != amended {
		t.Fatalf("HEAD=%q want amended %q", head, amended)
	}
	reachable, err := logcmd.Ancestors(r, amended)
	if err != nil {
		t.Fatal(err)
	}
	if len(reachable) != 2 {
		t.Fatalf("reachable history length=%d want 2", len(reachable))
	}
	for _, id := range reachable {
		if id == twoID {
			t.Fatalf("amended-over commit %q still reachable from HEAD", twoID)
		}
	}
}

func TestRunExplicitParents(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")
	if err := Run(r, []string{"commit", "-m", "one"}); err != nil {
		t.Fatal(err)
	}
	firstID := commit.BaseCommitID(r)

	write(t, "a.txt", "B")
	stage(t, r, "a.txt")
	// A merge commit with two explicit parents (firstID twice as a stand-in
	// for two real branch tips).
	if err := Run(r, []string{"commit", "-m", "merge", "--parents", firstID + " " + firstID}); err != nil {
		t.Fatal(err)
	}
	mergeID := commit.BaseCommitID(r)
	entry, found, err := logcmd.Find(r, mergeID)
	if err != nil || !found {
		t.Fatalf("merge commit not in log: found=%v err=%v", found, err)
	}
	if len(entry.Parents) != 2 {
		t.Fatalf("merge parents=%v want two", entry.Parents)
	}
}

func TestRunMessageFlags(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stage(t, r, "a.txt")

	if err := Run(r, []string{"commit"}); err == nil {
		t.Error("Run(commit) = nil, want error for missing message")
	}
	if err := Run(r, []string{"commit", "-m"}); err == nil {
		t.Error("Run(commit -m) = nil, want error for empty -m")
	}
	if err := Run(r, []string{"commit", "-m", "   "}); err == nil {
		t.Error("Run(commit -m whitespace) = nil, want error for empty message")
	}
	if err := Run(r, []string{"commit", "-m", "one\ntwo"}); err == nil {
		t.Error("Run(commit -m with newline) = nil, want error")
	}
}

func TestRunStagedDeletion(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	write(t, "b.txt", "B")
	stage(t, r, "a.txt", "b.txt")
	if err := Run(r, []string{"commit", "-m", "two"}); err != nil {
		t.Fatal(err)
	}

	if err := addcmd.StageDeletion(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"commit", "-m", "drop b"}); err != nil {
		t.Fatal(err)
	}
	paths, err := commit.SnapshotFiles(r, commit.BaseCommitID(r))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if p == "b.txt" {
			t.Fatalf("b.txt still in snapshot: %v", paths)
		}
	}
	if committedFile(t, r, commit.BaseCommitID(r), "a.txt") != "A" {
		t.Fatalf("a.txt=%q want A", committedFile(t, r, commit.BaseCommitID(r), "a.txt"))
	}
}
