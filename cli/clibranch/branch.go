// Package cliBranch is the CLI layer for the "branch" command: it parses the
// argument slice and routes to the core go-vcs/branch operations.
package clibranch

import (
	"errors"
	"go-vcs/core/branch"
	"go-vcs/storage/repo"
)

// Run handles "branch" (list), "branch <name>" (create at the current
// commit), and "branch -d <name>" (delete).
func Run(r *repo.Repo, args []string) error {
	switch {
	case len(args) == 1:
		return branch.List(r)
	case len(args) == 2 && args[1] == "-d":
		return errors.New("usage: go-vcs branch -d <name>")
	case len(args) == 3 && args[1] == "-d":
		return branch.Delete(r, args[2])
	case len(args) == 2:
		return branch.Create(r, args[1])
	default:
		return errors.New(`usage: go-vcs branch | branch <name> | branch -d <name>`)
	}
}
