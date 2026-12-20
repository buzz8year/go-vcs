// Package merge brings the commits of another branch into the current branch.
//
// It supports three-way merges when the branches share a common ancestor: the
// merge base is found by walking the commit graph (via each commit's recorded
// parent ids), and files changed on only one side are taken from that side.
// When both sides changed the same file differently the merge reconciles them
// at the line level (via linediff.MergeLines): edits on different lines combine
// cleanly, and only the lines both sides changed differently are marked with
// conflict markers naming the branch on each side of every region. The merge
// stops whenever any conflict remains so the user can resolve and commit.
//
// The line-level merge falls back to a whole-file conflict when the branches
// share no common ancestor for a file (an add/add) or when one side deleted it,
// because there is no ancestor to align the two sides' lines against.
package merge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go-vcs/command/add"
	"go-vcs/command/commit"
	"go-vcs/command/log"
	"go-vcs/file"
	"go-vcs/linediff"
	"go-vcs/object"
	"go-vcs/repo"
)

// outcome is the merge decision for a single path.
type outcome struct {
	content  []byte
	present  bool
	conflict bool
}

// Run merges branch `source` into the current branch. args is the CLI argv
// slice: args[1] is the source branch or commit id.
func Run(r *repo.Repo, args []string) error {
	var source string
	if len(args) > 1 {
		source = args[1]
	}
	if err := validateSource(r, source); err != nil {
		return err
	}

	oursID := commit.BaseCommitID(r)
	if oursID == "" {
		return errors.New("nothing to merge into (no commits on the current branch)")
	}
	theirsID, err := resolve(r, source)
	if err != nil {
		return err
	}
	if theirsID == "" {
		return fmt.Errorf("branch %q has no commits", source)
	}
	if theirsID == oursID {
		fmt.Println("Already up to date.")
		return nil
	}

	// Reject the merge if the working tree or index has uncommitted changes.
	if changed, reason, err := commit.LocalChanges(r); err != nil {
		return err
	} else if changed {
		return fmt.Errorf("local changes would be lost: %s (commit or reset them first)", reason)
	}

	branch, _ := r.Branch()
	isBranch := branch != repo.DetachedBranch

	return threeWay(r, mergeBase(r, oursID, theirsID), oursID, theirsID, source, isBranch)
}

// validateSource rejects empty and malformed merge targets up front so the
// caller gets a clear message instead of a confusing late failure.
func validateSource(r *repo.Repo, source string) error {
	if source == "" {
		return errors.New("no branch or commit to merge (usage: go-vcs merge <branch>)")
	}
	if len(source) == 40 && strings.TrimLeft(source, "0123456789abcdef") == "" {
		return nil
	}
	if _, err := r.BranchTip(source); err == nil {
		return nil
	}
	if _, found, err := log.Find(r, source); err == nil && found {
		return nil
	}
	return fmt.Errorf("%q is neither a branch nor a commit", source)
}

// mergeBase finds the merge base for the two commits, or "" when they have no
// common ancestor.
func mergeBase(r *repo.Repo, oursID, theirsID string) string {
	base, err := commonAncestor(r, oursID, theirsID)
	if err != nil {
		return ""
	}
	return base
}

// resolve turns a branch name or commit id into the commit id to merge.
func resolve(r *repo.Repo, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("no branch or commit to merge")
	}
	tip, err := r.BranchTip(ref)
	if err != nil {
		return "", err
	}
	if tip != "" {
		if !commitExists(r, tip) {
			return "", fmt.Errorf("branch %q tip %s… is not a known commit", ref, tip[:12])
		}
		return tip, nil
	}
	if _, found, err := log.Find(r, ref); err != nil {
		return "", err
	} else if found {
		return ref, nil
	}
	return "", fmt.Errorf("%q is neither a branch nor a commit", ref)
}

// commitExists reports whether a commit object is present in the store (or,
// for legacy repositories, has a full-copy directory).
func commitExists(r *repo.Repo, id string) bool {
	if id == "" {
		return false
	}
	if h, err := object.ParseHash(id); err == nil {
		if c, err := object.ReadCommit(r, h); err == nil && !c.Tree.IsZero() {
			return true
		}
	}
	return file.Exists(filepath.Join(r.CommitDir, id))
}

