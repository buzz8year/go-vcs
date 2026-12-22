package cliconfig

import (
	"fmt"
	"strings"

	"go-vcs/core/config"
	"go-vcs/storage/repo"
)

// Run handles the "config" command, which stores the author identity — name and
// email — used on commits. args[0] is the command name; args[1] and args[2]
// carry the mandatory name and email: `go-vcs config <name> <email>`. With no
// further arguments it prints the current identity, and with only a name it
// requests the missing email rather than saving.
func Run(r *repo.Repo, args []string) error {
	switch len(args) {
	case 1:
		name, email, err := config.Get(r)
		if err != nil {
			return fmt.Errorf("read config: %w", err)
		}
		fmt.Printf("name=%s\nemail=%s\n", name, email)
		return nil
	case 2:
		// A name without an email: the email is mandatory, so request it and
		// store nothing.
		return fmt.Errorf("author email is mandatory: go-vcs config %s <email>", args[1])
	case 3:
		if err := config.Set(r, args[1], args[2]); err != nil {
			return err
		}
		fmt.Printf("set author: %s <%s>\n", strings.TrimSpace(args[1]), strings.TrimSpace(args[2]))
		return nil
	default:
		return fmt.Errorf("usage: go-vcs config <name> <email>")
	}
}
