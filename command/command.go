// Package command defines the command registry used by the go-vcs CLI
// dispatcher.
package command

import (
	"fmt"

	"go-vcs/cli/cliadd"
	"go-vcs/cli/clibranch"
	"go-vcs/cli/clicheckout"
	"go-vcs/cli/clicommit"
	"go-vcs/cli/cliconfig"
	"go-vcs/cli/clidiff"
	"go-vcs/cli/cligc"
	"go-vcs/cli/cliinit"
	"go-vcs/cli/clilog"
	"go-vcs/cli/climerge"
	"go-vcs/cli/clireflog"
	"go-vcs/cli/clireset"
	"go-vcs/cli/clirevert"
	"go-vcs/cli/clistatus"
	"go-vcs/storage/repo"
)

// Command is a single CLI verb. Handler receives the repository and the full
// argument slice (including the command name at args[0]) and returns an error
// that the dispatcher reports to the user.
type Command struct {
	Name        string
	Description string
	Handler     func(r *repo.Repo, args []string) error
}

// commands is the ordered list of available commands.
var commands = []Command{
	{Name: "init", Description: "Create a repository in the current directory.", Handler: cliinit.Run},
	{Name: "config", Description: "Get and set a username.", Handler: cliconfig.Run},
	{Name: "add", Description: "Stage file content in the index; a missing file stages a deletion.", Handler: cliadd.Run},
	{Name: "untrack", Description: "Stop tracking a file (the file stays on disk).", Handler: cliadd.Untrack},
	{Name: "commit", Description: "Snapshot the staged index as a new commit.", Handler: clicommit.Run},
	{Name: "status", Description: "Show branch, staged changes, and unstaged changes.", Handler: clistatus.Run},
	{Name: "log", Description: "Show commit history from HEAD.", Handler: clilog.Run},
	{Name: "checkout", Description: "Switch to a branch or commit (checkout -b creates a branch).", Handler: clicheckout.Run},
	{Name: "branch", Description: "List, create, or delete branches.", Handler: clibranch.Run},
	{Name: "merge", Description: "Merge a branch or commit into the current one.", Handler: climerge.Run},
	{Name: "reset", Description: "Undo commits by moving the branch back (--soft/--mixed/--hard).", Handler: clireset.Run},
	{Name: "revert", Description: "Undo a commit by writing a new commit that inverts it (-m <n> selects a parent for merges).", Handler: clirevert.Run},
	{Name: "diff", Description: "Show staged changes (diff --worktree: working vs staged).", Handler: clidiff.Run},
	{Name: "gc", Description: "Reclaim commits and objects no branch, HEAD, or the index can reach.", Handler: cligc.Run},
	{Name: "reflog", Description: "Show the history of ref changes (recover a dropped commit).", Handler: clireflog.Run},
}

// Get returns the command at index i.
func Get(i int) Command {
	return commands[i]
}

// GetIndex returns the index of the named command, or -1 if it does not exist.
func GetIndex(name string) int {
	for i, c := range commands {
		if c.Name == name {
			return i
		}
	}
	return -1
}

// PrintAll prints the available commands and usage.
func PrintAll() {
	fmt.Println("These are go-vcs commands:")
	for _, c := range commands {
		fmt.Printf("  %-10s %s\n", c.Name, c.Description)
	}
	fmt.Println()
	fmt.Println("usage: go-vcs <command> [arguments]")
	fmt.Println("Run 'go-vcs help <command>' for details on a command.")
}
