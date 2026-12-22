package cliconfig

import (
	"strings"
	"testing"

	"go-vcs/storage/repo"
)

func newRepo(t *testing.T) *repo.Repo {
	t.Helper()
	r, err := repo.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunSetsNameAndEmail(t *testing.T) {
	r := newRepo(t)
	if err := Run(r, []string{"config", "Jane Doe", "jane@example.com"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "Jane Doe" {
		t.Fatalf("username = %q, want Jane Doe", u)
	}
	if e, _ := r.GetEmail(); e != "jane@example.com" {
		t.Fatalf("email = %q, want jane@example.com", e)
	}
}

func TestRunRequestsMissingEmail(t *testing.T) {
	r := newRepo(t)
	err := Run(r, []string{"config", "Jane Doe"})
	if err == nil {
		t.Fatal("expected an error when the email is missing")
	}
	if !strings.Contains(err.Error(), "email") {
		t.Fatalf("error should request an email, got %q", err)
	}
	// Nothing must be stored on failure.
	if u, _ := r.GetUsername(); u != "" {
		t.Fatalf("username should not be stored on failure, got %q", u)
	}
	if e, _ := r.GetEmail(); e != "" {
		t.Fatalf("email should not be stored on failure, got %q", e)
	}
}

func TestRunRejectsInvalidEmail(t *testing.T) {
	r := newRepo(t)
	for _, bad := range []string{"", "noatsign", "a@", "@b.com", "a@b", "a b@c.com"} {
		if err := Run(r, []string{"config", "Jane Doe", bad}); err == nil {
			t.Fatalf("email %q was accepted, want rejection", bad)
		}
	}
}

func TestRunRejectsEmptyName(t *testing.T) {
	r := newRepo(t)
	if err := Run(r, []string{"config", "   ", "jane@example.com"}); err == nil {
		t.Fatal("expected an error when the name is empty")
	}
}

func TestRunPrintsCurrent(t *testing.T) {
	r := newRepo(t)
	if err := Run(r, []string{"config", "Jane Doe", "jane@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"config"}); err != nil {
		t.Fatal(err)
	}
}
