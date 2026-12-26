package clirevert

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/core/revert"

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

// capture runs fn with stdout redirected and returns what it printed.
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

// commitTree writes every path in files to the worktree, replaces the staged
// index with exactly those files, and commits on top of HEAD. Replacing the
// whole index (rather than appending) makes each commit's tree deterministic,
// and leaves the working tree clean — which revert requires.
func commitTree(t *testing.T, r *repo.Repo, files map[string]string) string {
	t.Helper()
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var entries []add.Entry
	for _, p := range paths {
		if err := os.WriteFile(filepath.Join(".", p), []byte(files[p]), 0o644); err != nil {
			t.Fatal(err)
		}
		h, err := object.Write(r, object.TypeBlob, []byte(files[p]))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, add.Entry{Path: p, Hash: h.String()})
	}
	if err := add.Save(r, entries); err != nil {
		t.Fatal(err)
	}
	id, err := commit.Create(r, "commit")
	if err != nil {
		t.Fatalf("commit.Create: %v", err)
	}
	return id
}

func headID(t *testing.T, r *repo.Repo) string {
	t.Helper()
	id, err := r.HEAD()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Input validation happens before any tree/state checks, so these reject bad
// invocations even on an empty repo.
func TestRunInputValidation(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"no commit", []string{"revert"}},
		{"multiple commits", []string{"revert", "a", "b"}},
		{"flag", []string{"revert", "--soft", "abc"}},
		{"unknown id", []string{"revert", "ffffffffffffffffffffffffffffffffffffffff"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := setup(t)
			if err := Run(r, c.args); err == nil {
				t.Errorf("Run(%v): expected error, got nil", c.args)
			}
		})
	}
}

// Reverting a commit that ADDED a file must drop it from both the new commit's
// tree and the working tree, and record the reverted commit as the parent.
func TestRunRevertRemovesAddedFile(t *testing.T) {
	r := setup(t)
	commitTree(t, r, map[string]string{"a.txt": "one"})
	id2 := commitTree(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})

	out := capture(t, func() error { return Run(r, []string{"revert", id2}) })
	if !strings.Contains(out, "reverted") {
		t.Fatalf("output = %q, want 'reverted'", out)
	}

	head := headID(t, r)
	if head == id2 {
		t.Fatal("HEAD did not move to the revert commit")
	}
	tree, err := revert.LoadTree(r, head)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tree["b.txt"]; ok {
		t.Error("revert commit still contains b.txt, want it removed")
	}
	if string(tree["a.txt"]) != "one" {
		t.Errorf("revert commit a.txt = %q, want one", tree["a.txt"])
	}
	if _, err := os.Stat("b.txt"); err == nil {
		t.Error("b.txt should have been removed from the working tree")
	}
	hash, err := object.ParseHash(head)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := object.ReadCommit(r, hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Parents) != 1 || rec.Parents[0].String() != id2 {
		t.Errorf("revert parents = %v, want exactly [%s]", rec.Parents, id2[:7])
	}
}

// Reverting a commit that MODIFIED a file must restore the previous content in
// both the new commit and the working tree.
func TestRunRevertRestoresModification(t *testing.T) {
	r := setup(t)
	commitTree(t, r, map[string]string{"a.txt": "one"})
	id2 := commitTree(t, r, map[string]string{"a.txt": "two"})

	capture(t, func() error { return Run(r, []string{"revert", id2}) })

	head := headID(t, r)
	tree, err := revert.LoadTree(r, head)
	if err != nil {
		t.Fatal(err)
	}
	if string(tree["a.txt"]) != "one" {
		t.Errorf("revert commit a.txt = %q, want one (restored)", tree["a.txt"])
	}
	if data, err := os.ReadFile("a.txt"); err != nil || string(data) != "one" {
		t.Errorf("working tree a.txt = %q (err %v), want one", data, err)
	}
}

// Reverting a merge commit without -m must be refused with a clear message
// pointing at the parent-selection flag.
func TestRunRefusesMergeWithoutM(t *testing.T) {
	r := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"b.txt": "two"})
	id2 := headID(t, r)

	// Build a merge commit whose tree matches the current clean index but that
	// records two parents, so the revert command must refuse it.
	mergeID, err := commit.CreateWithParents(r, "merge", []string{id1, id2})
	if err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}
	if err := Run(r, []string{"revert", mergeID}); err == nil {
		t.Fatal("reverting a merge commit without -m: expected error, got nil")
	} else if !strings.Contains(err.Error(), "merge commit") || !strings.Contains(err.Error(), "-m") {
		t.Errorf("error = %q, want mention of merge commit and -m", err.Error())
	}
}

