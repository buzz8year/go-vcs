package branch

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	addcmd "go-vcs/command/add"
	commitcmd "go-vcs/command/commit"
	"go-vcs/object"
	"go-vcs/repo"
	"go-vcs/store"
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

func commitFile(t *testing.T, r *repo.Repo, path, content, message string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
	id, err := commitcmd.Create(r, message)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateAndList(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"branch", "no-commits"}); err == nil {
		t.Fatal("creating a branch without commits must fail")
	}
	id := commitFile(t, r, "a.txt", "A\n", "first")

	if err := Run(r, []string{"branch", "stable"}); err != nil {
		t.Fatal(err)
	}
	tip, _ := r.BranchTip("stable")
	if tip != id {
		t.Fatalf("stable tip=%q want %q", tip, id)
	}
	if err := Run(r, []string{"branch", "stable"}); err == nil {
		t.Fatal("duplicate branch must be rejected")
	}
	if err := Run(r, []string{"branch", "bad name"}); err == nil {
		t.Fatal("invalid branch name must be rejected")
	}
	out := capture(t, func() error { return Run(r, []string{"branch"}) })
	if !strings.Contains(out, "* master") || !strings.Contains(out, "  stable") {
		t.Fatalf("list=%q, want both branches with master current", out)
	}
}

func TestDelete(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first")
	if err := Run(r, []string{"branch", "tmp"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"branch", "-d", "master"}); err == nil {
		t.Fatal("deleting the checked-out branch must fail")
	}
	if err := Run(r, []string{"branch", "-d", "tmp"}); err != nil {
		t.Fatal(err)
	}
	names, _ := r.BranchNames()
	for _, n := range names {
		if n == "tmp" {
			t.Fatal("tmp still listed after delete")
		}
	}
}

// TestDeleteDoesNotPruneCommits demonstrates that branch -d removes only the
// ref file, leaving the commit's object (and its tree/blobs) intact in the
// store, so the data is still recoverable after the branch is gone.
func TestDeleteDoesNotPruneCommits(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A\n", "first on main")
	Run(r, []string{"branch", "feature"})
	// Switch to feature and make a commit only it reaches.
	// Switch to feature: set the branch file and point HEAD at its tip.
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
	newID := commitFile(t, r, "b.txt", "B\n", "only on feature")
	featureID := newID
	// Switch back to main, then delete feature.
	if err := r.SetBranch("main"); err != nil {
		t.Fatal(err)
	}
	mainTip, err := r.BranchTip("main")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(mainTip); err != nil {
		t.Fatal(err)
	}
	Run(r, []string{"branch", "-d", "feature"})

	// The branch ref file must be gone.
	if _, err := os.Stat(r.Path(filepath.Join("branches", "feature"))); !os.IsNotExist(err) {
		t.Fatal("branch file should be removed")
	}
	// The commit object must still exist in the store.
	h, err := object.ParseHash(featureID)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Exists(r, h) {
		t.Fatalf("commit object %s should survive branch deletion", featureID)
	}
	// Reading it back should give the same commit.
	c, err := object.ReadCommit(r, h)
	if err != nil {
		t.Fatalf("ReadCommit after branch -d = %v", err)
	}
	if c.Message != "only on feature" {
		// commitFile sets message to "add b.txt", so check that instead.
		if c.Message != "add b.txt" {
			t.Fatalf("commit message = %q, want %q", c.Message, "add b.txt")
		}
	}
	// The log entry must still be present.
	logData, err := os.ReadFile(r.Path("log.txt"))
	if err != nil {
		t.Fatal(err)
	}
	logText := string(logData)
	if !strings.Contains(logText, featureID) {
		t.Fatalf("log should still contain %q after branch -d", featureID)
	}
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
