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
	"time"

	"go-vcs/core/gc"
	"go-vcs/storage/repo"
)

// Run executes `go-vcs gc [flags]`. It reclaims commits, loose objects and log
// lines that no branch, HEAD, or staged index entry can reach. A commit dropped
// by a reset or a deleted branch is still named by its ref's reflog, so gc keeps
// it while that entry is younger than --grace (default 90 days) and it stays
// recoverable with `go-vcs reflog` and `go-vcs checkout <id>`; past the grace
// period gc collects it and prunes any reflog entry that names a collected
// commit, so `go-vcs reflog` never lists an id that no longer resolves. With
// --dry-run it prints the plan (including the entries that would be pruned)
// without deleting or rewriting anything; with --verbose it lists the removed ids.
func Run(r *repo.Repo, args []string) error {
	flags := args
	if len(flags) > 0 {
		flags = flags[1:] // drop the verb; the dispatcher has already routed on it
	}
	var dryRun, verbose bool
	var grace float64
	fs := flag.NewFlagSet("gc", flag.ContinueOnError)
	fs.SetOutput(new(strings.Builder))
	fs.BoolVar(&dryRun, "dry-run", false, "print what would be removed without removing it")
	fs.BoolVar(&verbose, "verbose", false, "list the specific ids removed")
	fs.Float64Var(&grace, "grace", gc.DefaultGrace.Hours()/24, "days a reflog-named commit is kept before gc collects it (0 to collect now)")
	fs.Float64Var(&grace, "G", gc.DefaultGrace.Hours()/24, "shorthand for --grace")
	fs.BoolVar(&dryRun, "n", false, "shorthand for --dry-run")
	fs.BoolVar(&verbose, "v", false, "shorthand for --verbose")
	if err := fs.Parse(flags); err != nil {
		return fmt.Errorf("gc: %w", err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("gc: unexpected argument %q", fs.Arg(0))
	}

	// Honour --grace only when the user actually set it (either spelling), so an
	// explicit `--grace 0` means "collect now" and is not confused with "not
	// given", which keeps the default grace period. fs.Visit reports just the
	// flags that were set on the command line.
	duration := gc.DefaultGrace
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "grace" || f.Name == "G" {
			duration = time.Duration(grace * float64(24*time.Hour))
		}
	})

	res, err := gc.Run(r, gc.Options{DryRun: dryRun, Verbose: verbose, Grace: duration})
	if err != nil {
		return err
	}
	report(res, dryRun, verbose)
	return nil
}

// report prints the gc summary. dryRun switches the wording from "removed" to
// "would remove"; verbose adds the specific ids for each category.
func report(res gc.Result, dryRun, verbose bool) {
	verb := "removed"
	if dryRun {
		verb = "would remove"
	}
	fmt.Printf("GC summary: %d commit(s) reachable, %d object(s) kept.\n", res.ReachableCommits, res.KeptObjects)
	fmt.Printf("gc %s %d loose object(s), %d log line(s); repacked %d pack(s), dropped %d pack(s), removed %d legacy dir(s).\n",
		verb, len(res.RemovedLoose), len(res.RemovedLines), res.RepackedPacks, res.DroppedPacks, len(res.RemovedLegacy))
	if len(res.DanglingRefs) > 0 {
		fmt.Printf("  dangling refs kept (branch/HEAD names pointing at a missing commit): %s\n", strings.Join(res.DanglingRefs, ", "))
	}
	if len(res.ReflogKept) > 0 {
		fmt.Printf("  kept by reflog (unreachable now, still recoverable within the grace period): %d commit(s)\n", len(res.ReflogKept))
	}
	if res.ReflogPruned > 0 {
		tense := "pruned"
		if dryRun {
			tense = "would prune"
		}
		fmt.Printf("  %s %d reflog entries whose commits were collected (their ids no longer resolve).\n",
			tense, res.ReflogPruned)
	}
	if verbose {
		for _, path := range res.RemovedLoose {
			fmt.Printf("  loose object %s\n", path)
		}
		for _, id := range res.RemovedLines {
			fmt.Printf("  log line %s…\n", short(id))
		}
		for _, id := range res.ReflogKept {
			fmt.Printf("  reflog-kept commit %s…\n", short(id))
		}
	}
}

// short returns the leading characters of an id for a verbose line.
func short(id string) string {
	if len(id) >= 12 {
		return id[:12]
	}
	return id
}
