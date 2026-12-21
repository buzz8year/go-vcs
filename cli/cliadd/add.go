// Package cliAdd is the CLI layer for the "add" and "untrack" commands: it
// parses the argument slice and prints user-facing messages, delegating the
// actual index work to the core go-vcs/add package.
package cliadd

import (
	"errors"
	"fmt"
	"path/filepath"

	"go-vcs/core/add"
	"go-vcs/storage/repo"
)

// Run handles "add": with no files it lists what is tracked; with files it
// stages each one. A tracked file whose working copy has gone is staged for
// deletion — its row leaves the index, so the next commit records the
// removal. An unknown, missing path is an error.
func Run(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return add.PrintTrackedFiles(r)
	}
	for _, filePath := range args[1:] {
		if err := add.StagePath(r, filePath); err != nil {
			return err
		}
	}
	return nil
}

// Untrack handles "untrack": it removes the named paths' index rows, leaving
// the working files untouched. Untracked files are no longer committed,
// restored, or reported by status.
func Untrack(r *repo.Repo, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: go-vcs untrack <file> [file...]")
	}
	entries, err := add.Load(r)
	if err != nil {
		return err
	}
	remove := map[string]bool{}
	for _, filePath := range args[1:] {
		if err := r.ValidateTrackedPath(filePath); err != nil {
			return err
		}
		remove[filepath.Clean(filePath)] = true
	}
	kept := make([]add.Entry, 0, len(entries))
	for _, e := range entries {
		if remove[e.Path] {
			continue
		}
		kept = append(kept, e)
	}
	if err := add.Save(r, kept); err != nil {
		return err
	}
	for filePath := range remove {
		fmt.Printf("Untracked %q.\n", filePath)
	}
	return nil
}
