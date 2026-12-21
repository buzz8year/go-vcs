package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/checkout"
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

// switchBranch makes the named branch current, syncing the working tree and
// index to its tip via core/checkout — the precondition a three-way merge
// needs (a clean tree at the ours-side commit).
func switchBranch(t *testing.T, r *repo.Repo, name string) {
	t.Helper()
	tip, err := r.BranchTip(name)
	if err != nil {
		t.Fatalf("branch tip %s: %v", name, err)
	}
	if err := checkout.SwitchTo(r, name, tip); err != nil {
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

// mergedFileContent reads the bytes committed for path at commit id, so a test
// can inspect what a merge actually wrote into the tree.
func mergedFileContent(t *testing.T, r *repo.Repo, id, path string) string {
	t.Helper()
	content, found, err := commit.FileContent(r, id, path)
	if err != nil {
		t.Fatalf("read %s at commit %s: %v", path, id[:12], err)
	}
	if !found {
		t.Fatalf("path %s not in commit %s", path, id[:12])
	}
	return string(content)
}

// TestMergeLineLevelDifferentLines checks that a merge keeps both sides when
// two branches edit different lines of the same file.
func TestMergeLineLevelDifferentLines(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "f.txt", "one\ntwo\nthree\n")
	baseID, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	// feature edits the third line
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "f.txt", "one\ntwo\nTHREE\n")
	featureID, err := commit.Create(r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	// master edits the first line
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "f.txt", "ONE\ntwo\nthree\n")
	masterID, err := commit.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}

	if err := ThreeWay(r, MergeBase(r, masterID, featureID), masterID, featureID, "feature", true); err != nil {
		t.Fatalf("merge: %v", err)
	}
	head := headID(t, r)
	if head == masterID || head == featureID {
		t.Fatalf("merge created no commit: head=%s", head)
	}
	info, err := commit.Info(r, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Parents) != 2 || info.Parents[0] != masterID || info.Parents[1] != featureID {
		t.Errorf("parents=%v, want [%s %s]", info.Parents, masterID[:12], featureID[:12])
	}
	if !strings.Contains(info.Message, "Merge feature") {
		t.Errorf("message=%q", info.Message)
	}
	// Both edits survive line-level merging, with no conflict markers.
	content := mergedFileContent(t, r, head, "f.txt")
	if strings.Contains(content, "<<<<<<<") {
		t.Fatalf("different-line edits must merge cleanly, got:\n%s", content)
	}
	if !strings.Contains(content, "ONE\ntwo\nTHREE\n") {
		t.Errorf("merged file=%q, want both branch edits", content)
	}
}

// TestMergeDetectsConflicts checks that a merge of the same line edited
// differently on each branch stops with conflict markers.
func TestMergeDetectsConflicts(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "f.txt", "shared\n")
	baseID, err := commit.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "f.txt", "shared\nfeature\n") // adds a different line
	featureID, err := commit.Create(r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "f.txt", "shared\nmaster\n") // adds a different line
	masterID, err := commit.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}

	if err := ThreeWay(r, MergeBase(r, masterID, featureID), masterID, featureID, "feature", true); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(r.Root(), "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(content)
	if !strings.Contains(s, "<<<<<<<") || !strings.Contains(s, "=======") || !strings.Contains(s, ">>>>>>>") {
		t.Errorf("conflicted file should carry markers, got:\n%s", s)
	}
	if strings.Contains(s, "<<<<<<< HEAD") {
		t.Errorf("markers should name the real branch, not HEAD")
	}
	// A conflicted merge must not move HEAD or stage anything.
	if headID(t, r) != masterID {
		t.Errorf("conflicted merge must not move HEAD")
	}
	if _, err := os.Stat(filepath.Join(r.Root(), ".git-go/vcs/index")); !os.IsNotExist(err) {
		t.Errorf("conflicted merge must not touch the index")
	}
}

