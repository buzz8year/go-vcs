// Package cliDiff is the CLI layer for the "diff" command: it parses the
// argument slice (the --worktree / -w flag and the unknown-option check) and
// delegates the actual diff computation and printing to the core go-vcs/diff
// package.
package clidiff

import (
	"fmt"

	"go-vcs/core/diff"
	"go-vcs/storage/repo"
)

// Run handles "diff". With no flags it compares the staged index against the
// base commit (including staged deletions). With --worktree (or -w) it
// compares the working tree against the staged index.
func Run(r *repo.Repo, args []string) error {
	worktree := false
	if len(args) > 1 {
		switch args[1] {
		case "--worktree", "-w":
			worktree = true
		default:
			return fmt.Errorf("unknown option %q: usage: go-vcs diff [--worktree]", args[1])
		}
	}
	return diff.Run(r, worktree)
}
