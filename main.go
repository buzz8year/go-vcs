// go-vcs is a small educational version-control system. Repository state lives
// in a "vcs" directory, discovered from the current working directory upward
// (like git discovers an enclosing .git).
package main

import (
	"fmt"
	"os"
	"time"

	"go-vcs/command"
	"go-vcs/repo"
)

// version is reported by --version.
const version = "0.1.0"

// lockTimeout is how long a command waits for another process's lock
// before giving up.
const lockTimeout = 5 * time.Second

// Exit codes: 0 success, 1 runtime error, 2 usage error.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	os.Exit(run())
}

func run() int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitError
	}

	args := os.Args[1:]
	if len(args) < 1 {
		command.PrintAll()
		return exitOK
	}

	switch args[0] {
	case "-h", "--help", "help":
		command.PrintAll()
		return exitOK
	case "-V", "--version":
		fmt.Println("go-vcs " + version)
		return exitOK
	}

	dir := repo.Discover(cwd)
	if dir == "" {
		dir = cwd
	}
	r, err := repo.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitError
	}

	// Run from the repository root so tracked paths are always relative to
	// it, whether the command started in the root or a subdirectory.
	if err := os.Chdir(r.Root()); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitError
	}

	// Take the mandatory lock around every command so two go-vcs processes
	// cannot interleave commits, branch updates, or index writes. The kernel
	// enforces mutual exclusion via flock; the state directory is additionally
	// set read-only so non-go-vcs processes cannot create or remove files
	// inside it while the lock is held.
	if err := r.Lock(lockTimeout); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitError
	}
	defer r.Unlock()

	idx := command.GetIndex(args[0])
	if idx == -1 {
		fmt.Fprintln(os.Stderr, "No such command: "+args[0])
		return exitUsage
	}

	if err := r.WithWritable(func() error {
		return command.Get(idx).Handler(r, args)
	}); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return exitError
	}
	return exitOK
}
