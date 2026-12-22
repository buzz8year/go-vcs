package gc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/branch"
	"go-vcs/core/commit"
	"go-vcs/storage/object"
	"go-vcs/storage/pack"
	"go-vcs/storage/repo"
	"go-vcs/storage/store"
)

// setupRepo opens a fresh repository in a temp working tree with an identity set.
func setupRepo(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	if err := r.SetUsername("tester"); err != nil {
		t.Fatalf("set username: %v", err)
	}
	return r
}

// commitFile stages one file and commits it, returning the commit id. commit.Create
// advances the current branch and HEAD to the new commit, exactly as a real commit
// does, so callers set the current branch before committing.
func commitFile(t *testing.T, r *repo.Repo, name, content string) string {
	t.Helper()
	blob, err := object.Write(r, object.TypeBlob, []byte(content))
	if err != nil {
		t.Fatalf("stage %s: %v", name, err)
	}
	if err := add.Save(r, []add.Entry{{Path: name, Hash: blob.String()}}); err != nil {
		t.Fatalf("save index %s: %v", name, err)
	}
	id, err := commit.Create(r, "add "+name)
	if err != nil {
		t.Fatalf("commit %s: %v", name, err)
	}
	return id
}

// checkout switches HEAD and the current-branch marker to a branch at commitID.
func checkout(t *testing.T, r *repo.Repo, name, commitID string) {
	t.Helper()
	if err := r.SetBranchTip(name, commitID); err != nil {
		t.Fatalf("set branch %s: %v", name, err)
	}
	if err := r.SetHEAD(commitID); err != nil {
		t.Fatalf("set HEAD: %v", err)
	}
	if err := r.SetBranch(name); err != nil {
		t.Fatalf("set current branch: %v", err)
	}
}

func logText(t *testing.T, r *repo.Repo) string {
	t.Helper()
	b, err := os.ReadFile(r.Path(repo.LogFile))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	return string(b)
}

func has(t *testing.T, r *repo.Repo, id string) bool {
	t.Helper()
	h, err := object.ParseHash(id)
	if err != nil {
		t.Fatalf("bad id %q: %v", id, err)
	}
	return store.Exists(r, h)
}

// TestGcReclaimsDeletedBranchTip is the headline case behind the README limitation:
// deleting a branch leaves its commits in log.txt and the object store forever, and
// gc is what actually removes them.
func TestGcReclaimsDeletedBranchTip(t *testing.T) {
	r := setupRepo(t)

	base := commitFile(t, r, "a.txt", "A") // master -> base, HEAD -> base

	// A throwaway branch with its own commit chained off base.
	checkout(t, r, "topic", base)
	topic := commitFile(t, r, "b.txt", "B") // topic -> topic, HEAD -> topic (parent base)

	// Return to master, then delete topic: nothing references topic any more.
	checkout(t, r, repo.DefaultBranch, base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete branch: %v", err)
	}

	res, err := Run(r, Options{})
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	if len(res.RemovedLines) != 1 || res.RemovedLines[0] != topic {
		t.Errorf("expected log to drop exactly the topic commit, got %v", res.RemovedLines)
	}
	if has(t, r, topic) {
		t.Errorf("gc should have deleted the unreachable commit %s", topic[:12])
	}
	if !has(t, r, base) {
		t.Errorf("gc must keep the reachable commit %s", base[:12])
	}
	if !strings.Contains(logText(t, r), base[:12]) || strings.Contains(logText(t, r), topic[:12]) {
		t.Errorf("log.txt should keep base and drop topic; got %q", logText(t, r))
	}
}

// TestGcKeepsRecentReflogDropWithinGrace is the behaviour change the README
// called out: a commit dropped by a deleted branch is unreachable from any ref,
// but it is still named by that branch's reflog, so gc with a grace period keeps
// it (and reports it as reflog-kept) instead of collecting it the instant it
// becomes unreachable. With Grace 0 — the post-grace-period behaviour — it is
// reclaimed.
func TestGcKeepsRecentReflogDropWithinGrace(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "a.txt", "A")
	checkout(t, r, "topic", base)
	topic := commitFile(t, r, "b.txt", "B")
	checkout(t, r, repo.DefaultBranch, base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete branch: %v", err)
	}

	res, err := Run(r, Options{Grace: DefaultGrace})
	if err != nil {
		t.Fatalf("gc with grace: %v", err)
	}
	if !has(t, r, topic) {
		t.Errorf("gc within the grace period must keep the reflog-named commit %s", topic[:12])
	}
	if len(res.ReflogKept) != 1 || res.ReflogKept[0] != topic {
		t.Errorf("expected exactly the reflog-named topic commit reported as kept, got %v", res.ReflogKept)
	}
	if !strings.Contains(logText(t, r), topic[:12]) {
		t.Errorf("log.txt must still name the kept commit %s; got %q", topic[:12], logText(t, r))
	}

	// Past the grace period (Grace 0) the same commit is reclaimed.
	res2, err := Run(r, Options{Grace: 0})
	if err != nil {
		t.Fatalf("gc --grace 0: %v", err)
	}
	if has(t, r, topic) {
		t.Errorf("gc after the grace period should reclaim the dropped commit %s", topic[:12])
	}
	if len(res2.ReflogKept) != 0 {
		t.Errorf("Grace 0 must report nothing kept by reflog, got %v", res2.ReflogKept)
	}
}

