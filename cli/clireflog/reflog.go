// Package cliReflog is the CLI layer for the "reflog" command: it resolves the
// optional ref argument (HEAD or a branch name) to the stored log name and hands
// the display to the core/reflog package. It adds no logic of its own beyond
// argument handling and choosing which ref to show.
package clireflog

import (
	"go-vcs/core/reflog"
	"go-vcs/storage/repo"
)

// Run executes `go-vcs reflog [ref]`. With no argument it prints the HEAD
// reflog; with a branch name it prints that branch's reflog. The output is
// newest-first and labels each entry `ref@{n}`, so a dropped commit can be
// recovered with `go-vcs checkout <id>` (or `go-vcs branch <name> <id>`) while it
// is still protected by gc's grace period.
func Run(r *repo.Repo, args []string) error {
	ref := ""
	if len(args) > 1 {
		ref = args[1]
	}
	return reflog.Show(r, resolveRef(r, ref))
}

// resolveRef maps a user-typed ref to the name the log is stored under: HEAD (or
// empty) reads the HEAD log; a name that has a branch log reads branches/<name>
// — including a branch that has since been deleted, whose log we keep precisely
// so its dropped tip stays recoverable; anything else is passed through so an
// explicit "branches/x" also works.
func resolveRef(r *repo.Repo, ref string) string {
	if ref == "" || ref == reflog.DefaultRef {
		return reflog.DefaultRef
	}
	if entries, err := r.ReadReflog("branches/" + ref); err == nil && len(entries) > 0 {
		return "branches/" + ref
	}
	return ref
}
