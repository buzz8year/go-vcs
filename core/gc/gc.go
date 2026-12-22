// Package gc reclaims storage that nothing can reach any more.
//
// go-vcs writes history in append-only files: log.txt grows one line per
// commit, commit/tree/blob objects are immutable once written, and packfiles
// are written whole. Deleting a branch (core/branch) or resetting one back
// (core/reset) drops the reference, but the commits it was the only path to
// stay in log.txt and the object store forever. gc is the one command that
// deletes: it walks every commit reachable from any branch tip and HEAD (plus
// the blobs staged in the index), then throws away everything no reference can
// reach — unreachable log lines, unreachable loose objects, and packfiles that
// hold nothing live. It is the deliberate counterpart to the append-only writer.
//
// Reachability is the transitive closure of the parent links from the roots.
// For each reachable commit its tree is walked recursively, so every tree and
// blob that surviving history can still show is kept. The index is a root too:
// content staged for a commit that has not been made yet is reachable through
// index.txt, never through a commit, so gc keeps those blobs — gc must not
// silently destroy work-in-progress.
//
// gc is conservative by construction: a commit named by a branch or HEAD is
// kept even if its object cannot be read, and a dangling reference is reported
// rather than fatal. Nothing gc deletes is reachable from any ref or the index.
//
// A reset or a branch deletion drops a reference, but the commit it rewound past
// is still named in that ref's reflog (storage/repo/reflog.go). gc treats a
// commit named by a reflog entry younger than the grace period as reachable, so
// the dropped commit survives the sweep and can be recovered with `go-vcs
// reflog` and `go-vcs checkout <id>`. The default grace is DefaultGrace; pass
// Options.Grace to override it, and a grace of zero skips the protection outright
// — the grace window is what makes gc's deletion recoverable, and past it the
// reclaim is permanent. Once gc collects a commit, any reflog entry naming it is
// dangling: its id no longer resolves. gc prunes those entries — it drops an entry
// whenever any commit it names was collected, so the reflog is left naming only
// commits that still exist. The grace window never prunes (nothing is collected
// while it protects), so this cleanup only bites a hard or expired sweep.
package gc

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go-vcs/core/add"
	"go-vcs/storage/file"
	"go-vcs/storage/object"
	"go-vcs/storage/pack"
	"go-vcs/storage/repo"
	"go-vcs/storage/store"
)

// Options carries the flags gc accepts. DryRun computes the whole plan and
// reports it without touching any file; Verbose asks the CLI layer to list the
// specific ids it removed (the core always records them in Result).
type Options struct {
	DryRun  bool
	Verbose bool
	// Grace keeps commits named by a reflog entry younger than this duration.
	// Zero reclaims everything unreachable right now, ignoring the reflog; the
	// CLI passes DefaultGrace unless --grace overrides it.
	Grace time.Duration
}

// DefaultGrace is how long gc protects a commit that is unreachable from any ref
// but still named by a recent reflog entry — the window in which a commit dropped
// by a reset or a deleted branch stays recoverable. It mirrors git's
// gc.reflogExpire default of 90 days.
const DefaultGrace = 90 * 24 * time.Hour

// Result reports what gc removed (or, under DryRun, what it would remove). The
// counts are the summary the CLI prints; the id slices are the detail behind
// them, sorted so output is deterministic.
type Result struct {
	ReachableCommits int      // commit ids kept because a ref reaches them
	KeptObjects      int      // object ids still reachable
	RemovedLoose     []string // loose object files deleted
	RemovedLines     []string // log.txt commit ids whose line was dropped
	RepackedPacks    int      // packfiles rewritten to drop dead objects
	DroppedPacks     int      // packfiles with nothing live, removed entirely
	RemovedLegacy    []string // legacy commits/<id> directories deleted
	DanglingRefs     []string // branch/HEAD names that point at a missing commit
	ReflogKept       []string // ids kept only because a recent reflog names them
	ReflogPruned     int      // reflog entries dropped because a commit they named was collected
}