// commonAncestor finds the newest commit reachable from both tips.
func commonAncestor(r *repo.Repo, oursID, theirsID string) (string, error) {
	ours, err := reachable(r, oursID)
	if err != nil {
		return "", err
	}
	theirs, err := reachable(r, theirsID)
	if err != nil {
		return "", err
	}
	theirsSet := make(map[string]bool, len(theirs))
	for _, id := range theirs {
		theirsSet[id] = true
	}
	for _, id := range ours {
		if theirsSet[id] {
			return id, nil
		}
	}
	return "", nil
}

// reachable lists commit ids reachable from start in newest-first order.
func reachable(r *repo.Repo, start string) ([]string, error) {
	var order []string
	seen := map[string]bool{}
	queue := []string{start}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		order = append(order, id)
		info, err := commit.Info(r, id)
		if err != nil {
			return nil, err
		}
		queue = append(queue, info.Parents...)
	}
	return order, nil
}

// threeWay performs a three-way merge. base is the merge base ("" when there
// is none); oursID/theirsID are the branch tips. target is the source ref used
// in messages; isBranch selects the fast-forward path.
func threeWay(r *repo.Repo, base, oursID, theirsID, target string, isBranch bool) error {
	baseMap, err := snapshotMap(r, base)
	if err != nil {
		return err
	}
	oursMap, err := snapshotMap(r, oursID)
	if err != nil {
		return err
	}
	theirsMap, err := snapshotMap(r, theirsID)
	if err != nil {
		return err
	}

	// Fast-forward: our side is unchanged relative to the merge base, so the
	// current branch can simply move to theirs.
	if isBranch && sameSet(oursMap, baseMap) {
		return ff(r, theirsID, theirsMap, target)
	}
	if sameSet(theirsMap, baseMap) {
		fmt.Println("Already up to date.")
		return nil
	}

	paths := unionPaths(baseMap, oursMap, theirsMap)
	slices.Sort(paths)

	results := map[string]outcome{}
	cur := currentBranchName(r) // ours-side label for conflict markers
	var conflicted []string
	for _, path := range paths {
		b := baseMap[path]
		o := oursMap[path]
		t := theirsMap[path]
		_, inOurs := oursMap[path]
		_, inTheirs := theirsMap[path]

		switch {
		case string(o) == string(t):
			results[path] = outcome{content: o, present: inOurs}
		case string(o) == string(b):
			results[path] = outcome{content: t, present: inTheirs}
		case string(t) == string(b):
			results[path] = outcome{content: o, present: inOurs}
		default:
			// Both sides changed the file differently relative to the base.
			// Reconcile at the line level so edits on different lines combine
			// cleanly; fall back to a whole-file conflict when there is no
			// common ancestor to align against (an add/add) or a side deleted
			// the file.
			if string(b) == "" || !inOurs || !inTheirs {
				results[path] = outcome{content: wholeFileConflict(o, t, cur, target), conflict: true}
				conflicted = append(conflicted, path)
				break
			}
			content, hasConflict := mergeLines(string(b), string(o), string(t), cur, target)
			results[path] = outcome{content: content, present: true, conflict: hasConflict}
			if hasConflict {
				conflicted = append(conflicted, path)
			}
		}

		if len(conflicted) > 0 {
			if err := writeConflicts(r, results, conflicted); err != nil {
				return err
			}
			fmt.Printf("Automatic merge failed; %d conflict(s) found. Fix them, then commit with 'go-vcs commit'.\n", len(conflicted))
			return nil
		}
	}

	merged := map[string][]byte{}
	for path, res := range results {
		if res.present {
			merged[path] = res.content
		}
	}
	if len(merged) == 0 {
		return errors.New("merge result is empty")
	}
	if err := writeTree(r, merged); err != nil {
		return err
	}
	message := fmt.Sprintf("Merge %s into %s", target, currentBranchName(r))
	id, err := commit.CreateWithParents(r, message, []string{oursID, theirsID})
	if err != nil {
		return err
	}
	fmt.Printf("Merged %s into %s (%s…).\n", target, currentBranchName(r), id[:12])
	return nil
}

// writeConflicts leaves HEAD and the log untouched and writes each conflicted
// working-tree file's already-built content (which carries conflict markers —
// line-level regions for reconciled files, whole-file markers otherwise).
func writeConflicts(r *repo.Repo, results map[string]outcome, conflicted []string) error {
	for _, path := range conflicted {
		if err := file.WriteAtomic(filepath.Join(r.Root(), path), results[path].content); err != nil {
			return err
		}
	}
	return nil
}

