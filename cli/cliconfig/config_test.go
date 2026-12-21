package cliconfig

import (
	"testing"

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
	return r
}

func TestRunSetThenGet(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"config", "Bob Smith"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "Bob Smith" {
		t.Fatalf("username=%q", u)
	}
	// No argument prints the current username without changing it.
	if err := Run(r, []string{"config"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "Bob Smith" {
		t.Fatalf("username changed unexpectedly: %q", u)
	}
}

func TestRunRejectsInvalidUsername(t *testing.T) {
	r := setup(t)
	if err := Run(r, []string{"config", "bad\nname"}); err == nil {
		t.Error("expected error for username containing a newline")
	}
	if err := Run(r, []string{"config", "   "}); err == nil {
		t.Error("expected error for whitespace-only username")
	}
}
