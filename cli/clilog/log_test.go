package clilog

import (
	"testing"

	"go-vcs/core/log"
	"go-vcs/storage/repo"
)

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

// TestRunOnEmptyRepo covers the head=="" branch that delegates to PrintAll.
func TestRunOnEmptyRepo(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"log"}); err != nil {
		t.Fatal(err)
	}
}

// TestRunAfterCommit exercises the history-printing branch.
func TestRunAfterCommit(t *testing.T) {
	r := setup(t)
	if err := log.Append(r, "root0001", "", "first commit"); err != nil {
		t.Fatal(err)
	}
	if err := log.Append(r, "tip00002", "root0001", "second commit"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetHEAD("tip00002"); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"log"}); err != nil {
		t.Fatal(err)
	}
}
