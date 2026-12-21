package branch

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
	"go-vcs/storage/store"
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

// commitFile stages path
// commitFile stages path (created under the working tree) and records a
// commit, returning the new commit id.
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

// branchRefPath is where a branch's tip file lives on disk.
func branchRefPath(r *repo.Repo, name string) string {
	return r.Path(filepath.Join(repo.BranchesDir, name))
}

// capture runs fn with os.Stdout redirected and returns everything it wrote.
// It fails the test if fn returns an error.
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

func TestCreatePointsAtCurrentCommit(t *testing.T) {
	r := setup(t)
	id := commitFile(t, r, "a.txt", "A\n", "first")
	if err := Create(r, "stable"); err != nil {
		t.Fatal(err)
	}
	tip, err := r.BranchTip("stable")
	if err != nil {
		t.Fatal(err)
	}
	if tip != id {
		t.Fatalf("branch tip = %q, want %q", tip, id)
	}
	names, err := r.BranchNames()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(names, " "), "stable") {
		t.Fatalf("stable should be listed among branches, got %v", names)
	}
}

func TestCreateWithoutCommitsFails(t *testing.T) {
	r := setup(t)
	if err := Create(r, "stable"); err == nil {
		t.Fatal("expected an error when no commit exists yet")
	}
}

func TestCreateDuplicateRejected(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Create(r, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := Create(r, "feature"); err == nil {
		t.Fatal("expected an error when the branch already exists")
	}
}

func TestCreateInvalidNameRejected(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	for _, bad := range []string{"bad name", "a/b", repo.DetachedBranch} {
		if err := Create(r, bad); err == nil {
			t.Fatalf("expected an error for invalid branch name %q", bad)
		}
	}
}

func TestListMarksCurrentBranch(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Create(r, "stable"); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return List(r) })
	if !strings.Contains(out, "* master") {
		t.Fatalf("current branch should be marked with '*':\n%s", out)
	}
	if !strings.Contains(out, "  stable") {
		t.Fatalf("non-current branch should be indented:\n%s", out)
	}
}

func TestListNoBranchesYet(t *testing.T) {
	r := setup(t)
	out := capture(t, func() error { return List(r) })
	if !strings.Contains(out, "No branches yet.") {
		t.Fatalf("expected the empty-list message, got:\n%s", out)
	}
}

func TestListDetachedHEAD(t *testing.T) {
	r := setup(t)
	id := commitFile(t, r, "a.txt", "A\n", "first")
	// Put HEAD in detached state the way commit/checkout do: the branch
	// file holds the detached sentinel and HEAD points straight at a commit.
	if err := r.SetBranch(repo.DetachedBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(id); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() error { return List(r) })
	if !strings.Contains(out, "(detached HEAD)") {
		t.Fatalf("expected detached marker, got:\n%s", out)
	}
	if strings.Contains(out, "* master") {
		t.Fatalf("no branch is current when detached, master should not be marked:\n%s", out)
	}
}

func TestDeleteRemovesBranch(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Create(r, "tmp"); err != nil {
		t.Fatal(err)
	}
	if err := Delete(r, "tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(branchRefPath(r, "tmp")); !os.IsNotExist(err) {
		t.Fatal("branch file should be removed")
	}
	names, err := r.BranchNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == "tmp" {
			t.Fatalf("tmp should be gone, got %v", names)
		}
	}
}

func TestDeleteCurrentBranchRejected(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Delete(r, repo.DefaultBranch); err == nil {
		t.Fatal("expected an error when deleting the checked-out branch")
	}
}

func TestDeleteMissingBranchRejected(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Delete(r, "nope"); err == nil {
		t.Fatal("expected an error when deleting a non-existent branch")
	}
}

func TestDeleteInvalidNameRejected(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Delete(r, "bad name"); err == nil {
		t.Fatal("expected an error for an invalid branch name")
	}
}

// TestDeleteDoesNotPruneCommits verifies Delete's documented contract: it
// removes only the branch ref file, never the commit objects. The commit made
// on the now-deleted branch stays recoverable in the store.
func TestDeleteDoesNotPruneCommits(t *testing.T) {
	r := setup(t)
	firstID := commitFile(t, r, "a.txt", "A\n", "first")
	if err := Create(r, "feature"); err != nil {
		t.Fatal(err)
	}
	// Switch to feature and make a commit only it reaches.
	if err := r.SetBranch("feature"); err != nil {
		t.Fatal(err)
	}
	tipID, err := r.BranchTip("feature")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(tipID); err != nil {
		t.Fatal(err)
	}
	featureID := commitFile(t, r, "b.txt", "B\n", "only on feature")
	// Switch back to master so feature is no longer checked out, then delete.
	if err := r.SetBranch(repo.DefaultBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(firstID); err != nil {
		t.Fatal(err)
	}
	if err := Delete(r, "feature"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(branchRefPath(r, "feature")); !os.IsNotExist(err) {
		t.Fatal("branch ref file should be removed")
	}
	h, err := object.ParseHash(featureID)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Exists(r, h) {
		t.Fatalf("commit object %s should survive branch deletion", featureID)
	}
}