// Run sweeps unreachable commits, objects and log lines out of the repository,
// then prunes reflog entries that name any collected commit so `go-vcs reflog`
// never lists a dangling id. With opts.DryRun it computes the full plan — including
// the entries that would be pruned — and returns it without deleting or rewriting
// anything, so callers can preview the reclamation first.
func Run(r *repo.Repo, opts Options) (Result, error) {
	var res Result
	commitRoots, dangling, err := refRoots(r)
	if err != nil {
		return res, err
	}
	res.DanglingRefs = dangling

	// A commit dropped by a reset or a branch deletion is unreachable from any
	// ref but still named by its ref's reflog. While such an entry is younger
	// than the grace period, add the commits it names as roots too, so the sweep
	// keeps them and they stay recoverable. Grace of zero skips this entirely.
	// reflogRoots reports the ids it added purely because the reflog named them
	// (not already reachable from a ref) so the caller can see what was kept.
	logRoots, logKept, err := reflogRoots(r, opts.Grace, indexSet(commitRoots))
	if err != nil {
		return res, err
	}
	commitRoots = append(commitRoots, logRoots...)
	res.ReflogKept = logKept

	reachableCommits, reachableObjects, err := markReachable(r, commitRoots)
	if err != nil {
		return res, err
	}
	// Staged blobs are reachable through the index, not the commit graph.
	staged, err := indexBlobHashes(r)
	if err != nil {
		return res, err
	}
	for _, h := range staged {
		reachableObjects[h.String()] = true
	}

	res.ReachableCommits = len(reachableCommits)
	res.KeptObjects = len(reachableObjects)

	// Sweep loose objects, then packfiles, then log.txt, then legacy commits/.
	loose, err := sweepLoose(r, reachableObjects, opts)
	if err != nil {
		return res, err
	}
	res.RemovedLoose = loose

	repacked, dropped, err := sweepPacks(r, reachableObjects, opts)
	if err != nil {
		return res, err
	}
	res.RepackedPacks = repacked
	res.DroppedPacks = dropped

	lines, err := sweepLog(r, reachableCommits, opts)
	if err != nil {
		return res, err
	}
	res.RemovedLines = lines

	legacy, err := sweepLegacy(r, reachableCommits, opts)
	if err != nil {
		return res, err
	}
	res.RemovedLegacy = legacy

	// gc deletes the objects it reclaims, so any reflog entry that now names only
	// collected commits is dangling — its ids no longer resolve. Prune those so the
	// reflog stays a recovery surface that lists only commits that still exist.
	// The collected set is exactly the log lines sweepLog dropped. --dry-run reports
	// the count without rewriting the logs.
	pruned, err := pruneReflogs(r, indexSet(res.RemovedLines), opts.DryRun)
	if err != nil {
		return res, err
	}
	res.ReflogPruned = pruned

	return res, nil
}

// refRoots returns the commit ids named by every branch tip and by HEAD, the
// roots gc walks from. A branch or HEAD that names a missing commit is reported
// as dangling and still kept (the id is added as a root regardless): gc never
// deletes what a reference points at, even when it cannot read it.
func refRoots(r *repo.Repo) (roots []string, dangling []string, err error) {
	names, err := r.BranchNames()
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(names)
	seen := map[string]bool{}
	for _, name := range names {
		tip, err := r.BranchTip(name)
		if err != nil {
			return nil, nil, err
		}
		if tip == "" || seen[tip] {
			continue
		}
		seen[tip] = true
		roots = append(roots, tip)
		if !store.Exists(r, mustHash(tip)) {
			dangling = append(dangling, "branch "+name)
		}
	}
	head, err := r.HEAD()
	if err != nil {
		return nil, nil, err
	}
	if head != "" && !seen[head] {
		seen[head] = true
		roots = append(roots, head)
		if !store.Exists(r, mustHash(head)) {
			dangling = append(dangling, "HEAD")
		}
	}
	return roots, dangling, nil
}