// mergeLines three-way line-merges ours/theirs against base and returns the
// merged bytes plus whether any region conflicted. Resolved spans are written
// verbatim; conflicting spans get the standard markers naming the current
// branch on the ours side and the merged-in branch on the theirs side.
func mergeLines(base, ours, theirs, current, target string) ([]byte, bool) {
	regions := linediff.MergeLines(
		linediff.SplitLines([]byte(base)),
		linediff.SplitLines([]byte(ours)),
		linediff.SplitLines([]byte(theirs)),
	)
	var sb strings.Builder
	conflict := false
	for _, reg := range regions {
		if !reg.Conflict {
			sb.Write(linediff.JoinLines(reg.Lines))
			continue
		}
		conflict = true
		fmt.Fprintf(&sb, "<<<<<<< %s\n", current)
		sb.Write(linediff.JoinLines(reg.Ours))
		fmt.Fprintf(&sb, "======= %s\n", target)
		sb.Write(linediff.JoinLines(reg.Theirs))
		sb.WriteString(">>>>>>> merged\n")
	}
	return []byte(sb.String()), conflict
}

// wholeFileConflict renders both sides' full contents inside conflict markers.
// It is used when there is no common ancestor to line-merge against (an
// add/add) or one side deleted the file, so a line-level merge is impossible.
func wholeFileConflict(ours, theirs []byte, current, target string) []byte {
	return []byte(fmt.Sprintf("<<<<<<< %s\n%s======= %s\n%s>>>>>>> merged\n",
		current, string(ours), target, string(theirs)))
}

// ff fast-forwards the current branch to theirsID.
func ff(r *repo.Repo, theirsID string, theirs map[string][]byte, target string) error {
	if err := writeTree(r, theirs); err != nil {
		return err
	}
	branch, _ := r.Branch()
	if err := r.SetBranchTip(branch, theirsID); err != nil {
		return err
	}
	if err := r.SetHEAD(theirsID); err != nil {
		return err
	}
	fmt.Printf("Fast-forwarded %s to %s… (%s).\n", branch, theirsID[:12], target)
	return nil
}

// snapshotMap returns the file name → content map for a commit id ("" → empty).
func snapshotMap(r *repo.Repo, cid string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if cid == "" {
		return out, nil
	}
	paths, err := commit.SnapshotFiles(r, cid)
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		content, _, err := commit.FileContent(r, cid, path)
		if err != nil {
			return nil, err
		}
		out[path] = content
	}
	return out, nil
}

func sameSet(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || string(v) != string(w) {
			return false
		}
	}
	return true
}

func unionPaths(maps ...map[string][]byte) []string {
	seen := map[string]bool{}
	for _, m := range maps {
		for k := range m {
			seen[k] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

// writeTree replaces the index and working tree with the given files.
func writeTree(r *repo.Repo, files map[string][]byte) error {
	var entries []add.Entry
	for path, content := range files {
		h, err := object.Write(r, object.TypeBlob, content)
		if err != nil {
			return err
		}
		entries = append(entries, add.Entry{Path: path, Hash: h.String()})
	}
	slices.SortFunc(entries, func(a, b add.Entry) int { return strings.Compare(a.Path, b.Path) })
	if err := add.Save(r, entries); err != nil {
		return err
	}
	return applyToWorktree(r, files)
}

// applyToWorktree writes each file into the working tree and reports a
// readable error if a path collides with an existing directory.
func applyToWorktree(r *repo.Repo, files map[string][]byte) error {
	for path, content := range files {
		target := filepath.Join(r.Root(), path)
		if st, err := os.Stat(target); err == nil && st.IsDir() {
			return fmt.Errorf("cannot write %q: a directory already exists at that path", path)
		}
		if err := file.WriteAtomic(target, content); err != nil {
			return err
		}
	}
	return nil
}

// currentBranchName reads the current branch name (or detached HEAD id).
func currentBranchName(r *repo.Repo) string {
	branch, _ := r.Branch()
	if branch == repo.DetachedBranch {
		head, _ := r.HEAD()
		if len(head) == 40 {
			return head[:12] + "…"
		}
		return "detached HEAD"
	}
	return branch
}
