// Package init implements the "init" command, which reports the repository the
// CLI is currently operating on.
package init

import (
	"fmt"

	"go-vcs/repo"
)

// Run handles the "init" command. The dispatcher already opens the repository,
// so this confirms where it lives.
func Run(r *repo.Repo, args []string) error {
	fmt.Printf("Initialized go-vcs repository in %s\n", r.Dir)
	return nil
}
