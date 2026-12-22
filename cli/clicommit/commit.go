// Package cliCommit is the CLI layer for the "commit" command: it parses the
// argument slice (flags and message), orchestrates the commit — resolving the
// base commit, the parent list, and the amend/merge cases — and delegates the
// actual commit-object creation to the core go-vcs/commit package, then
// advances HEAD and the current branch tip.
package clicommit

import (
	"errors"
	"fmt"
	"strings"

	"go-vcs/core/commit"
	"go-vcs/core/log"
	"go-vcs/storage/repo"
)

// Run handles "commit". With no flags it records the staged index as a new
// commit on the current branch, with the previous tip as parent when history
// already exists. --amend rewrites the last commit (keeping its parents);
// --parents <list> sets explicit parents, used for merge commits.
func Run(r *repo.Repo, args []string) error {
	amend := false
	var parents []string
	// args[0] is the verb ("commit"); everything after is flags or message.
	// parseMessage skips args[0], so we keep the verb in place for message words.
	msgArgs := []string{args[0]}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--amend":
			amend = true
		case "--parents":
			if i+1 < len(args) {
				parents = strings.Fields(args[i+1])
				i++
			}
		default:
			msgArgs = append(msgArgs, args[i])
		}
	}

	message, err := parseMessage(msgArgs)
	if err != nil {
		return err
	}

	baseID := commit.BaseCommitID(r)
	var commitID string

	switch {
	case len(parents) > 0:
		commitID, err = commit.Run(r, baseID, message, parents)
	case amend:
		if baseID == "" {
			return errors.New("cannot amend: no commit to amend")
		}
		entry, found, findErr := log.Find(r, baseID)
		if findErr != nil {
			return findErr
		}
		if !found {
			return errors.New("cannot amend: current commit not found in log")
		}
		commitID, err = commit.Run(r, baseID, message, entry.Parents)
	case baseID == "":
		commitID, err = commit.Run(r, "", message, nil)
	default:
		commitID, err = commit.Run(r, baseID, message, []string{baseID})
	}
	if err != nil {
		return err
	}

	// No-op: the staged tree is identical to the base commit, so commit.Run
	// returned the existing id. Leave HEAD and the log untouched.
	if commitID == baseID {
		fmt.Println("nothing to commit (the staged index matches the base commit)")
		return nil
	}
	// Record this commit's message in the reflog for both HEAD and the branch, so
	// the tip being replaced stays named until gc's grace period passes.
	reason := "commit: " + message
	if amend {
		reason = "commit (amend): " + message
	}
	if err := r.SetHEADReason(commitID, reason); err != nil {
		return err
	}
	branch, err := r.Branch()
	if err != nil {
		return err
	}
	if branch != "" && branch != repo.DetachedBranch {
		return r.SetBranchTipReason(branch, commitID, reason)
	}
	return nil
}

// parseMessage builds the commit message from the command arguments. If -m is
// present the message is everything after it; otherwise the non-flag words
// after the verb are joined, so "commit init project" means "init project" and
// not an accidental subcommand like "commit init". Newlines are rejected so one
// commit stays one log line.
func parseMessage(args []string) (string, error) {
	// -m takes everything after it as the message (git joins multiple args).
	for i := 1; i < len(args); i++ {
		if args[i] == "-m" {
			if i+1 >= len(args) {
				return "", errors.New(`commit -m requires a message: go-vcs commit -m "message"`)
			}
			return validateMessage(strings.Join(args[i+1:], " "))
		}
	}
	// No -m: join the remaining words, mirroring "commit init".
	message := strings.Join(args[1:], " ")
	return validateMessage(message)
}

// validateMessage rejects empty/whitespace-only and newline-containing
// messages so one commit stays one log line.
func validateMessage(message string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New(`commit message is empty: go-vcs commit -m "message"`)
	}
	if strings.ContainsAny(message, "\r\n") {
		return "", errors.New("commit message cannot contain newlines (the log keeps one commit per line)")
	}
	return message, nil
}
