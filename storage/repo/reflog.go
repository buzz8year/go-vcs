// Reflog: a per-ref history of every change to HEAD and to each branch tip.
//
// go-vcs stores the current value of each ref in a single file (vcs/HEAD,
// vcs/branches/<name>). Before this package, changing a ref overwrote that
// file and the previous commit was reachable only through branches that still
// pointed at it — so a reset or a deleted branch could strand a commit that gc
// then collected, unrecoverably.
//
// The reflog closes that gap. Every ref change appends one line to a log file
// under vcs/logs/ (logs/HEAD, logs/branches/<name>):
//
//	<old-id> <new-id> <unix-seconds> <reason>
//
// <old-id> or <new-id> is ZeroID when the ref did not exist before (a created
// branch) or no longer does (a deleted one). Because the log is append-only and
// records the value a ref is *losing*, a commit dropped by a reset or a branch
// deletion is still named in its ref's log and can be recovered — provided it
// has not yet been collected. gc treats commits named by a reflog entry younger
// than its grace period as reachable, which is what makes that recovery window
// real. See core/gc.
package repo

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-vcs/storage/file"
)

// hashLen is the length of a SHA-1 hex id (20 bytes rendered as hex), matching
// object.Hash. It is used to recognise the id fields of a reflog line and to
// build ZeroID.
const hashLen = 40

// ZeroID stands in for "no commit" on either side of a reflog line: the
// old-id of a ref's first entry (the branch or HEAD did not exist yet) or the
// new-id of a deletion. It matches the length of a real id so the line format
// stays uniform.
var ZeroID = strings.Repeat("0", hashLen)

// ReflogEntry is one recorded change to a ref.
type ReflogEntry struct {
	// Ref is the log this entry came from: "HEAD" or "branches/<name>".
	Ref string
	// OldID is the value being replaced (ZeroID when the ref was created).
	OldID string
	// NewID is the value it is replaced with (ZeroID when the ref was deleted).
	NewID string
	// Reason describes the operation, e.g. "commit: add a.txt".
	Reason string
	// Time is when the change was recorded.
	Time time.Time
}

// AppendReflog adds one entry to the log for ref ("HEAD" or
// "branches/<name>"). It is used by the ref setters so every tip change is
// captured, and by branch deletion to record the dropped tip.
func (r *Repo) AppendReflog(ref, oldID, newID, reason string) error {
	path, err := r.reflogPath(ref)
	if err != nil {
		return err
	}
	// AppendLine does not create its parent, so make the log directory here. The
	// branch log directory in particular only appears once the branch changes.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	line := formatReflogLine(ReflogEntry{
		OldID:  oldID,
		NewID:  newID,
		Time:   time.Now(),
		Reason: strings.TrimSpace(reason),
	})
	return file.AppendLine(path, line)
}

// formatReflogLine renders one entry back into the stored record format. It is
// the inverse of parseReflogLine and keeps AppendReflog and RewriteReflog in
// lockstep so a rewritten log matches an appended one byte for byte.
func formatReflogLine(e ReflogEntry) string {
	return fmt.Sprintf("%s %s %d %s\n", e.OldID, e.NewID, e.Time.Unix(), strings.TrimSpace(e.Reason))
}

// RewriteReflog replaces the log for ref with entries (oldest first), atomically.
// gc uses it to drop reflog entries whose commits it collected, so the log names
// only commits that still resolve. An empty entries slice removes the log file:
// a ref whose every entry was collected has nothing left to record.
func (r *Repo) RewriteReflog(ref string, entries []ReflogEntry) error {
	path, err := r.reflogPath(ref)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(formatReflogLine(e))
	}
	return file.WriteAtomic(path, []byte(b.String()))
}

// ReadReflog returns the entries recorded for ref, oldest first. A missing log
// (a ref that has never changed) yields no entries and no error.
func (r *Repo) ReadReflog(ref string) ([]ReflogEntry, error) {
	path, err := r.reflogPath(ref)
	if err != nil {
		return nil, err
	}
	if !file.Exists(path) {
		return nil, nil // a ref that has never changed has no log yet
	}
	lines, err := file.ReadLines(path)
	if err != nil {
		return nil, err
	}
	entries := make([]ReflogEntry, 0, len(lines))
	for _, line := range lines {
		e, ok := parseReflogLine(ref, line)
		if !ok {
			continue
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// ListReflogRefs returns every ref that has a log file, "HEAD" first then
// branch logs sorted by name. gc uses this to treat recent reflog entries as
// reachable roots without knowing which branches still exist.
func (r *Repo) ListReflogRefs() ([]string, error) {
	refs := []string{"HEAD"}
	root := filepath.Join(r.Dir, LogsDir, "branches")
	fis, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return refs, nil
		}
		return nil, err
	}
	var names []string
	for _, fi := range fis {
		if !fi.IsDir() {
			names = append(names, fi.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		refs = append(refs, "branches/"+n)
	}
	return refs, nil
}

// reflogPath maps a ref to its log file and rejects anything that is not a
// well-formed ref, so a caller cannot reach outside vcs/logs.
func (r *Repo) reflogPath(ref string) (string, error) {
	switch {
	case ref == "HEAD":
		return filepath.Join(r.Dir, LogsDir, "HEAD"), nil
	case strings.HasPrefix(ref, "branches/"):
		name := strings.TrimPrefix(ref, "branches/")
		if err := ValidateBranchName(name); err != nil {
			return "", err
		}
		return filepath.Join(r.Dir, LogsDir, "branches", name), nil
	default:
		return "", fmt.Errorf("no reflog for %q", ref)
	}
}

// parseReflogLine decodes one "<old> <new> <unix> <reason>" line. The reason is
// the remainder after the first three fields, so it may contain spaces. Malformed
// lines are skipped by returning ok=false.
func parseReflogLine(ref, line string) (ReflogEntry, bool) {
	fields := strings.SplitN(line, " ", 4)
	if len(fields) != 4 {
		return ReflogEntry{}, false
	}
	oldID, newID := fields[0], fields[1]
	if len(oldID) != hashLen || len(newID) != hashLen {
		return ReflogEntry{}, false
	}
	secs, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return ReflogEntry{}, false
	}
	return ReflogEntry{
		Ref:    ref,
		OldID:  oldID,
		NewID:  newID,
		Reason: fields[3],
		Time:   time.Unix(secs, 0),
	}, true
}
