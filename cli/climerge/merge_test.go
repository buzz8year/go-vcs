package climerge

import (
	"os"
	"testing"

	"go-vcs/cli/clicheckout"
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

func writeStage(t *testing.T, r *repo.Repo, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
}

func switchBranch(t *testing.T, r *repo.Repo, name string) {
	t.Helper()
	if err := clicheckout.Run(r, []string{"checkout", name}); err != nil {
		t.Fatalf("checkout %s: %v", name, err)
	}
}

func headID(t *testing.T, r *repo.Repo) string {
	t.Helper()
	id := commit.BaseCommitID(r)
	if id == "" {
		t.Fatal("HEAD points at no commit")
	}
	return id
}

// The merge engine itself is tested in go-vcs/core/merge; these cover the
// command-line checks the "merge" command performs before delegating.

func TestMergeRejectsUnknownAndDirty(t *testing.T) {
	// TestMergeRejectsUnknownAndDirty checks that an unknown branch and an
	// unstaged working-tree change are both refused before merging.
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	baseID, _ := commit.Create(r, "A")
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "b.txt", "B\n")
	featureID, _ := commit.Create(r, "B")
	r.SetBranchTip("feature", featureID)
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")

	if err := Run(r, []string{"merge", "does-not-exist"}); err == nil {
		t.Errorf("merge with unknown branch should fail")
	}
	// dirty working tree (unstaged changes) must be refused
	if err := os.WriteFile("a.txt", []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"merge", "feature"}); err == nil {
		t.Errorf("merge with unstaged changes must fail")
	}
	if headID(t, r) != baseID {
		t.Errorf("failed merge must not move HEAD")
	}
}
