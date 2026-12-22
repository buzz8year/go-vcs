package reflog

import (
	"io"
	"os"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/branch"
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

// commitFile stages one new file and commits it, returning the commit id. It
// moves HEAD and the current branch, so each call leaves a reflog entry.
func commitFile(t *testing.T, r *repo.Repo, name, content string) string {
	t.Helper()
	blob, err := object.Write(r, object.TypeBlob, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := add.Save(r, []add.Entry{{Path: name, Hash: blob.String()}}); err != nil {
		t.Fatalf("save index %s: %v", name, err)
	}
	id, err := commit.Create(r, "add "+name)
	if err != nil {
		t.Fatalf("commit %q: %v", name, err)
	}
	return id
}

// switchTo moves HEAD and the branch/current-branch markers to branch `name` at
// commit `at`, the way core/gc's test helper does: a low-level ref move (which
// records the reflog) rather than a full working-tree checkout.
func switchTo(t *testing.T, r *repo.Repo, name, at string) {
	t.Helper()
	if err := r.SetBranchTip(name, at); err != nil {
		t.Fatalf("set branch %s: %v", name, err)
	}
	if err := r.SetHEAD(at); err != nil {
		t.Fatalf("set HEAD: %v", err)
	}
	if err := r.SetBranch(name); err != nil {
		t.Fatalf("set current branch: %v", err)
	}
}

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

// TestHeadReflogRecordsMoves checks that commits add HEAD reflog entries shown
// newest-first with ref@{n} numbering.
func TestHeadReflogRecordsMoves(t *testing.T) {
	r := setup(t)
	a := commitFile(t, r, "a.txt", "A")
	b := commitFile(t, r, "b.txt", "B")

	entries, err := List(r, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 2 {
		t.Fatalf("expected at least 2 HEAD entries, got %d", len(entries))
	}
	// Newest first: position 0 should be the a->b move.
	if entries[0].NewID != b {
		t.Errorf("newest HEAD entry should name %s, got %s", b[:12], entries[0].NewID[:12])
	}
	if entries[0].OldID != a {
		t.Errorf("newest HEAD entry old id should be %s, got %s", a[:12], entries[0].OldID[:12])
	}

	got := capture(t, func() error { return Show(r, "") })
	if !strings.Contains(got, "HEAD@{0}") {
		t.Errorf("expected HEAD@{0} label in output, got:\n%s", got)
	}
	if !strings.Contains(got, b[:8]) {
		t.Errorf("expected newest commit id in output, got:\n%s", got)
	}
}

// TestDeletedBranchReflogKeepsDroppedTip is the recovery guarantee: after a
// branch is deleted, its reflog survives and still names the dropped commit, so
// Resolve hands the caller an id to check out, and the commit object is present
// until gc's grace period passes.
func TestDeletedBranchReflogKeepsDroppedTip(t *testing.T) {
	r := setup(t)
	base := commitFile(t, r, "a.txt", "A")
	switchTo(t, r, "topic", base)
	doomed := commitFile(t, r, "b.txt", "B") // topic -> doomed
	switchTo(t, r, repo.DefaultBranch, base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatal(err)
	}

	// The branch log still exists; its newest entry is the deletion (new = zero),
	// so Resolve(topic, 0) hands back the dropped commit id.
	id, err := Resolve(r, "branches/topic", 0)
	if err != nil {
		t.Fatal(err)
	}
	if id != doomed {
		t.Errorf("reflog should resolve the deleted branch to its dropped tip %s, got %s", doomed[:12], id[:12])
	}
	h, err := object.ParseHash(doomed)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Exists(r, h) {
		t.Errorf("dropped commit should still exist before gc runs")
	}
}

// TestResolveOutOfRange checks the reflog rejects an index past the end rather
// than returning a bogus id.
func TestResolveOutOfRange(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A")
	if _, err := Resolve(r, "HEAD", 999); err == nil {
		t.Errorf("expected an error for an out-of-range reflog index")
	}
}

// TestEmptyReflog prints a note rather than nothing, so the command is never
// silently blank.
func TestEmptyReflog(t *testing.T) {
	r := setup(t)
	got := capture(t, func() error { return Show(r, "branches/never") })
	if !strings.Contains(got, "no reflog entries") {
		t.Errorf("expected empty-reflog note, got:\n%s", got)
	}
}

// TestRewriteReflogDropsEntriesAndRemovesEmpty exercises the rewrite primitive
// gc uses to prune dangling reflog entries: a rewrite keeps only the given
// entries, and rewriting to an empty set removes the log file so a ref whose every
// entry was collected leaves nothing behind. Reading the removed log is an empty
// result, not an error.
func TestRewriteReflogDropsEntriesAndRemovesEmpty(t *testing.T) {
	r := setup(t)
	base := commitFile(t, r, "a.txt", "A")
	switchTo(t, r, "topic", base)
	commitFile(t, r, "b.txt", "B") // topic -> a second commit
	switchTo(t, r, repo.DefaultBranch, base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatal(err)
	}

	ref := "branches/topic"
	before, err := r.ReadReflog(ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) < 2 {
		t.Fatalf("expected at least two entries, got %d", len(before))
	}

	if err := r.RewriteReflog(ref, before[:1]); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	after, err := r.ReadReflog(ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 {
		t.Fatalf("expected 1 entry after rewrite, got %d", len(after))
	}
	if after[0].OldID != before[0].OldID || after[0].NewID != before[0].NewID {
		t.Errorf("the kept entry changed: want %s->%s, got %s->%s",
			before[0].OldID[:12], before[0].NewID[:12], after[0].OldID[:12], after[0].NewID[:12])
	}

	if err := r.RewriteReflog(ref, nil); err != nil {
		t.Fatalf("empty rewrite: %v", err)
	}
	refs, err := r.ListReflogRefs()
	if err != nil {
		t.Fatal(err)
	}
	for _, rr := range refs {
		if rr == ref {
			t.Errorf("expected %s log file removed after empty rewrite", ref)
		}
	}
	if entries, err := r.ReadReflog(ref); err != nil || len(entries) != 0 {
		t.Errorf("expected empty read after removal, got %d entries (err %v)", len(entries), err)
	}
}