// TestGcKeepsResetRewoundCommit covers the reset case the README named: a hard
// reset rewinds master past a commit, leaving that commit reachable from nothing
// but still named by the branch/HEAD reflog. Within the grace period gc keeps it.
func TestGcKeepsResetRewoundCommit(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "a.txt", "A")
	checkout(t, r, repo.DefaultBranch, base)
	doomed := commitFile(t, r, "b.txt", "B") // master -> doomed, HEAD -> doomed

	// Reset master back to base: doomed becomes unreachable from any ref.
	if err := r.SetBranchTip("master", base); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD(base); err != nil {
		t.Fatal(err)
	}
	if err := add.Save(r, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(r, Options{Grace: DefaultGrace}); err != nil {
		t.Fatalf("gc with grace: %v", err)
	}
	if !has(t, r, doomed) {
		t.Errorf("gc within the grace period must keep the commit reset rewound past (%s)", doomed[:12])
	}
}

// TestGcKeepsStagedUncommittedBlob proves the index is a reachability root: content
// staged but not yet committed must survive gc, or gc would destroy work-in-progress.
func TestGcKeepsStagedUncommittedBlob(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "a.txt", "A")

	stagedBlob, err := object.Write(r, object.TypeBlob, []byte("WORK IN PROGRESS"))
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	if err := add.Save(r, []add.Entry{{Path: "scratch.txt", Hash: stagedBlob.String()}}); err != nil {
		t.Fatalf("save index: %v", err)
	}

	if _, err := Run(r, Options{}); err != nil {
		t.Fatalf("gc: %v", err)
	}
	if !has(t, r, stagedBlob.String()) {
		t.Errorf("gc must keep the staged blob %s (index is a reachability root)", stagedBlob.String()[:12])
	}
	if !has(t, r, base) {
		t.Errorf("gc must keep the committed base %s", base[:12])
	}
}

// TestGcDryRunTouchesNothing checks --dry-run computes the plan but deletes nothing.
func TestGcDryRunTouchesNothing(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "a.txt", "A")
	checkout(t, r, "topic", base)
	doomed := commitFile(t, r, "b.txt", "B")
	checkout(t, r, repo.DefaultBranch, base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete branch: %v", err)
	}

	res, err := Run(r, Options{DryRun: true})
	if err != nil {
		t.Fatalf("gc dry-run: %v", err)
	}
	if len(res.RemovedLines) == 0 {
		t.Fatalf("dry-run should report the doomed commit as removable")
	}
	if !has(t, r, doomed) {
		t.Errorf("dry-run must not delete %s", doomed[:12])
	}
	if !strings.Contains(logText(t, r), doomed[:12]) {
		t.Errorf("dry-run must not rewrite log.txt")
	}
}

// TestGcRepacksPackfileWithDeadObjects covers the packfile path: unreachable objects
// living inside a packfile are reclaimed by rebuilding the pack (a packfile is
// immutable, so gc rewrites it from the live objects only).
func TestGcRepacksPackfileWithDeadObjects(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "a.txt", "A")
	checkout(t, r, "topic", base)
	doomed := commitFile(t, r, "b.txt", "B")
	checkout(t, r, repo.DefaultBranch, base)

	packAllLoose(t, r) // move every loose object into a single packfile

	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete branch: %v", err)
	}

	res, err := Run(r, Options{})
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	if res.RepackedPacks == 0 {
		t.Errorf("expected gc to repack the packfile holding dead objects")
	}
	if has(t, r, doomed) {
		t.Errorf("gc should drop the doomed commit even when it lived in a pack")
	}
	if !has(t, r, base) {
		t.Errorf("gc must keep the reachable commit %s after repacking", base[:12])
	}
}

// packAllLoose writes every loose object into one packfile and removes the loose
// copies, leaving the repository backed entirely by the pack.
func packAllLoose(t *testing.T, r *repo.Repo) {
	t.Helper()
	dir := r.Path(repo.ObjectsDir)
	fis, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read objects dir: %v", err)
	}
	var entries []pack.PackEntry
	var looseFiles []string
	for _, fi := range fis {
		if !fi.IsDir() || len(fi.Name()) != 2 {
			continue
		}
		sub := filepath.Join(dir, fi.Name())
		subs, err := os.ReadDir(sub)
		if err != nil {
			t.Fatalf("read %s: %v", sub, err)
		}
		for _, sfi := range subs {
			if sfi.IsDir() || len(sfi.Name()) != 38 {
				continue
			}
			id := fi.Name() + sfi.Name()
			h, err := object.ParseHash(id)
			if err != nil {
				t.Fatalf("parse %s: %v", id, err)
			}
			kind, content, err := store.Read(r, h)
			if err != nil {
				t.Fatalf("read %s: %v", id, err)
			}
			entries = append(entries, pack.PackEntry{Hash: h, Type: kind, Content: content})
			looseFiles = append(looseFiles, filepath.Join(sub, sfi.Name()))
		}
	}
	if len(entries) == 0 {
		t.Fatalf("no loose objects to pack")
	}
	w := pack.NewWriter()
	w.AddObjects(entries)
	if _, err := w.WritePack(r); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	for _, f := range looseFiles {
		if err := os.Remove(f); err != nil {
			t.Fatalf("remove loose %s: %v", f, err)
		}
	}
}

