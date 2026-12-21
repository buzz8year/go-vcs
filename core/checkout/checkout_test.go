package checkout

import (
	"os"
	"sort"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// These tests exercise checkout.SwitchTo and checkout.CommitExists directly:
// the working-tree/index rebuild, HEAD/branch recording, dirty refusal,
// untracked-file preservation, and commit existence. Target resolution and the
// -b branch-creation validation are CLI concerns and live in
// cli/clicheckout/checkout_test.go.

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
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stageAndCommit stages the named files (already written under the working
// tree) and records a commit, returning the new commit id.
func stageAndCommit(t *testing.T, r *repo.Repo, message string, paths ...string) string {
	t.Helper()
	for _, p := range paths {
		if err := add.AppendTrackedFile(r, p); err != nil {
			t.Fatal(err)
		}
	}
	id, err := commit.Create(r, message)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func indexPaths(t *testing.T, r *repo.Repo) []string {
	t.Helper()
	entries, err := add.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Path)
	}
	sort.Strings(out)
	return out
}

// dirtyFiles reports the staged paths whose working-tree content differs from
// the staged blob — the state SwitchTo refuses to discard.
func dirtyFiles(t *testing.T, r *repo.Repo) []string {
	t.Helper()
	entries, err := add.Load(r)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		data, err := os.ReadFile(e.Path)
		if err != nil {
			out = append(out, e.Path)
			continue
		}
		h, err := object.ParseHash(e.Hash)
		if err != nil {
			t.Fatal(err)
		}
		_, blob, err := object.Read(r, h)
		if err != nil {
			t.Fatal(err)
		}
		if string(blob) != string(data) {
			out = append(out, e.Path)
		}
	}
	return out
}

func TestSwitchToRebuildsTreeAndIndex(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "first", "a.txt")
	write(t, "b.txt", "X")
	stageAndCommit(t, r, "second", "b.txt") // master now has a.txt and b.txt

	// "feature" points back at the first commit, which has only a.txt.
	if err := r.SetBranchTip("feature", firstID); err != nil {
		t.Fatal(err)
	}
	if err := SwitchTo(r, "feature", firstID); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat("b.txt"); !os.IsNotExist(err) {
		t.Fatal("b.txt should be removed when the target tree does not have it")
	}
	if a, _ := os.ReadFile("a.txt"); string(a) != "A" {
		t.Fatalf("a.txt should be restored to A, got %q", a)
	}
	if got := strings.Join(indexPaths(t, r), " "); got != "a.txt" {
		t.Fatalf("index should hold a.txt only, got %q", got)
	}
	if d := dirtyFiles(t, r); len(d) != 0 {
		t.Fatalf("after checkout the working tree should match the index; dirty: %v", d)
	}
	if branch, _ := r.Branch(); branch != "feature" {
		t.Fatalf("branch=%q, want feature", branch)
	}
	if head, _ := r.HEAD(); head != firstID {
		t.Fatalf("HEAD=%q want %q", head, firstID)
	}
}

func TestSwitchBackToAncestor(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "first", "a.txt")
	write(t, "b.txt", "X")
	stageAndCommit(t, r, "second", "b.txt")
	write(t, "a.txt", "Z")
	write(t, "c.txt", "Y")
	stageAndCommit(t, r, "third", "a.txt", "c.txt")

	if err := SwitchTo(r, repo.DefaultBranch, firstID); err != nil {
		t.Fatal(err)
	}
	if a, _ := os.ReadFile("a.txt"); string(a) != "A" {
		t.Fatalf("a.txt should be restored to A, got %q", a)
	}
	if _, err := os.Stat("b.txt"); !os.IsNotExist(err) {
		t.Fatal("b.txt should be removed")
	}
	if _, err := os.Stat("c.txt"); !os.IsNotExist(err) {
		t.Fatal("c.txt should be removed")
	}
	if got := strings.Join(indexPaths(t, r), " "); got != "a.txt" {
		t.Fatalf("index should hold a.txt only, got %q", got)
	}
	if d := dirtyFiles(t, r); len(d) != 0 {
		t.Fatalf("after checkout nothing should be dirty; dirty: %v", d)
	}
	if branch, _ := r.Branch(); branch != repo.DefaultBranch {
		t.Fatalf("branch=%q, want master", branch)
	}
}

func TestSwitchToCommitDetachesHEAD(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "first", "a.txt")
	write(t, "b.txt", "X")
	stageAndCommit(t, r, "second", "b.txt")

	if err := SwitchTo(r, repo.DetachedBranch, firstID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("b.txt"); !os.IsNotExist(err) {
		t.Fatal("b.txt should be removed for the target commit")
	}
	head, err := r.HEAD()
	if err != nil {
		t.Fatal(err)
	}
	if head != firstID {
		t.Fatalf("HEAD=%q want %q", head, firstID)
	}
	if branch, _ := r.Branch(); branch != repo.DetachedBranch {
		t.Fatalf("branch=%q, want detached", branch)
	}
}

func TestSwitchToRefusesDirtyTree(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stageAndCommit(t, r, "first", "a.txt")
	write(t, "b.txt", "X")
	secondID := stageAndCommit(t, r, "second", "b.txt")
	if err := r.SetBranchTip("feature", secondID); err != nil {
		t.Fatal(err)
	}

	// Make a tracked file dirty (working tree differs from the staged blob).
	write(t, "a.txt", "C")
	err := SwitchTo(r, "feature", secondID)
	if err == nil {
		t.Fatal("expected checkout to refuse to discard a dirty file")
	}
	if !strings.Contains(err.Error(), "local changes would be lost") {
		t.Fatalf("error should mention the dirty-tree refusal, got %v", err)
	}
	if a, _ := os.ReadFile("a.txt"); string(a) != "C" {
		t.Fatalf("a.txt should be left untouched, got %q", a)
	}
}

func TestSwitchToPreservesUntracked(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	firstID := stageAndCommit(t, r, "first", "a.txt")
	write(t, "b.txt", "X")
	stageAndCommit(t, r, "second", "b.txt")

	// An untracked file that is not part of any commit.
	write(t, "untracked.txt", "keep me")

	// Switch back to the first commit, which has neither b.txt nor untracked.txt.
	if err := SwitchTo(r, repo.DefaultBranch, firstID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("b.txt"); !os.IsNotExist(err) {
		t.Fatal("b.txt (tracked, absent from target) should be removed")
	}
	got, err := os.ReadFile("untracked.txt")
	if err != nil {
		t.Fatalf("untracked.txt should survive checkout: %v", err)
	}
	if string(got) != "keep me" {
		t.Fatalf("untracked.txt content should be untouched, got %q", got)
	}
}

func TestCommitExists(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	id := stageAndCommit(t, r, "first", "a.txt")

	if !CommitExists(r, id) {
		t.Fatal("CommitExists should be true for a stored commit")
	}
	if CommitExists(r, "0000000000000000000000000000000000000000") {
		t.Fatal("CommitExists should be false for an absent commit")
	}
}
