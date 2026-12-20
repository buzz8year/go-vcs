// Package command defines the command registry used by the go-vcs CLI
// dispatcher.
package command

import (
	"fmt"

	"go-vcs/command/add"
	"go-vcs/command/branch"
	"go-vcs/command/checkout"
	"go-vcs/command/commit"
	"go-vcs/command/config"
	"go-vcs/command/diff"
	initcmd "go-vcs/command/init"
	logcmd "go-vcs/command/log"
	"go-vcs/command/merge"
	"go-vcs/command/reset"
	"go-vcs/command/revert"
	"go-vcs/command/status"
	"go-vcs/repo"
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
	{Name: "init", Description: "Create a repository in the current directory.", Handler: initcmd.Run},
	{Name: "config", Description: "Get and set a username.", Handler: config.Run},
	{Name: "add", Description: "Stage file content in the index; a missing file stages a deletion.", Handler: add.Run},
	{Name: "untrack", Description: "Stop tracking a file (the file stays on disk).", Handler: add.Untrack},
	{Name: "commit", Description: "Snapshot the staged index as a new commit.", Handler: commit.Handle},
	{Name: "status", Description: "Show branch, staged changes, and unstaged changes.", Handler: status.Run},
	{Name: "log", Description: "Show commit history from HEAD.", Handler: logcmd.Run},
	{Name: "checkout", Description: "Switch to a branch or commit (checkout -b creates a branch).", Handler: checkout.Run},
	{Name: "branch", Description: "List, create, or delete branches.", Handler: branch.Run},
	{Name: "merge", Description: "Merge a branch or commit into the current one.", Handler: merge.Run},
	{Name: "reset", Description: "Undo commits by moving the branch back (--soft/--mixed/--hard).", Handler: reset.Run},
	{Name: "revert", Description: "Undo a commit by writing a new commit that inverts it.", Handler: revert.Run},
	{Name: "diff", Description: "Show staged changes (diff --worktree: working vs staged).", Handler: diff.Run},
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