// TestMergeThreeWay checks that a three-way merge combines changes from two
// branches into a new commit on the current branch.
func TestMergeThreeWay(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	writeStage(t, r, "b.txt", "B\n")
	writeStage(t, r, "c.txt", "C\n")
	baseID, _ := commit.Create(r, "base")
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "b.txt", "C2\n")
	featureID, err := commit.Create(r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "c.txt", "origC\n")
	masterID, err := commit.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}

	if err := ThreeWay(r, MergeBase(r, masterID, featureID), masterID, featureID, "feature", true); err != nil {
		t.Fatalf("merge: %v", err)
	}
	head := headID(t, r)
	if head == masterID || head == featureID {
		t.Fatalf("merge created no commit: head=%s", head)
	}
	if mergedFileContent(t, r, head, "b.txt") != "C2\n" {
		t.Errorf("b.txt=%q, want feature's C2", mergedFileContent(t, r, head, "b.txt"))
	}
	if mergedFileContent(t, r, head, "c.txt") != "origC\n" {
		t.Errorf("c.txt=%q, want master's origC", mergedFileContent(t, r, head, "c.txt"))
	}
	if mergedFileContent(t, r, head, "a.txt") != "A\n" {
		t.Errorf("a.txt=%q, want unchanged A", mergedFileContent(t, r, head, "a.txt"))
	}
}

// TestMergeNoCommonAncestor checks that merging an unrelated branch (no common
// ancestor) does not crash: the file both branches have conflicts, and a
// conflicted merge leaves HEAD and the index untouched.
func TestMergeNoCommonAncestor(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	rootID, err := commit.Create(r, "root")
	if err != nil {
		t.Fatal(err)
	}
	// master history: root -> masterID (a.txt=C).
	writeStage(t, r, "a.txt", "C\n")
	masterID, err := commit.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("master", masterID)
	// feature history: an INDEPENDENT root commit (no parent, so it shares no
	// ancestor with master). CreateWithParents repoints the current branch at
	// the new commit, so restore master's tip right after.
	writeStage(t, r, "a.txt", "F\n")
	featureID, err := commit.CreateWithParents(r, "feature-root", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("feature", featureID)
	r.SetBranchTip("master", masterID)
	_ = rootID
	// Return to master cleanly without a checkout: point HEAD at masterID and
	// restage its tree so the working tree and index match HEAD (the feature
	// commit left a.txt=F staged, which a checkout would refuse to discard).
	r.SetHEAD(masterID)
	writeStage(t, r, "a.txt", "C\n")

	// No common ancestor: MergeBase is empty.
	if base := MergeBase(r, masterID, featureID); base != "" {
		t.Fatalf("MergeBase=%q, want empty for unrelated histories", base)
	}

	// Merging feature into master must NOT crash: a.txt is an add/add
	// conflict (both sides added it with different content, no base).
	if err := ThreeWay(r, MergeBase(r, masterID, featureID), masterID, featureID, "feature", true); err != nil {
		t.Fatalf("merge: %v", err)
	}
	b, err := os.ReadFile("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "<<<<<<<") || !strings.Contains(s, "=======") || !strings.Contains(s, ">>>>>>>") {
		t.Errorf("unrelated add/add should conflict, got:\n%s", s)
	}
	// A conflicted merge must not move HEAD.
	if headID(t, r) != masterID {
		t.Errorf("conflicted merge must not move HEAD")
	}
}

// TestMergeUpToDateAndFastForward checks that when the current branch has not
// advanced past the merge base the merge fast-forwards (moves the branch to
// the other side's commit) instead of creating a merge commit.
func TestMergeUpToDateAndFastForward(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	root, _ := commit.Create(r, "root")
	r.SetBranchTip("feature", root)
	switchBranch(t, r, "feature")
	writeStage(t, r, "a.txt", "F\n")
	featureID, _ := commit.Create(r, "feature")
	r.SetBranchTip("master", root)
	switchBranch(t, r, "master")

	if err := ThreeWay(r, MergeBase(r, root, featureID), root, featureID, "feature", true); err != nil {
		t.Fatal(err)
	}
	masterAfter := headID(t, r)
	if masterAfter != featureID {
		t.Errorf("fast-forward should move master to feature tip: got %s want %s", masterAfter, featureID)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "F\n" {
		t.Errorf("after fast-forward, a.txt = %q, want F", string(b))
	}
	// Merging again is now a no-op (already up to date).
	if err := ThreeWay(r, MergeBase(r, masterAfter, featureID), masterAfter, featureID, "feature", true); err != nil {
		t.Errorf("merging an already-merged branch should succeed: %v", err)
	}
	if headID(t, r) != masterAfter {
		t.Errorf("up-to-date merge must not change HEAD")
	}
}
