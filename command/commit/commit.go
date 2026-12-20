// Package commit turns staged content into a commit object in the git-
// compatible store. It builds a tree from the blob hashes recorded in the
// index, creates a commit object referencing that tree, and records the
// commit in the log file.
//
// Unlike the old teaching model (full file copies under commits/<id>/<path>),
// content lives once in the object store; the commit references it via a
// tree DAG.
package commit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go-vcs/command/add"
	"go-vcs/command/log"
	"go-vcs/object"
	"go-vcs/repo"
	"go-vcs/store"
)

const (
	// idLength is the length of a git object id (40 hex chars).
	idLength = 40

	// DeletedSentinel marks a staged deletion in the index.
	DeletedSentinel = "DELETED"
)

// Handle is the CLI entry point for "go-vcs commit". It parses flags and
// calls Run with the resolved base, message, and parents.
func Handle(r *repo.Repo, args []string) error {
	amend := false
	var parents []string
	// args[0] is the verb ("commit"); everything after is flags or message.
	// parseMessage skips args[0], so we keep the verb in place for message words.
	msgArgs := []string{args[0]}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--amend":
			amend = true
		case "--parents":
			if i+1 < len(args) {
				parents = strings.Fields(args[i+1])
				i++
			}
		default:
			msgArgs = append(msgArgs, args[i])
		}
	}
	message, err := parseMessage(msgArgs)
	if err != nil {
		return err
	}
	if err != nil {
		return err
	}

	baseID := BaseCommitID(r)
	var commitID string
	var runErr error

	if len(parents) > 0 {
		commitID, runErr = Run(r, baseID, message, parents)
	} else if amend {
		if baseID == "" {
			return errors.New("cannot amend: no commit to amend")
		}
		entry, found, err := log.Find(r, baseID)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("cannot amend: current commit not found in log")
		}
		commitID, runErr = Run(r, baseID, message, entry.Parents)
	} else if baseID == "" {
		commitID, runErr = Run(r, "", message, nil)
	} else {
		commitID, runErr = Run(r, baseID, message, []string{baseID})
	}
	if runErr != nil {
		return runErr
	}
	// No-op: nothing staged changed, so the commit id is the existing base.
	// Leave HEAD and the log untouched.
	if commitID == baseID {
		fmt.Println("nothing to commit (the staged index matches the base commit)")
		return nil
	}

	// Update branch tip and HEAD so the new commit is current.
	if err := r.SetHEAD(commitID); err != nil {
		return err
	}
	branch, _ := r.Branch()
	if branch != "" && branch != repo.DetachedBranch {
		if err := r.SetBranchTip(branch, commitID); err != nil {
			return err
		}
	}
	return nil
}

// "commit init". Newlines are rejected so one commit stays one log line.
func parseMessage(args []string) (string, error) {
	// -m takes everything after it as the message (git joins multiple args).
	for i := 1; i < len(args); i++ {
		if args[i] == "-m" {
			if i+1 >= len(args) {
				return "", errors.New(`commit -m requires a message: go-vcs commit -m "message"`)
			}
			return validateMessage(strings.Join(args[i+1:], " "))
		}
	}
	// No -m: join the remaining words, mirroring "commit init".
	message := strings.Join(args[1:], " ")
	return validateMessage(message)
}

// validateMessage rejects empty/whitespace-only and newline-containing
// messages so one commit stays one log line.
func validateMessage(message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New(`commit message is empty: go-vcs commit -m "message"`)
	}
	if strings.ContainsAny(message, "\r\n") {
		return "", errors.New("commit message cannot contain newlines (the log keeps one commit per line)")
	}
	return message, nil
}

