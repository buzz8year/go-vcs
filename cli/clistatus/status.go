// Package clistatus is the CLI layer for the "status" command: it delegates
// the actual status computation and printing to the core go-vcs/core/status
// package. "status" takes no flags; extra args are ignored as before.
package clistatus

import (
	"go-vcs/core/status"
	"go-vcs/storage/repo"
)

// Run handles "status": prints the branch, the current commit, and the
// staged / unstaged changes grouped for readability.
func Run(r *repo.Repo, args []string) error {
	return status.Run(r)
}
