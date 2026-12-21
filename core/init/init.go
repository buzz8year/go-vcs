// Package init implements the core of the "init" command, which reports the
// repository the CLI is currently operating on. The argument parsing and
// user-facing printing live in the go-vcs/cli/init package.
package init

import (
	"go-vcs/storage/repo"
)

// Describe returns the message confirming the repository that has just been
// opened. The dispatcher already opens (and thereby creates) the repository,
// so this only reports where it lives.
func Describe(r *repo.Repo) string {
	return "Initialized go-vcs repository in " + r.Dir
}