// Run commits the staged index: it builds a tree from the blob hashes recorded
// in the index, creates a commit object referencing that tree, and records it
// in the log. baseID is the commit being built upon (may be "" for the first
// commit); parents lists the commit ids the new commit builds on. It returns
// the new commit's id.
func Run(r *repo.Repo, baseID string, message string, parents []string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New(`usage: go-vcs commit -m "message"`)
	}
	if len(parents) > 0 {
		if err := validateParents(r, parents); err != nil {
			return "", err
		}
	}

	entries, err := add.Load(r)
	if err != nil {
		return "", err
	}

	// Build the committed path → blob-hash map from the index. A staged row
	// contributes its own blob; a tracked-but-unstaged row (empty hash, from a
	// pre-staging index) inherits the base commit's blob so unchanged files
	// carry forward into this commit's tree.
	baseTree := map[string]object.Hash{}
	if baseID != "" {
		if h, err := object.ParseHash(baseID); err == nil {
			if c, err := object.ReadCommit(r, h); err == nil {
				if files, err := object.ListFiles(r, c.Tree); err == nil {
					baseTree = files
				}
			}
		}
	}
	stagedPaths := make(map[string]object.Hash)
	for _, e := range entries {
		if e.Hash == DeletedSentinel {
			continue // deletion: leave it out of the tree
		}
		if e.Hash == "" {
			if bh, ok := baseTree[e.Path]; ok {
				stagedPaths[e.Path] = bh
			}
			continue
		}
		h, err := object.ParseHash(e.Hash)
		if err != nil {
			return "", fmt.Errorf("index entry %q: %w", e.Path, err)
		}
		stagedPaths[e.Path] = h
	}

	// Detect staged deletions: files in base commit but absent from index.
	var deleted []string
	if baseID != "" {
		baseFiles, err := SnapshotFiles(r, baseID)
		if err != nil {
			return "", err
		}
		for _, bf := range baseFiles {
			if _, ok := stagedPaths[bf]; !ok {
				// Check if it's still tracked with empty hash (unstaged)
				found := false
				for _, e := range entries {
					if e.Path == bf {
						found = true
						break
					}
				}
				if !found {
					deleted = append(deleted, bf)
				}
			}
		}
	}

	// No-change guard (only when there is a parent to compare against).
	// No-change guard (only when there is a parent to compare against).
	if baseID != "" {
		changed, err := treeDiffersFromParent(r, stagedPaths, baseID)
		if err != nil {
			return "", err
		}
		if !changed {
			// Nothing staged changed: return the existing commit id so callers
			// treat this as a no-op rather than an error.
			return baseID, nil
		}
	}

	// Build tree from staged paths.
	treeHash, err := object.BuildTreeFromPaths(r, stagedPaths)
	if err != nil {
		return "", fmt.Errorf("build tree: %w", err)
	}

	now := time.Now()
	authorName, _ := r.GetUsername()
	if authorName == "" {
		authorName = "unknown"
	}
	author := object.Person{Name: authorName, Email: authorName, Time: now}

	var parentHashes []object.Hash
	for _, p := range parents {
		h, err := object.ParseHash(p)
		if err != nil {
			return "", fmt.Errorf("parent %q: %w", p, err)
		}
		parentHashes = append(parentHashes, h)
	}

	c := object.Commit{
		Tree:      treeHash,
		Parents:   parentHashes,
		Author:    author,
		Committer: author,
		Message:   message,
	}

	commitHash, err := object.StoreCommit(r, c)
	if err != nil {
		return "", err
	}
	commitID := commitHash.String()

	if err := appendLogEntry(r, commitID, message, parents); err != nil {
		return "", err
	}

	// Rebuild index: committed files become tracked-but-unstaged (clear
	// staged hashes); deleted files are removed from the index.
	if err := finalizeIndex(r, entries, deleted); err != nil {
		return commitID, err
	}

	fmt.Printf("Committed %s… with %d file(s)\n", commitID[:12], len(stagedPaths))
	return commitID, nil
}

// validateParents checks that each parent commit exists in the log.
func validateParents(r *repo.Repo, parents []string) error {
	for _, p := range parents {
		_, found, err := log.Find(r, p)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("unknown parent commit %q", p)
		}
	}
	return nil
}

// appendLogEntry writes a log line in the format used by the log package.
func appendLogEntry(r *repo.Repo, commitID, message string, parents []string) error {
	return log.AppendWithParents(r, commitID, parents, message)
}