// Reverting a commit that changed nothing (its tree equals its parent's) is a
// no-op and must be reported as "nothing to revert" rather than making an
// empty commit. commit.Create refuses no-op commits, so build one explicitly.
func TestRunNothingToRevert(t *testing.T) {
	r := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	// An empty commit: same tree as its parent, but a distinct id.
	noopID, err := commit.CreateWithParents(r, "noop", []string{id1})
	if err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}
	if noopID == id1 {
		t.Fatal("expected a distinct no-op commit id")
	}

	before := headID(t, r)
	if err := Run(r, []string{"revert", noopID}); err == nil {
		t.Fatal("nothing-to-revert: expected error, got nil")
	} else if !strings.Contains(err.Error(), "nothing to revert") {
		t.Errorf("error = %q, want 'nothing to revert'", err.Error())
	}
	if after := headID(t, r); after != before {
		t.Errorf("HEAD moved (%s -> %s) on a no-op revert", before[:7], after[:7])
	}
}

// commitTreeAt stages a tree (without committing) so a merge commit can be
// built with a chosen tree via commit.CreateWithParents.
func commitTreeAt(t *testing.T, r *repo.Repo, files map[string]string) {
	t.Helper()
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var entries []add.Entry
	for _, p := range paths {
		if err := os.WriteFile(filepath.Join(".", p), []byte(files[p]), 0o644); err != nil {
			t.Fatal(err)
		}
		h, err := object.Write(r, object.TypeBlob, []byte(files[p]))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, add.Entry{Path: p, Hash: h.String()})
	}
	if err := add.Save(r, entries); err != nil {
		t.Fatal(err)
	}
}

// A merge commit reverted with -m <n> must compute the inverse diff against the
// n-th parent's tree (git's "mainline" semantics).
func TestRunRevertMergeWithM(t *testing.T) {
	r := setup(t)
	// P1: tree {a.txt: "one"}
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	// P2: tree {b.txt: "two"}
	id2 := commitTree(t, r, map[string]string{"b.txt": "two"})
	// Merge commit M with tree {a.txt: "one", b.txt: "two"}, parents [id1, id2].
	commitTreeAt(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})
	mergeID, err := commit.CreateWithParents(r, "merge", []string{id1, id2})
	if err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}

	// Revert M with -m 1: before = P1's tree {a.txt: one}, after = M's tree
	// {a.txt: one, b.txt: two}. Inverse: b.txt was added → delete b.txt.
	// Result: {a.txt: one}.
	out := capture(t, func() error { return Run(r, []string{"revert", "-m", "1", mergeID}) })
	if !strings.Contains(out, "reverted") {
		t.Fatalf("output = %q, want 'reverted'", out)
	}
	head := headID(t, r)
	if head == mergeID {
		t.Fatal("HEAD did not move to the revert commit")
	}
	// Verify the result: a.txt=one, b.txt deleted.
	data, err := os.ReadFile(filepath.Join(".", "a.txt"))
	if err != nil {
		t.Fatalf("reading a.txt: %v", err)
	}
	if string(data) != "one" {
		t.Errorf("a.txt = %q, want 'one'", data)
	}
	if _, err := os.Stat(filepath.Join(".", "b.txt")); !os.IsNotExist(err) {
		t.Error("b.txt still exists, want it deleted")
	}
}

// -m with an out-of-range parent number must be rejected.
func TestRunRevertMergeInvalidParentNumber(t *testing.T) {
	r := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"b.txt": "two"})
	id2 := headID(t, r)
	mergeID, err := commit.CreateWithParents(r, "merge", []string{id1, id2})
	if err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}
	// -m 3 is out of range (the merge has only two parents).
	if err := Run(r, []string{"revert", "-m", "3", mergeID}); err == nil {
		t.Fatal("revert -m 3: expected error, got nil")
	} else if !strings.Contains(err.Error(), "parent") {
		t.Errorf("error = %q, want mention of parent", err.Error())
	}
}

// -m with a non-numeric argument must be rejected.
func TestRunRevertMergeNonNumeric(t *testing.T) {
	r := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"b.txt": "two"})
	id2 := headID(t, r)
	mergeID, err := commit.CreateWithParents(r, "merge", []string{id1, id2})
	if err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}
	// -m with a non-numeric argument.
	if err := Run(r, []string{"revert", "-m", "abc", mergeID}); err == nil {
		t.Fatal("revert -m abc: expected error, got nil")
	} else if !strings.Contains(err.Error(), "number") {
		t.Errorf("error = %q, want mention of number", err.Error())
	}
}

// -m with no argument must be rejected.
func TestRunRevertMergeMissingNumber(t *testing.T) {
	r := setup(t)
	id1 := commitTree(t, r, map[string]string{"a.txt": "one"})
	commitTree(t, r, map[string]string{"b.txt": "two"})
	id2 := headID(t, r)
	if _, err := commit.CreateWithParents(r, "merge", []string{id1, id2}); err != nil {
		t.Fatalf("CreateWithParents: %v", err)
	}
	// -m with no argument.
	if err := Run(r, []string{"revert", "-m"}); err == nil {
		t.Fatal("revert -m (no number): expected error, got nil")
	} else if !strings.Contains(err.Error(), "number") {
		t.Errorf("error = %q, want mention of number", err.Error())
	}
}