// indexSet turns a slice into a membership set.
func indexSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// entryResolves reports whether a reflog entry still names only commits that
// survived collection. The zero ids on a creation or deletion marker are ignored.
// An entry is considered dangling if it references any commit gc just collected —
// that id no longer resolves — so gc drops the whole entry rather than leave a
// reflog line pointing at a missing commit.
func entryResolves(e repo.ReflogEntry, collected map[string]bool) bool {
	for _, id := range []string{e.OldID, e.NewID} {
		if id != repo.ZeroID && collected[id] {
			return false // names a commit gc just collected: its id no longer resolves
		}
	}
	return true
}

// pruneReflogs drops reflog entries that name any commit collected by this run,
// so the reflog never lists an id that no longer resolves. collected is the set of
// commit ids gc deleted. An entry is kept only when none of the real ids it names
// were collected. A reflog whose entries are all dropped has its file removed. When
// dryRun is set, only the count is returned and no file is rewritten. It reports
// the number of entries pruned across every reflog.
func pruneReflogs(r *repo.Repo, collected map[string]bool, dryRun bool) (int, error) {
	if len(collected) == 0 {
		return 0, nil
	}
	refs, err := r.ListReflogRefs()
	if err != nil {
		return 0, fmt.Errorf("list reflogs: %w", err)
	}
	pruned := 0
	for _, ref := range refs {
		entries, err := r.ReadReflog(ref)
		if err != nil {
			return 0, fmt.Errorf("read reflog %s: %w", ref, err)
		}
		kept := make([]repo.ReflogEntry, 0, len(entries))
		dropped := 0
		for _, e := range entries {
			if entryResolves(e, collected) {
				kept = append(kept, e)
			} else {
				dropped++
			}
		}
		if dropped == 0 {
			continue // nothing dangling in this log; leave it untouched
		}
		if !dryRun {
			if err := r.RewriteReflog(ref, kept); err != nil {
				return 0, fmt.Errorf("rewrite reflog %s: %w", ref, err)
			}
		}
		pruned += dropped
	}
	return pruned, nil
}

// reflogRoots returns the commit ids named by reflog entries younger than grace,
// as a slice to add to the reachable roots, plus the subset that is not already
// named by a live ref (the "kept only by the reflog" ids the caller reports). An
// entry younger than grace names its old and new ids; both are kept so a commit
// that a reset rewound past survives even though no branch or HEAD reaches it
// any more. Entries older than grace are ignored, which is what eventually lets
// gc reclaim a dropped commit. An id whose object is already gone is skipped so a
// stale log entry cannot make the walk fail. grace <= 0 disables this entirely.
func reflogRoots(r *repo.Repo, grace time.Duration, alreadyReachable map[string]bool) (roots, kept []string, err error) {
	if grace <= 0 {
		return nil, nil, nil
	}
	cutoff := time.Now().Add(-grace)
	refs, err := r.ListReflogRefs()
	if err != nil {
		return nil, nil, err
	}
	seenRoot := map[string]bool{}
	for _, ref := range refs {
		entries, err := r.ReadReflog(ref)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			if e.Time.Before(cutoff) {
				continue // older than the grace period: no longer protects anything
			}
			for _, id := range []string{e.OldID, e.NewID} {
				if id == "" || id == repo.ZeroID || seenRoot[id] {
					continue
				}
				if !store.Exists(r, mustHash(id)) {
					continue // already collected; nothing to protect or report
				}
				seenRoot[id] = true
				roots = append(roots, id)
				if !alreadyReachable[id] {
					kept = append(kept, id)
				}
			}
		}
	}
	return roots, kept, nil
}

// markReachable walks the parent links of every root commit transitively and
// returns two sets keyed by 40-hex id: the reachable commits, and the union of
// every commit, tree and blob those commits can still show. An unreadable commit
// keeps its own id (so it is never collected) but contributes no further links.
func markReachable(r *repo.Repo, roots []string) (commits, objects map[string]bool, err error) {
	commits = map[string]bool{}
	objects = map[string]bool{}
	queue := append([]string{}, roots...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if commits[id] {
			continue
		}
		commits[id] = true
		objects[id] = true // the commit object itself is reachable

		h, perr := object.ParseHash(id)
		if perr != nil {
			continue // not a valid id (dangling ref kept above)
		}
		kind, content, rerr := store.Read(r, h)
		if rerr != nil {
			continue // dangling: keep the id, cannot expand it
		}
		if kind != object.TypeCommit {
			continue
		}
		c, cerr := object.ParseCommit(content)
		if cerr != nil {
			continue
		}
		objects[c.Tree.String()] = true
		if err := markTree(r, c.Tree, objects); err != nil {
			return nil, nil, err
		}
		for _, p := range c.Parents {
			if !commits[p.String()] {
				queue = append(queue, p.String())
			}
		}
	}
	return commits, objects, nil
}