// treeDiffersFromParent checks if the staged tree differs from the parent
// commit's tree. Returns true if content changed (or parent is empty).
// commit's tree. Returns true if content changed (or parent is empty).
func treeDiffersFromParent(r *repo.Repo, stagedPaths map[string]object.Hash, parentID string) (bool, error) {
	if parentID == "" {
		return len(stagedPaths) > 0, nil
	}
	h, err := object.ParseHash(parentID)
	if err != nil {
		return true, nil
	}
	c, err := object.ReadCommit(r, h)
	if err != nil {
		return true, nil
	}
	parentFiles, err := object.ListFiles(r, c.Tree)
	if err != nil {
		return true, nil
	}
	if len(parentFiles) != len(stagedPaths) {
		return true, nil
	}
	for path, hash := range stagedPaths {
		if ph, ok := parentFiles[path]; !ok || ph != hash {
			return true, nil
		}
	}
	return false, nil
}

// hasChangesFor reports whether the current staged index content differs from
// the base commit (or, when baseID is "", whether anything is staged at all).
// It backs the "no-change" guards and the CLI's change detection.
func hasChangesFor(r *repo.Repo, baseID string) (bool, error) {
	entries, err := add.Load(r)
	if err != nil {
		return false, err
	}
	// Mirror Run's tree construction: staged rows contribute their blob,
	// tracked-but-unstaged rows (empty hash) inherit the base blob so the
	// comparison below sees the full cumulative tree, not just new staging.
	baseTree := map[string]object.Hash{}
	if baseID != "" {
		if h, err := object.ParseHash(baseID); err == nil {
			if c, err := object.ReadCommit(r, h); err == nil {
				if files, err := object.ListFiles(r, c.Tree); err == nil {
					baseTree = files
				}
			}
		}
	}
	stagedPaths := make(map[string]object.Hash)
	for _, e := range entries {
		if e.Hash == DeletedSentinel {
			continue
		}
		if e.Hash == "" {
			if bh, ok := baseTree[e.Path]; ok {
				stagedPaths[e.Path] = bh
			}
			continue
		}
		h, err := object.ParseHash(e.Hash)
		if err != nil {
			return false, err
		}
		stagedPaths[e.Path] = h
	}
	// A staged deletion is a change even with no new blobs.
	if baseID != "" {
		baseFiles, err := SnapshotFiles(r, baseID)
		if err != nil {
			return false, err
		}
		for _, bf := range baseFiles {
			if _, ok := stagedPaths[bf]; !ok {
				return true, nil
			}
		}
	}
	return treeDiffersFromParent(r, stagedPaths, baseID)
}

// finalizeIndex rebuilds the index after a successful commit: rows that were
// staged deletions are dropped; every other committed row keeps the blob hash
// that was just committed, so the index continues to reflect the whole tracked
// tree (unchanged files carry forward into the next commit).
func finalizeIndex(r *repo.Repo, entries []add.Entry, deleted []string) error {
	deletedSet := make(map[string]bool, len(deleted))
	for _, d := range deleted {
		deletedSet[d] = true
	}
	var remaining []add.Entry
	for _, e := range entries {
		if e.Hash == DeletedSentinel || deletedSet[e.Path] {
			continue // remove deleted entries from index
		}
		// Keep the committed blob hash: staged content now equals HEAD.
		remaining = append(remaining, e)
	}
	return add.Save(r, remaining)
}

// parent from HEAD/branch. Used by merge and revert. If the staged content is
// identical to the base commit it is a no-op: the existing commit id is
// returned without appending a new record.
func Create(r *repo.Repo, message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("commit message is empty")
	}
	parentID := BaseCommitID(r)
	changed, err := hasChangesFor(r, parentID)
	if err != nil {
		return "", err
	}
	if !changed {
		return parentID, nil
	}
	if parentID == "" {
		return CreateWithParents(r, message, nil)
	}
	return CreateWithParents(r, message, []string{parentID})
}

