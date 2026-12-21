// Package cligc is the CLI layer for the gc command. It parses the gc flags,
// delegates the reclamation to the core/gc package, and reports what was (or
// would be) removed. The reachability walk, the object sweep and the log rewrite
// all live in core/gc; this layer only turns flags into Options and a Result into
// text a person can read.
package cligc

import (
	"flag"
	"fmt"
	"strings"

	"go-vcs/core/gc"
	"go-vcs/storage/repo"
)

// Run executes `go-vcs gc [flags]`. It reclaims commits, objects and log lines
// that no branch, HEAD, or staged index entry can reach, freeing the storage a
// deleted branch left behind. With --dry-run it prints the plan without deleting
// anything; with --verbose it lists the specific ids removed.
func Run(r *repo.Repo, args []string) error {
	// args[0] is the verb name (the dispatcher passes the full os.Args[1:]);
	// only the tokens after it are gc's own flags.
	flags := args
	if len(flags) > 0 {
		flags = flags[1:]
	}
	fs := flag.NewFlagSet("gc", flag.ContinueOnError)
	fs.SetOutput(new(strings.Builder)) // gc reports its own errors; keep flag quiet
	dryRun := fs.Bool("dry-run", false, "report what would be removed without deleting it")
	verbose := fs.Bool("verbose", false, "list the specific ids removed")
	fs.BoolVar(dryRun, "n", false, "shorthand for --dry-run")
	fs.BoolVar(verbose, "v", false, "shorthand for --verbose")
	if err := fs.Parse(flags); err != nil {
		return fmt.Errorf("gc: %w", err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("gc: unexpected argument %q", fs.Arg(0))
	}

	res, err := gc.Run(r, gc.Options{DryRun: *dryRun, Verbose: *verbose})
	if err != nil {
		return err
	}

	verb := "removed"
	if *dryRun {
		verb = "would remove"
	}
	fmt.Printf("gc: %d commit(s) reachable, %d object(s) kept\n", res.ReachableCommits, res.KeptObjects)
	fmt.Printf("gc: %s %d loose object(s), %d log line(s)",
		verb, len(res.RemovedLoose), len(res.RemovedLines))
	if res.RepackedPacks > 0 || res.DroppedPacks > 0 {
		fmt.Printf(", %d pack(s) repacked, %d pack(s) dropped", res.RepackedPacks, res.DroppedPacks)
	}
	fmt.Println()
	if len(res.RemovedLegacy) > 0 {
		fmt.Printf("gc: %s %d legacy commit director(y/ies)\n", verb, len(res.RemovedLegacy))
	}
	if len(res.DanglingRefs) > 0 {
		fmt.Printf("gc: kept %d dangling reference(s): %s\n",
			len(res.DanglingRefs), strings.Join(res.DanglingRefs, ", "))
	}
	if len(res.RemovedLoose) == 0 && len(res.RemovedLines) == 0 &&
		res.RepackedPacks == 0 && res.DroppedPacks == 0 && len(res.RemovedLegacy) == 0 {
		fmt.Println("gc: nothing to collect")
	}
	if *verbose {
		printIDs("loose objects", res.RemovedLoose)
		printIDs("log commits", res.RemovedLines)
		printIDs("legacy commits", res.RemovedLegacy)
	}
	return nil
}

// printIDs lists a sorted slice of ids under a heading when it is non-empty.
func printIDs(label string, ids []string) {
	if len(ids) == 0 {
		return
	}
	fmt.Printf("gc: %s %s\n", label, strings.Join(ids, " "))
}
