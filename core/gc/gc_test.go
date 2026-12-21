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