// CreateWithParents records a commit from the current index state with the
// given parents, bypassing the no-change check so merge commits (which can
// legitimately have an empty diff) still get recorded.
func CreateWithParents(r *repo.Repo, message string, parents []string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New("commit message is empty")
	}

	entries, err := add.Load(r)
	if err != nil {
		return "", err
	}

	stagedPaths := make(map[string]object.Hash)
	for _, e := range entries {
		if e.Hash == DeletedSentinel || e.Hash == "" {
			continue
		}
		h, err := object.ParseHash(e.Hash)
		if err != nil {
			return "", fmt.Errorf("index entry %q: %w", e.Path, err)
		}
		stagedPaths[e.Path] = h
	}

	treeHash, err := object.BuildTreeFromPaths(r, stagedPaths)
	if err != nil {
		return "", fmt.Errorf("build tree: %w", err)
	}

	now := time.Now()
	authorName, _ := r.GetUsername()
	if authorName == "" {
		authorName = "unknown"
	}
	author := object.Person{Name: authorName, Email: authorName, Time: now}

	var parentHashes []object.Hash
	for _, p := range parents {
		h, err := object.ParseHash(p)
		if err != nil {
			return "", fmt.Errorf("parent %q: %w", p, err)
		}
		parentHashes = append(parentHashes, h)
	}

	c := object.Commit{
		Tree:      treeHash,
		Parents:   parentHashes,
		Author:    author,
		Committer: author,
		Message:   message,
	}

	commitHash, err := object.StoreCommit(r, c)
	if err != nil {
		return "", err
	}
	commitID := commitHash.String()

	if err := appendLogEntry(r, commitID, message, parents); err != nil {
		return "", err
	}

	// Update branch tip and HEAD so the new commit is current. HEAD stores
	// the commit id; when on a named branch its tip advances too.
	if err := r.SetHEAD(commitID); err != nil {
		return commitID, err
	}
	branch, _ := r.Branch()
	if branch != "" && branch != repo.DetachedBranch {
		if err := r.SetBranchTip(branch, commitID); err != nil {
			return commitID, err
		}
	}

	return commitID, nil
}

// BaseCommitID resolves the current commit id from HEAD/branch refs, using
// the log as the source of truth. Returns "" when there are no commits.
func BaseCommitID(r *repo.Repo) string {
	head, err := r.HEAD()
	if err != nil || head == "" {
		return ""
	}
	if len(head) == idLength {
		return head
	}
	tip, err := r.BranchTip(head)
	if err != nil || tip == "" {
		return ""
	}
	return tip
}

// ResolveCommitID turns a reference into a commit id: a full or abbreviated
// id, or a branch name whose tip is returned.
func ResolveCommitID(r *repo.Repo, ref string) (string, error) {
	if log.ValidID(ref) {
		if _, found, err := log.Find(r, ref); err != nil {
			return "", err
		} else if found {
			return ref, nil
		}
		return "", fmt.Errorf("unknown commit %q", ref)
	}
	// Try branch first.
	tip, err := r.BranchTip(ref)
	if err == nil && tip != "" {
		return tip, nil
	}
	// Try as a prefix of a known commit.
	if len(ref) >= 4 {
		if _, found, err := log.Find(r, ref); err == nil && found {
			return ref, nil
		}
	}
	return "", fmt.Errorf("unknown branch or commit %q", ref)
}

// BranchHasCommits reports whether branch has a recorded commit.
func BranchHasCommits(r *repo.Repo, branch string) (bool, error) {
	tip, err := r.BranchTip(branch)
	if err != nil {
		return false, err
	}
	if tip == "" {
		return false, nil
	}
	_, found, err := log.Find(r, tip)
	return found, err
}

// CommitInfo is the metadata recorded for one commit.
type CommitInfo struct {
	ID      string
	Message string
	Parents []string
}

// Info reads a commit's metadata from the log file.
func Info(r *repo.Repo, commitID string) (CommitInfo, error) {
	entry, found, err := log.Find(r, commitID)
	if err != nil {
		return CommitInfo{}, err
	}
	if !found {
		return CommitInfo{}, fmt.Errorf("commit %q not found in log", commitID)
	}
	return CommitInfo{ID: entry.CommitID, Message: entry.Message, Parents: entry.Parents}, nil
}

// SnapshotFiles lists the committed files under a commit by walking the
// commit's tree object.
func SnapshotFiles(r *repo.Repo, commitID string) ([]string, error) {
	if commitID == "" {
		return nil, nil
	}
	h, err := object.ParseHash(commitID)
	if err == nil {
		c, err := object.ReadCommit(r, h)
		if err == nil {
			files, err := object.ListFiles(r, c.Tree)
			if err == nil {
				var paths []string
				for p := range files {
					paths = append(paths, p)
				}
				slices.Sort(paths)
				return paths, nil
			}
		}
	}
	return snapshotFilesLegacy(r, commitID)
}

