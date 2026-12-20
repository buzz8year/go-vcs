package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	addcmd "go-vcs/command/add"
	checkoutcmd "go-vcs/command/checkout"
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

func writeStage(t *testing.T, r *repo.Repo, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := addcmd.AppendTrackedFile(r, path); err != nil {
		t.Fatal(err)
	}
}

// switchBranch checks out the named branch, restoring its tree into the working
// directory and index so the working tree is clean against HEAD before a merge.
func switchBranch(t *testing.T, r *repo.Repo, branch string) {
	t.Helper()
	if err := checkoutcmd.Run(r, []string{"checkout", branch}); err != nil {
		t.Fatal(err)
	}
}

// headID returns the commit HEAD currently points at.
func headID(t *testing.T, r *repo.Repo) string {
	t.Helper()
	id := commitcmd.BaseCommitID(r)
	if id == "" {
		t.Fatal("HEAD points at no commit")
	}
	return id
}

// mergedFileContent reads the bytes committed for path at commit id, so a test
// can inspect what a merge actually wrote into the tree.
func mergedFileContent(t *testing.T, r *repo.Repo, id, path string) string {
	t.Helper()
	content, found, err := commitcmd.FileContent(r, id, path)
	if err != nil {
		t.Fatalf("read %s at commit %s: %v", path, id[:12], err)
	}
	if !found {
		t.Fatalf("path %s not in commit %s", path, id[:12])
	}
	return string(content)
}

// TestMergeLineLevelDifferentLines is the regression for file-level merging:
// two branches editing DIFFERENT lines of the same file now merge cleanly —
// both changes are combined and no conflict markers are written.
func TestMergeLineLevelDifferentLines(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "f.txt", "one\ntwo\nthree\n")
	baseID, err := commitcmd.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	// feature edits the last line
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "f.txt", "one\ntwo\nTHREE\n")
	featureID, err := commitcmd.Create(r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	// master edits the first line
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "f.txt", "ONE\ntwo\nthree\n")
	masterID, err := commitcmd.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}

	if err := Run(r, []string{"merge", "feature"}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	head := headID(t, r)
	if head == masterID || head == featureID {
		t.Fatalf("expected a new merge commit, got %s", head)
	}
	info, err := commitcmd.Info(r, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Parents) != 2 || info.Parents[0] != masterID || info.Parents[1] != featureID {
		t.Errorf("merge commit should have parents [master, feature], got %v", info.Parents)
	}
	got := mergedFileContent(t, r, head, "f.txt")
	if strings.Contains(got, "<<<<<<<") || strings.Contains(got, "=======") || strings.Contains(got, ">>>>>>>") {
		t.Errorf("merged file unexpectedly contains conflict markers:\n%s", got)
	}
	if want := "ONE\ntwo\nTHREE\n"; got != want {
		t.Errorf("merged content = %q, want %q", got, want)
	}
}

// TestMergeDetectsConflicts keeps the same-line conflict path: both sides
// change the SAME line differently, so that region still conflicts and the file
// is left with markers naming the real branches.
func TestMergeDetectsConflicts(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	baseID, err := commitcmd.Create(r, "base")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "a.txt", "F\n")
	featureID, err := commitcmd.Create(r, "feature")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "a.txt", "C\n")
	masterID, err := commitcmd.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}
	_ = featureID

	if err := Run(r, []string{"merge", "feature"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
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

func TestMergeThreeWay(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	writeStage(t, r, "b.txt", "B\n")
	writeStage(t, r, "c.txt", "C\n")
	baseID, _ := commitcmd.Create(r, "base")
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "b.txt", "B2\n")
	featureID, _ := commitcmd.Create(r, "feature")
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	writeStage(t, r, "c.txt", "C2\n")
	masterID, _ := commitcmd.Create(r, "master")
	if err := Run(r, []string{"merge", "feature"}); err != nil {
		t.Fatal(err)
	}
	head := headID(t, r)
	if head == masterID || head == featureID {
		t.Errorf("expected a new merge commit, got %s", head)
	}
	if got := mergedFileContent(t, r, head, "a.txt"); got != "A\n" {
		t.Errorf("a.txt = %q, want unchanged A", got)
	}
	if got := mergedFileContent(t, r, head, "b.txt"); got != "B2\n" {
		t.Errorf("b.txt = %q, want feature's B2", got)
	}
	if got := mergedFileContent(t, r, head, "c.txt"); got != "C2\n" {
		t.Errorf("c.txt = %q, want master's C2", got)
	}
}

func TestMergeNoCommonAncestor(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	rootID, err := commitcmd.Create(r, "root")
	if err != nil {
		t.Fatal(err)
	}
	// master history: root -> masterID (a.txt=C).
	writeStage(t, r, "a.txt", "C\n")
	masterID, err := commitcmd.Create(r, "master")
	if err != nil {
		t.Fatal(err)
	}
	r.SetBranchTip("master", masterID)
	// feature history: an INDEPENDENT root commit (no parent, so it shares no
	// ancestor with master). CreateWithParents repoints the current branch at
	// the new commit, so restore master's tip right after.
	writeStage(t, r, "a.txt", "F\n")
	featureID, err := commitcmd.CreateWithParents(r, "feature-root", nil)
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

	if err := Run(r, []string{"merge", "feature"}); err != nil {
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
	if headID(t, r) != masterID {
		t.Errorf("conflicted merge must not move HEAD")
	}
}

func TestMergeUpToDateAndFastForward(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	root, _ := commitcmd.Create(r, "root")
	r.SetBranchTip("feature", root)
	switchBranch(t, r, "feature")
	writeStage(t, r, "a.txt", "F\n")
	featureID, _ := commitcmd.Create(r, "feature")
	r.SetBranchTip("master", root)
	switchBranch(t, r, "master")
	if err := Run(r, []string{"merge", "feature"}); err != nil {
		t.Fatal(err)
	}
	masterAfter := headID(t, r)
	if masterAfter != featureID {
		t.Errorf("fast-forward should move master to feature tip: got %s want %s", masterAfter, featureID)
	}
	if b, _ := os.ReadFile("a.txt"); string(b) != "F\n" {
		t.Errorf("after fast-forward, a.txt = %q, want F", string(b))
	}
	if err := Run(r, []string{"merge", "feature"}); err != nil {
		t.Errorf("merging an already-merged branch should succeed: %v", err)
	}
	if headID(t, r) != masterAfter {
		t.Errorf("up-to-date merge must not change HEAD")
	}
}

func TestMergeRejectsUnknownAndDirty(t *testing.T) {
	r := setup(t)
	writeStage(t, r, "a.txt", "A\n")
	baseID, _ := commitcmd.Create(r, "base")
	r.SetBranchTip("feature", baseID)
	switchBranch(t, r, "feature")
	writeStage(t, r, "a.txt", "F\n")
	featureID, _ := commitcmd.Create(r, "feature")
	r.SetBranchTip("master", baseID)
	switchBranch(t, r, "master")
	_ = featureID

	// unknown branch
	if err := Run(r, []string{"merge", "nope"}); err == nil {
		t.Error("unknown branch must fail")
	}

	// dirty working tree (unstaged changes) must be refused
	if err := os.WriteFile("a.txt", []byte("DIRTY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"merge", "feature"}); err == nil {
		t.Error("merge with unstaged changes must fail")
	}
	if headID(t, r) != baseID {
		t.Errorf("failed merge must not move HEAD: got %s want %s", headID(t, r), baseID)
	}
}