// markTree walks one tree recursively, marking every subtree and blob it lists.
// Already-marked hashes are skipped, so shared subtrees across commits are
// visited once and cycles cannot loop forever.
func markTree(r *repo.Repo, h object.Hash, objects map[string]bool) error {
	objects[h.String()] = true
	kind, content, err := store.Read(r, h)
	if err != nil || kind != object.TypeTree {
		return nil // a tree we cannot read keeps its own id (marked above)
	}
	entries, perr := object.ParseTree(content)
	if perr != nil {
		return nil
	}
	for _, e := range entries {
		if objects[e.Hash.String()] {
			continue
		}
		if e.Mode == object.ModeDir {
			if err := markTree(r, e.Hash, objects); err != nil {
				return err
			}
		} else {
			objects[e.Hash.String()] = true
		}
	}
	return nil
}

// indexBlobHashes returns every blob hash named by index.txt — the staged
// content that has not been committed yet. Those blobs are roots of reachability
// in their own right: gc must keep them so it never collects pending work.
func indexBlobHashes(r *repo.Repo) ([]object.Hash, error) {
	entries, err := add.Load(r)
	if err != nil {
		return nil, err
	}
	var out []object.Hash
	for _, e := range entries {
		if e.Hash == "" {
			continue // legacy row without a staged blob
		}
		if h, err := object.ParseHash(e.Hash); err == nil {
			out = append(out, h)
		}
	}
	return out, nil
}

// sweepLoose deletes every loose object file no reference can reach and returns
// the sorted ids it removed (or would remove under DryRun).
func sweepLoose(r *repo.Repo, reachable map[string]bool, opts Options) ([]string, error) {
	dir := r.Path(repo.ObjectsDir)
	fis, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var removed []string
	for _, fi := range fis {
		if !fi.IsDir() || len(fi.Name()) != 2 {
			continue
		}
		sub := filepath.Join(dir, fi.Name())
		subs, err := os.ReadDir(sub)
		if err != nil {
			return nil, err
		}
		for _, sfi := range subs {
			if sfi.IsDir() || len(sfi.Name()) != 38 {
				continue
			}
			id := fi.Name() + sfi.Name()
			if reachable[id] {
				continue
			}
			removed = append(removed, id)
			if !opts.DryRun {
				if err := os.Remove(filepath.Join(sub, sfi.Name())); err != nil {
					return nil, err
				}
			}
		}
	}
	sort.Strings(removed)
	return removed, nil
}