// snapshotFilesLegacy walks the old commits/<id>/<path> directory layout.
func snapshotFilesLegacy(r *repo.Repo, commitID string) ([]string, error) {
	base := filepath.Join(r.CommitDir, commitID)
	var paths []string
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	return paths, nil
}

// LocalChanges reports whether staged or working changes would be lost by
// switching away from the current commit, with a short human-readable reason.
func LocalChanges(r *repo.Repo) (bool, string, error) {
	baseID := BaseCommitID(r)
	entries, err := add.Load(r)
	if err != nil {
		return false, "", err
	}
	tracked := make([]string, 0, len(entries))
	dirty := []string{}
	for _, e := range entries {
		tracked = append(tracked, e.Path)
		var staged []byte
		if e.Hash != "" && e.Hash != DeletedSentinel {
			h, err := object.ParseHash(e.Hash)
			if err == nil {
				_, staged, err = object.Read(r, h)
				if err != nil {
					return false, "", err
				}
			}
		}
		work, err := os.ReadFile(filepath.Join(r.Root(), e.Path))
		if err != nil {
			if !os.IsNotExist(err) {
				return false, "", err
			}
			dirty = append(dirty, fmt.Sprintf("%s deleted in the working tree", e.Path))
			continue
		}
		var base []byte
		if baseID != "" {
			base = readCommitFile(r, baseID, e.Path)
		}
		if !bytes.Equal(base, staged) {
			dirty = append(dirty, fmt.Sprintf("%s staged for commit", e.Path))
		}
		if !bytes.Equal(staged, work) {
			dirty = append(dirty, fmt.Sprintf("%s modified since staging", e.Path))
		}
	}
	baseFiles, err := SnapshotFiles(r, baseID)
	if err != nil {
		return false, "", err
	}
	for _, path := range baseFiles {
		if !slices.Contains(tracked, path) {
			dirty = append(dirty, fmt.Sprintf("%s staged for deletion", path))
		}
	}
	if len(dirty) == 0 {
		return false, "", nil
	}
	if len(dirty) > 3 {
		return true, fmt.Sprintf("%s (+%d more)", strings.Join(dirty[:3], ", "), len(dirty)-3), nil
	}
	return true, strings.Join(dirty, ", "), nil
}

// readCommitFile reads a file's content from a commit via the tree DAG,
// falling back to the legacy commit directory.
func readCommitFile(r *repo.Repo, commitID, path string) []byte {
	h, err := object.ParseHash(commitID)
	if err == nil {
		c, err := object.ReadCommit(r, h)
		if err == nil {
			blobHash, err := object.LookupFile(r, c.Tree, path)
			if err == nil {
				_, content, err := object.Read(r, blobHash)
				if err == nil {
					return content
				}
				if _, content, err := store.Read(r, blobHash); err == nil {
					return content
				}
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(r.CommitDir, commitID, path))
	if err != nil {
		return nil
	}
	return data
}

// FileContent returns the bytes of path as committed in commitID, and reports
// whether the file is present in that commit's tree. It reads through the
// tree/blob DAG (falling back to the legacy commit directory).
func FileContent(r *repo.Repo, commitID, path string) ([]byte, bool, error) {
	if commitID == "" {
		return nil, false, nil
	}
	h, err := object.ParseHash(commitID)
	if err == nil {
		if c, err := object.ReadCommit(r, h); err == nil {
			blobHash, err := object.LookupFile(r, c.Tree, path)
			if err == nil {
				_, content, err := object.Read(r, blobHash)
				if err == nil {
					return content, true, nil
				}
				if _, content, err := store.Read(r, blobHash); err == nil {
					return content, true, nil
				}
				return nil, false, err
			}
			// Tree readable but path absent: the file isn't in this commit.
			return nil, false, nil
		}
	}
	// Legacy fallback: full copies under commits/<id>/<path>.
	data, err := os.ReadFile(filepath.Join(r.CommitDir, commitID, path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}
