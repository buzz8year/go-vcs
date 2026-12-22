package cligc

import (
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

// commitFile stages and commits one file, returning the commit id (the current
// branch and HEAD advance to it, as a real commit does).
func commitFile(t *testing.T, r *repo.Repo, name, content string) string {
	t.Helper()
	blob, err := object.Write(r, object.TypeBlob, []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	if err := add.Save(r, []add.Entry{{Path: name, Hash: blob.String()}}); err != nil {
		t.Fatal(err)
	}
	id, err := commit.Create(r, "add "+name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestRunOnEmptyRepo covers the trivial "nothing to collect" path.
func TestRunOnEmptyRepo(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"gc"}); err != nil {
		t.Fatal(err)
	}
}

// TestRunAfterCommit exercises the reachable-only path: a normal gc on a repo
// with live history removes nothing and must not error.
func TestRunAfterCommit(t *testing.T) {
	r := setup(t)
	commitFile(t, r, "a.txt", "A")
	if err := Run(r, []string{"gc"}); err != nil {
		t.Fatal(err)
	}
}

// TestRunReclaimsDeletedBranch is the end-to-end headline: gc frees the commits a
// deleted branch left behind.
func TestRunReclaimsDeletedBranch(t *testing.T) {
	r := setup(t)
	base := commitFile(t, r, "a.txt", "A")

	if err := r.SetBranchTip("topic", base); err != nil {
		t.Fatal(err)
	}
	if err := r.SetBranch("topic"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	doomed := commitFile(t, r, "b.txt", "B")

	if err := r.SetBranch(repo.DefaultBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatal(err)
	}

	// --grace 0 reclaims immediately, ignoring the reflog — the post-grace-period
	// behaviour. The default gc keeps the doomed commit instead (see
	// TestRunKeepsRecentDropWithinGrace), so this test forces the collection.
	if err := Run(r, []string{"gc", "--grace", "0"}); err != nil {
		t.Fatal(err)
	}
	h, err := object.ParseHash(doomed)
	if err != nil {
		t.Fatal(err)
	}
	if store.Exists(r, h) {
		t.Errorf("gc --grace 0 should have reclaimed the deleted branch commit %s", doomed[:12])
	}
}

// TestRunKeepsRecentDropWithinGrace is the headline behaviour change: a commit
// dropped by a deleted branch is still named by that branch's reflog, so the
// default gc keeps it rather than collecting it the moment it becomes
// unreachable. It stays recoverable until the grace period passes; --grace 0
// reclaims it now.
func TestRunKeepsRecentDropWithinGrace(t *testing.T) {
	r := setup(t)
	base := commitFile(t, r, "a.txt", "A")
	if err := r.SetBranchTip("topic", base); err != nil {
		t.Fatal(err)
	}
	if err := r.SetBranch("topic"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	doomed := commitFile(t, r, "b.txt", "B")
	if err := r.SetBranch(repo.DefaultBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatal(err)
	}

	// Default gc: the doomed commit is unreachable from any ref but named by a
	// fresh reflog entry, so it must survive.
	if err := Run(r, []string{"gc"}); err != nil {
		t.Fatal(err)
	}
	h, err := object.ParseHash(doomed)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Exists(r, h) {
		t.Errorf("default gc must keep the reflog-named commit %s within the grace period", doomed[:12])
	}

	// --grace 0 ignores the reflog and reclaims it.
	if err := Run(r, []string{"gc", "--grace", "0"}); err != nil {
		t.Fatal(err)
	}
	if store.Exists(r, h) {
		t.Errorf("gc --grace 0 should reclaim the reflog-named commit %s", doomed[:12])
	}
}

// TestRunDryRunKeepsEverything checks --dry-run / -n leave the doomed commit intact.
func TestRunDryRunKeepsEverything(t *testing.T) {
	r := setup(t)
	base := commitFile(t, r, "a.txt", "A")
	if err := r.SetBranchTip("topic", base); err != nil {
		t.Fatal(err)
	}
	if err := r.SetBranch("topic"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	doomed := commitFile(t, r, "b.txt", "B")
	if err := r.SetBranch(repo.DefaultBranch); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatal(err)
	}

	if err := Run(r, []string{"gc", "--dry-run"}); err != nil {
		t.Fatal(err)
	}
	h, _ := object.ParseHash(doomed)
	if !store.Exists(r, h) {
		t.Errorf("--dry-run must not delete %s", doomed[:12])
	}

	if err := Run(r, []string{"gc", "-v", "--grace", "0"}); err != nil {
		t.Fatal(err)
	}
	if store.Exists(r, h) {
		t.Errorf("verbose gc --grace 0 (no dry-run) should reclaim %s", doomed[:12])
	}
}

// TestRunRejectsExtraArgs checks the CLI guards against stray positional arguments.
func TestRunRejectsExtraArgs(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"gc", "unexpected"}); err == nil {
		t.Fatal("expected an error for an unexpected argument")
	}
}
