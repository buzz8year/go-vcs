// Package config implements the "config" command, which reads and writes the
// repository username. The underlying storage lives in the repo package.
package config

import (
	"fmt"
	"strings"

	"go-vcs/repo"
)

// Run handles the "config" command: with an argument it sets the username,
// otherwise it prints the current one. args[0] is the command name; an optional
// args[1] carries the username to store.
func Run(r *repo.Repo, args []string) error {
	if len(args) > 1 && args[1] != "" {
		name := strings.TrimSpace(args[1])
		if name == "" {
			return fmt.Errorf("username must not be empty")
		}
		// The username is stored on a single line and read back as the value
		// after the first "=", so embedded newlines would corrupt the config.
		if strings.ContainsAny(name, "\n\r") {
			return fmt.Errorf("username must not contain newlines")
		}
		if err := r.SetUsername(name); err != nil {
			return err
		}
	}
	username, err := r.GetUsername()
	if err != nil {
		return err
	}
	fmt.Println("The username is " + username + ".")
	return nil
}
