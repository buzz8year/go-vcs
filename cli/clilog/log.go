// Package cliLog is the CLI layer for the "log" command: it parses the
// argument slice and prints the commit history, delegating the actual log
// reading to the core go-vcs/log package.
package clilog

import (
	"fmt"

	"go-vcs/core/log"
	"go-vcs/storage/repo"
)

// Run handles the "log" command by printing the history that starts at the
// commit HEAD points at, newest first. When HEAD is empty it prints the
// whole log file, matching the flat-history behaviour of pre-branch builds.
func Run(r *repo.Repo, args []string) error {
	head, err := r.HEAD()
	if err != nil {
		return err
	}
	if head == "" {
		return log.PrintAll(r)
	}
	history, err := log.History(r, head)
	if err != nil {
		return err
	}
	for _, e := range history {
		fmt.Printf("commit %s\n", e.CommitID)
		for _, p := range e.Parents {
			fmt.Printf("    Parent: %s\n", p)
		}
		if e.Author != "" {
			fmt.Printf("    Author: %s\n", e.Author)
		}
		fmt.Printf("    Message: %s\n\n", e.Message)
	}
	return nil
}
