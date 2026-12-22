package command_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/command"
	"go-vcs/core/add"
	"go-vcs/core/log"
	"go-vcs/storage/repo"
)

func handler(t *testing.T, name string, r *repo.Repo, args []string) error {
	t.Helper()
	idx := command.GetIndex(name)
	if idx == -1 {
		t.Fatalf("no command %q", name)
	}
	return command.Get(idx).Handler(r, append([]string{name}, args...))
}

func TestFullLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := handler(t, "config", r, []string{"alice", "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "alice" {
		t.Fatalf("username=%q", u)
	}

	// Track two files and commit.
	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "b.txt"), []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"src/b.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "initial commit"}); err != nil {
		t.Fatal(err)
	}

	firstID, _ := r.HEAD()
	if firstID == "" {
		t.Fatal("HEAD empty after commit")
	}

	// Modify only a.txt (sorts first) and commit again — regression guard.
	// Under the staged model the edit must be re-added before commit
	// records it: commit captures what add staged, nothing else.
	if err := os.WriteFile("a.txt", []byte("A2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "stale"}); err != nil {
		t.Fatal(err)
	}
	if id, _ := r.HEAD(); id != firstID {
		t.Fatal("commit without re-staging must not create a new commit")
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "update a"}); err != nil {
		t.Fatal(err)
	}
	secondID, _ := r.HEAD()
	if secondID == firstID {
		t.Fatal("second commit did not create a new id")
	}

	// Log shows newest first with parent link and the message intact.
	lines, _ := log.GetAll(r)
	if len(lines) != 2 || !strings.Contains(lines[0], "Parent: "+firstID) {
		t.Fatalf("log=%v", lines)
	}
	if !strings.Contains(lines[0], "Message: update a") {
		t.Fatalf("message lost: %q", lines[0])
	}

	// Checkout the first commit restores a.txt and moves HEAD back.
	if err := handler(t, "checkout", r, []string{firstID}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "A\n" {
		t.Fatalf("a.txt after checkout=%q", b)
	}
	if head, _ := r.HEAD(); head != firstID {
		t.Fatalf("HEAD=%q want %q", head, firstID)
	}

	// Nested file survives checkout with correct content.
	if err := handler(t, "checkout", r, []string{secondID}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "src", "b.txt")); string(b) != "B\n" {
		t.Fatalf("src/b.txt=%q", b)
	}

	// untrack removes from index but keeps the file.
	if err := handler(t, "untrack", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	files, _ := add.GetTrackedFiles(r)
	for _, f := range files {
		if f == "a.txt" {
			t.Fatal("a.txt still tracked after untrack")
		}
	}
	if _, err := os.Stat("a.txt"); err != nil {
		t.Fatal("untrack deleted the working file")
	}
}

func TestBranchMergeDiffLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "config", r, []string{"bob", "bob@example.com"}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "base"}); err != nil {
		t.Fatal(err)
	}
	baseID, _ := r.HEAD()

	// Branch feature off master and change a.txt there.
	if err := handler(t, "checkout", r, []string{"-b", "feature"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("a.txt", []byte("F\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "on feature"}); err != nil {
		t.Fatal(err)
	}
	featureID, _ := r.HEAD()
	lines, _ := log.GetAll(r)
	if !strings.Contains(lines[0], "Parent: "+baseID) {
		t.Fatalf("feature commit should record master's base %q as parent: %q", baseID, lines[0])
	}

	// Back on master, add a different file.
	if err := handler(t, "checkout", r, []string{"master"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "A\n" {
		t.Fatalf("a.txt on master=%q, want A", b)
	}
	if err := os.WriteFile("b.txt", []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"b.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "on master"}); err != nil {
		t.Fatal(err)
	}
	masterID, _ := r.HEAD()

	// diff (staged vs base) shows nothing pending after commits.
	if err := handler(t, "diff", r, nil); err != nil {
		t.Fatal(err)
	}

	// Clean merge: different files touched, no overlap.
	if err := handler(t, "merge", r, []string{"feature"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "F\n" {
		t.Fatalf("a.txt after merge=%q, want F", b)
	}
	if b, _ := os.ReadFile("b.txt"); string(b) != "B\n" {
		t.Fatalf("b.txt after merge=%q, want B", b)
	}
	mergeID, _ := r.HEAD()
	if mergeID == masterID {
		t.Fatal("merge should create a commit")
	}
	lines, _ = log.GetAll(r)
	if !strings.Contains(lines[0], "Parent: "+masterID+" Parent: "+featureID) {
		t.Fatalf("merge log line missing two parents: %q", lines[0])
	}

	// Conflicting merge: both branches edit a.txt differently.
	if err := os.WriteFile("a.txt", []byte("C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "master edit"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "checkout", r, []string{"feature"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("a.txt", []byte("G\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "feature edit"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "checkout", r, []string{"master"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "merge", r, []string{"feature"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); !strings.Contains(string(b), "<<<<<<<") {
		t.Fatalf("a.txt should carry conflict markers, got %q", b)
	}
	head, _ := r.HEAD()
	if head == mergeID {
		t.Fatal("conflicted merge must not commit")
	}

	// Resolve, stage, commit: history continues normally.
	if err := os.WriteFile("a.txt", []byte("R\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", "resolve conflict"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "R\n" {
		t.Fatalf("a.txt after resolve=%q, want R", b)
	}

	// Branch listing marks the current branch.
	if err := handler(t, "branch", r, nil); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "branch", r, []string{"-d", "feature"}); err != nil {
		t.Fatal(err)
	}
	names, _ := r.BranchNames()
	for _, n := range names {
		if n == "feature" {
			t.Fatal("feature should be deleted")
		}
	}
}

func TestRegistryCoversAllCommands(t *testing.T) {
	for _, name := range []string{"init", "config", "add", "untrack", "status", "commit", "log", "checkout", "branch", "merge", "reset", "revert", "diff"} {
		if command.GetIndex(name) < 0 {
			t.Errorf("command %q missing from registry", name)
		}
	}
	if command.GetIndex("nope") >= 0 {
		t.Error("command.GetIndex(nope) should be -1")
	}
}

func setupRepo(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "config", r, []string{"alice", "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	return r
}

// addCommit writes path with content, stages it, and commits with msg.
func addCommit(t *testing.T, r *repo.Repo, path string, content []byte, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.Root(), path), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "add", r, []string{path}); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "commit", r, []string{"-m", msg}); err != nil {
		t.Fatal(err)
	}
}

func TestResetSoftMixedHard(t *testing.T) {
	r := setupRepo(t)

	addCommit(t, r, "a.txt", []byte("one\n"), "base")
	id1, _ := r.HEAD()
	addCommit(t, r, "b.txt", []byte("bee\n"), "add b")
	id2, _ := r.HEAD()
	if id1 == id2 {
		t.Fatal("expected distinct commit ids")
	}

	// --soft moves the pointer but keeps the staged index (b.txt stays staged)
	// and the working files.
	if err := handler(t, "reset", r, []string{"--soft", id1[:12]}); err != nil {
		t.Fatal(err)
	}
	if head, _ := r.HEAD(); head != id1 {
		t.Fatalf("soft reset should move HEAD to %s, got %s", id1[:12], head[:12])
	}
	if tracked, _ := add.GetTrackedFiles(r); !containsStr(tracked, "b.txt") {
		t.Fatalf("soft reset should keep b.txt staged, got %v", tracked)
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "b.txt")); err != nil {
		t.Fatal("soft reset must not touch the working tree")
	}

	// --mixed (default) rebuilds the index to the target tree, unstaging
	// b.txt, but still leaves the working file in place.
	if err := handler(t, "reset", r, []string{id1[:12]}); err != nil {
		t.Fatal(err)
	}
	if tracked, _ := add.GetTrackedFiles(r); containsStr(tracked, "b.txt") {
		t.Fatalf("mixed reset should unstage b.txt, got %v", tracked)
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "b.txt")); err != nil {
		t.Fatal("mixed reset must not delete the working file")
	}

	// Re-track b.txt at id2 so --hard has a tracked file to drop.
	if err := handler(t, "reset", r, []string{"--mixed", id2[:12]}); err != nil {
		t.Fatal(err)
	}

	// --hard resets the working tree too, removing tracked b.txt.
	if err := handler(t, "reset", r, []string{"--hard", id1[:12]}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("hard reset should delete b.txt, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "a.txt")); err != nil {
		t.Fatal("hard reset must keep a.txt")
	}
	if head, _ := r.HEAD(); head != id1 {
		t.Fatalf("hard reset should leave HEAD at %s, got %s", id1[:12], head[:12])
	}
}

func TestRevertUndoesLastCommit(t *testing.T) {
	r := setupRepo(t)

	addCommit(t, r, "a.txt", []byte("one\n"), "base")
	addCommit(t, r, "b.txt", []byte("bee\n"), "add b")
	id2, _ := r.HEAD()

	if err := handler(t, "revert", r, []string{"HEAD"}); err != nil {
		t.Fatal(err)
	}

	head, _ := r.HEAD()
	if head == id2 {
		t.Fatal("revert should add a new commit, not stay on HEAD")
	}
	lines, _ := log.GetAll(r)
	if len(lines) != 3 {
		t.Fatalf("revert should leave 3 commits, got %d", len(lines))
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("revert should remove b.txt, stat err = %v", err)
	}
	if tracked, _ := add.GetTrackedFiles(r); containsStr(tracked, "b.txt") {
		t.Fatalf("revert should drop b.txt from tracking, got %v", tracked)
	}
	if content, err := os.ReadFile(filepath.Join(r.Root(), "a.txt")); err != nil || string(content) != "one\n" {
		t.Fatal("revert must leave a.txt untouched")
	}
}

func TestRevertOlderCommitKeepsLaterFiles(t *testing.T) {
	r := setupRepo(t)

	addCommit(t, r, "a.txt", []byte("one\n"), "base")
	addCommit(t, r, "b.txt", []byte("bee\n"), "add b")
	id2, _ := r.HEAD()
	addCommit(t, r, "c.txt", []byte("see\n"), "add c")

	if err := handler(t, "revert", r, []string{id2[:12]}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Root(), "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("reverting 'add b' should remove b.txt, stat err = %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(r.Root(), "c.txt")); err != nil || string(content) != "see\n" {
		t.Fatal("reverting an older commit must not disturb c.txt")
	}
}

func TestRevertConflictRefusesLaterEdits(t *testing.T) {
	r := setupRepo(t)

	addCommit(t, r, "a.txt", []byte("one\n"), "base")
	addCommit(t, r, "a.txt", []byte("two\n"), "set a=two")
	twoID, _ := r.HEAD()
	addCommit(t, r, "a.txt", []byte("three\n"), "set a=three")
	threeID, _ := r.HEAD()

	// a.txt was changed again after twoID, so reverting twoID would clobber
	// the later change; revert must refuse and leave history intact.
	err := handler(t, "revert", r, []string{twoID[:12]})
	if err == nil {
		t.Fatal("expected revert to report a conflict")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected conflict error, got %v", err)
	}
	if head, _ := r.HEAD(); head != threeID {
		t.Fatal("a failed revert must not move HEAD")
	}
}

func TestRevertRejectsDirtyTree(t *testing.T) {
	r := setupRepo(t)

	addCommit(t, r, "a.txt", []byte("one\n"), "base")
	if err := os.WriteFile(filepath.Join(r.Root(), "a.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handler(t, "revert", r, []string{"HEAD"}); err == nil {
		t.Fatal("expected revert to refuse a dirty working tree")
	}
}

func containsStr(s []string, want string) bool {
	for _, v := range s {
		if v == want {
			return true
		}
	}
	return false
}