// sweepPacks rewrites or removes packfiles that hold dead objects. A pack with
// every object reachable is left untouched; a pack with none is deleted outright;
// a pack with a mix is rebuilt from the live objects, read out as full (undeltified)
// content, and the old pack replaced. It returns (repacked, dropped) counts.
func sweepPacks(r *repo.Repo, reachable map[string]bool, opts Options) (repacked, dropped int, err error) {
	dir := r.Path(repo.PackDir)
	fis, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	for _, fi := range fis {
		name := fi.Name()
		if fi.IsDir() || !strings.HasSuffix(name, ".pack") {
			continue
		}
		hex := strings.TrimSuffix(strings.TrimPrefix(name, "pack-"), ".pack")
		if len(hex) != 40 {
			continue
		}
		pk, oerr := pack.OpenPack(r, hex)
		if oerr != nil {
			return repacked, dropped, fmt.Errorf("open pack %s: %w", hex[:12], oerr)
		}
		objs := pk.ListObjects()
		var entries []pack.PackEntry
		live := 0
		for _, h := range objs {
			if !reachable[h.String()] {
				continue
			}
			kind, content, rerr := pk.ReadObject(h)
			if rerr != nil {
				return repacked, dropped, fmt.Errorf("read pack object %s: %w", h.String()[:12], rerr)
			}
			entries = append(entries, pack.PackEntry{Hash: h, Type: kind, Content: content})
			live++
		}

		if live == len(objs) {
			continue // nothing dead in this pack
		}
		oldPack := filepath.Join(dir, "pack-"+hex+".pack")
		oldIdx := filepath.Join(dir, "pack-"+hex+".idx")
		if live == 0 {
			dropped++
			if !opts.DryRun {
				if err := os.Remove(oldPack); err != nil {
					return repacked, dropped, err
				}
				if err := os.Remove(oldIdx); err != nil {
					return repacked, dropped, err
				}
			}
			continue
		}
		repacked++
		if opts.DryRun {
			continue
		}
		if _, err := repack(r, entries); err != nil {
			return repacked, dropped, err
		}
		if err := os.Remove(oldPack); err != nil {
			return repacked, dropped, err
		}
		if err := os.Remove(oldIdx); err != nil {
			return repacked, dropped, err
		}
	}
	return repacked, dropped, nil
}

// repack writes the surviving objects of a pack into a fresh packfile as full
// (undeltified) entries, so the new pack is self-contained and the old one can
// be deleted without losing anything.
func repack(r *repo.Repo, entries []pack.PackEntry) (string, error) {
	w := pack.NewWriter()
	w.AddObjects(entries)
	return w.WritePack(r)
}

// sweepLog rewrites log.txt to keep only the lines whose commit is reachable,
// dropping the dead history. It returns the commit ids it removed. A line that
// is not a recognisable "commit <id> ..." entry is left in place unchanged, so
// gc never silently discards text it does not understand.
func sweepLog(r *repo.Repo, reachable map[string]bool, opts Options) ([]string, error) {
	path := r.Path(repo.LogFile)
	lines, err := file.ReadLines(path)
	if err != nil {
		return nil, err
	}
	var kept []string
	var removed []string
	for _, line := range lines {
		id := logLineCommitID(line)
		if id == "" {
			kept = append(kept, line) // not a commit line: leave it
			continue
		}
		if reachable[id] {
			kept = append(kept, line)
		} else {
			removed = append(removed, id)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}
	sort.Strings(removed)
	if !opts.DryRun {
		var buf strings.Builder
		for _, line := range kept {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
		if err := file.WriteAtomic(path, []byte(buf.String())); err != nil {
			return nil, err
		}
	}
	return removed, nil
}

// logLineCommitID extracts the commit id from a log.txt line of the form
// "commit <id> Parent: ...", returning "" when the line is not a commit entry.
func logLineCommitID(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "commit" {
		return ""
	}
	if len(fields[1]) != 40 {
		return ""
	}
	return fields[1]
}

// sweepLegacy deletes the old teaching-model directories under commits/<id> for
// commits nothing can reach. The current model stores commits as objects, but a
// repository migrated from the flat layout may still carry them; gc clears the
// dead ones too so nothing unreachable survives anywhere. Returns the ids removed.
func sweepLegacy(r *repo.Repo, reachable map[string]bool, opts Options) ([]string, error) {
	dir := r.Path(repo.CommitsDir)
	fis, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var removed []string
	for _, fi := range fis {
		if !fi.IsDir() {
			continue
		}
		id := fi.Name()
		if reachable[id] {
			continue
		}
		removed = append(removed, id)
		if !opts.DryRun {
			if err := os.RemoveAll(filepath.Join(dir, id)); err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(removed)
	return removed, nil
}

// mustHash parses a 40-hex commit id for existence checks only. A reference is
// expected to hold a valid id; if it does not, store.Exists simply reports false
// (the id is kept as a root regardless), so an empty hash here is harmless.
func mustHash(id string) object.Hash {
	h, _ := object.ParseHash(id)
	return h
}
