// Package reflog reads the per-ref history that storage/repo records on every
// ref change, and presents it newest-first the way `git reflog` does. It is the
// recovery surface for the safety net the reflog provides: a commit dropped by a
// reset or a deleted branch is unreachable from any ref but is still named here,
// so its id can be copied straight into `go-vcs checkout <id>` or `go-vcs branch
// <name> <id>` to bring it back — as long as gc has not yet collected it, which
// it does not until the grace period passes (see core/gc).
package reflog

import (
	"fmt"
	"strings"

	"go-vcs/storage/repo"
)

// DefaultRef is the ref `go-vcs reflog` reads when none is named: the HEAD
// reflog, which records every move of the working checkout and is what a person
// reaches for after a reset or a checkout.
const DefaultRef = "HEAD"

// List returns the entries for ref newest-first (position 0 is the most recent,
// matching the `ref@{n}` numbering used in the output and in Resolve). An empty
// ref falls back to DefaultRef. A ref with no log yet returns no entries and no
// error.
func List(r *repo.Repo, ref string) ([]repo.ReflogEntry, error) {
	if ref == "" {
		ref = DefaultRef
	}
	entries, err := r.ReadReflog(ref)
	if err != nil {
		return nil, err
	}
	// AppendReflog wrote oldest-first; reverse so the newest entry is first, as
	// git shows it. The position in the returned slice is the reflog index.
	out := make([]repo.ReflogEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		out = append(out, entries[i])
	}
	return out, nil
}

// Show prints the reflog for ref (empty means DefaultRef) newest-first, one line
// per entry, in the form `ref@{n} <old> <new> <when> <reason>`. An empty reflog
// prints a short note rather than nothing, so the command is not silently blank.
func Show(r *repo.Repo, ref string) error {
	if ref == "" {
		ref = DefaultRef
	}
	entries, err := List(r, ref)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Printf("no reflog entries for %s\n", ref)
		return nil
	}
	for i, e := range entries {
		fmt.Printf("%s@{%d} %s %s %s %s\n", ref, i, short(e.OldID), short(e.NewID), formatTime(e), e.Reason)
	}
	return nil
}

// Resolve returns the commit id recorded at `ref@{n}` (newest-first, n=0 the
// most recent entry), the same numbering Show prints. An empty ref falls back to
// DefaultRef. It is the programmatic form of "copy that id out of the reflog":
// a caller can hand the result to checkout or branch without parsing the text.
func Resolve(r *repo.Repo, ref string, n int) (string, error) {
	if ref == "" {
		ref = DefaultRef
	}
	if n < 0 {
		return "", fmt.Errorf("reflog: %s@{%d}: index must not be negative", ref, n)
	}
	entries, err := List(r, ref)
	if err != nil {
		return "", err
	}
	if n >= len(entries) {
		return "", fmt.Errorf("reflog: %s@{%d}: no such entry (%d entries)", ref, n, len(entries))
	}
	// The entry's new value is where the ref pointed after the move; for a
	// deletion the new value is the zero id, so resolve to the old value in that
	// case — the commit the deletion dropped is the one worth recovering.
	e := entries[n]
	if e.NewID == repo.ZeroID {
		return e.OldID, nil
	}
	return e.NewID, nil
}

// short renders an id for display; the zero id collapses to a dash so a
// creation/deletion line reads cleanly.
func short(id string) string {
	if id == repo.ZeroID {
		return "-"
	}
	if len(id) >= 8 {
		return id[:8]
	}
	return id
}

// formatTime words the entry timestamp for the reflog line.
func formatTime(e repo.ReflogEntry) string {
	return e.Time.Format("2006-01-02 15:04:05 -0700")
}

// Refs lists the ref names that have a reflog, trimming the internal "branches/"
// prefix off branch logs so the names shown match what a person would type.
func Refs(r *repo.Repo) []string {
	refs, _ := r.ListReflogRefs()
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, strings.TrimPrefix(ref, "branches/"))
	}
	return out
}
