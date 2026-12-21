// Package cliInit is the CLI layer for the "init" command: it parses the
// argument slice and prints the user-facing message, delegating the actual
// reporting to the core go-vcs/init package.
package cliinit

import (
	"fmt"

	initcore "go-vcs/core/init"
	"go-vcs/storage/repo"
)

// Run handles "init". The dispatcher already opens the repository, so this
// confirms where it lives.
func Run(r *repo.Repo, args []string) error {
	fmt.Println(initcore.Describe(r))
	return nil
}
