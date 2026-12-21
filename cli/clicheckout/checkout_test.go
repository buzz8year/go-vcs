package clicheckout

import (
	"os"
	"strings"
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"
	"go-vcs/storage/repo"
)

// These tests cover only the CLI layer: argument parsing, target resolution
// (commit id vs. branch vs. -b), and the -b branch-creation validation. The
// switch semantics themselves — working-tree/index rebuild, HEAD/branch
// recording, dirty refusal, untracked preservation, commit existence — live in
// core/checkout/checkout_test.go.

func setup(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetUsername("tester"); err != nil {
		t.Fatal(err)
	}
	return r
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stageAndCommit stages the named files (already written under the working
// tree) and records a commit, returning the new commit id.
func stageAndCommit(t *testing.T, r *repo.Repo, message string, paths ...string) string {
	t.Helper()
	for _, p := range paths {
		if err := add.AppendTrackedFile(r, p); err != nil {
			t.Fatal(err)
		}
	}
	id, err := commit.Create(r, message)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUsageErrors(t *testing.T) {
	r := setup(t)
	// No target at all.
	if err := Run(r, []string{"checkout"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error with no target, got %v", err)
	}
	// More than one target.
	if err := Run(r, []string{"checkout", "a", "b"}); err == nil || !strings.Contains(err.Error(), "only one branch or commit") {
		t.Fatalf("expected 'only one' error for two targets, got %v", err)
	}
	// -b without a branch name.
	if err := Run(r, []string{"checkout", "-b"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error for '-b' with no name, got %v", err)
	}
}

func TestSwitchToMissingBranchRejected(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stageAndCommit(t, r, "first", "a.txt")
	// Not a valid commit id and not a known branch.
	if err := Run(r, []string{"checkout", "nope"}); err == nil || !strings.Contains(err.Error(), "invalid reference") {
		t.Fatalf("expected 'invalid reference' for a missing branch, got %v", err)
	}
}

func TestSwitchToInvalidCommitRejected(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stageAndCommit(t, r, "first", "a.txt")
	// Well-formed hex id, but no such commit exists.
	if err := Run(r, []string{"checkout", "0000000000000000000000000000000000000000"}); err == nil || !strings.Contains(err.Error(), "not a commit") {
		t.Fatalf("expected 'not a commit' for an absent commit, got %v", err)
	}
	// Malformed id (not a valid hex id) falls through to the branch path and
	// is rejected as an invalid reference.
	if err := Run(r, []string{"checkout", "deadbeefcafe"}); err == nil || !strings.Contains(err.Error(), "invalid reference") {
		t.Fatalf("expected 'invalid reference' for a malformed id, got %v", err)
	}
}

func TestCheckoutNewBranchDuplicateRejected(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	stageAndCommit(t, r, "first", "a.txt")
	if err := Run(r, []string{"checkout", "-b", "feature"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"checkout", "-b", "feature"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected 'already exists' error, got %v", err)
	}
}

func TestCheckoutNewBranchWithoutCommitsRejected(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"checkout", "-b", "feature"}); err == nil || !strings.Contains(err.Error(), "doesn't point at any commits") {
		t.Fatalf("expected an error when no commit exists yet, got %v", err)
	}
}

// TestCheckoutNewBranch checks the -b wiring: it creates the branch at the
// current commit and switches to it. The subsequent switch is exercised in
// detail by core/checkout; here we only assert the branch was created and is
// current.
func TestCheckoutNewBranch(t *testing.T) {
	r := setup(t)
	write(t, "a.txt", "A")
	id := stageAndCommit(t, r, "first", "a.txt")

	if err := Run(r, []string{"checkout", "-b", "feature"}); err != nil {
		t.Fatal(err)
	}
	tip, err := r.BranchTip("feature")
	if err != nil {
		t.Fatal(err)
	}
	if tip != id {
		t.Fatalf("feature tip=%q want %q", tip, id)
	}
	branch, err := r.Branch()
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feature" {
		t.Fatalf("branch=%q, want feature", branch)
	}
}