// namedInReflog reports whether any reflog entry across every log names id, so a
// test can assert the collected commit no longer appears anywhere in the reflog.
func namedInReflog(t *testing.T, r *repo.Repo, id string) bool {
	t.Helper()
	refs, err := r.ListReflogRefs()
	if err != nil {
		t.Fatalf("list reflogs: %v", err)
	}
	for _, ref := range refs {
		entries, err := r.ReadReflog(ref)
		if err != nil {
			t.Fatalf("read reflog %s: %v", ref, err)
		}
		for _, e := range entries {
			if e.OldID == id || e.NewID == id {
				return true
			}
		}
	}
	return false
}

// TestGcPrunesReflogEntriesNamingCollectedCommits is the fix behind the README's
// gc limitation. A hard sweep (--grace 0, which is Options{} in core) deletes the
// unreachable commit, and the ids it named in the reflog no longer resolve. gc now
// drops every reflog entry that references a collected commit, so `go-vcs reflog`
// is left naming only commits that still exist.
func TestGcPrunesReflogEntriesNamingCollectedCommits(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "base.txt", "base\n")
	checkout(t, r, "topic", base)
	topic := commitFile(t, r, "doomed.txt", "doomed\n")
	checkout(t, r, "master", base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	res, err := Run(r, Options{}) // grace 0: the deleted tip is not protected
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	if len(res.RemovedLines) != 1 || res.RemovedLines[0] != topic {
		t.Fatalf("expected topic commit %s collected, RemovedLines=%v", topic[:8], res.RemovedLines)
	}
	if has(t, r, topic) {
		t.Fatalf("topic commit %s should be gone", topic[:8])
	}
	if res.ReflogPruned == 0 {
		t.Fatalf("expected reflog entries naming the collected commit to be pruned")
	}
	if namedInReflog(t, r, topic) {
		t.Errorf("reflog still names collected commit %s after gc", topic[:8])
	}
	// base is reachable, so entries anchored to it must survive untouched.
	if !has(t, r, base) {
		t.Fatalf("base commit %s should be kept", base[:8])
	}
	head, err := r.ReadReflog("HEAD")
	if err != nil || len(head) == 0 {
		t.Fatalf("expected HEAD reflog to survive, got %d entries (err %v)", len(head), err)
	}
}

// TestGcDryRunKeepsReflogIntactButReportsPrunable backs the README's "preview with
// gc --dry-run" guidance: the dry run reports how many reflog entries a sweep would
// prune yet leaves both the objects and the logs untouched.
func TestGcDryRunKeepsReflogIntactButReportsPrunable(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "base.txt", "base\n")
	checkout(t, r, "topic", base)
	topic := commitFile(t, r, "doomed.txt", "doomed\n")
	checkout(t, r, "master", base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	res, err := Run(r, Options{DryRun: true})
	if err != nil {
		t.Fatalf("gc --dry-run: %v", err)
	}
	if res.ReflogPruned == 0 {
		t.Fatalf("dry run should report the entries a sweep would prune")
	}
	if !has(t, r, topic) {
		t.Errorf("dry run deleted the commit object")
	}
	if !namedInReflog(t, r, topic) {
		t.Errorf("dry run pruned reflog entries naming %s", topic[:8])
	}

	// A real sweep does prune them.
	if _, err := Run(r, Options{}); err != nil {
		t.Fatalf("gc: %v", err)
	}
	if namedInReflog(t, r, topic) {
		t.Errorf("reflog still names collected commit %s after the real sweep", topic[:8])
	}
}

// TestGcWithinGracePrunesNothing confirms gc never prunes during the grace window:
// the dropped commit stays reachable (protected by its young reflog entry), so no
// object is collected and no reflog entry is dropped — the recovery surface is
// fully intact while the grace is in effect.
func TestGcWithinGracePrunesNothing(t *testing.T) {
	r := setupRepo(t)
	base := commitFile(t, r, "base.txt", "base\n")
	checkout(t, r, "topic", base)
	topic := commitFile(t, r, "doomed.txt", "doomed\n")
	checkout(t, r, "master", base)
	if err := branch.Delete(r, "topic"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	res, err := Run(r, Options{Grace: DefaultGrace})
	if err != nil {
		t.Fatalf("gc: %v", err)
	}
	if res.ReflogPruned != 0 {
		t.Errorf("expected no reflog pruning within the grace window, got %d", res.ReflogPruned)
	}
	if !has(t, r, topic) {
		t.Errorf("topic commit %s should be protected by its recent reflog entry", topic[:8])
	}
	if !namedInReflog(t, r, topic) {
		t.Errorf("reflog should still name the protected commit %s", topic[:8])
	}
}
