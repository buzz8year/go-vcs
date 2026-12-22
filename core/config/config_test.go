package config

import (
	"testing"

	"go-vcs/storage/repo"
)

func TestValidateName(t *testing.T) {
	if err := ValidateName("Jane Doe"); err != nil {
		t.Fatalf("valid name rejected: %v", err)
	}
	for _, bad := range []string{"", "   ", "\t"} {
		if err := ValidateName(bad); err == nil {
			t.Fatalf("empty name %q accepted, want error", bad)
		}
	}
}

func TestValidateEmail(t *testing.T) {
	for _, ok := range []string{"jane@example.com", "a@b.co"} {
		if err := ValidateEmail(ok); err != nil {
			t.Fatalf("valid email %q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "noatsign", "a@", "@b.com", "a@b", "a b@c.com"} {
		if err := ValidateEmail(bad); err == nil {
			t.Fatalf("invalid email %q accepted, want error", bad)
		}
	}
}

func TestSetGet(t *testing.T) {
	r, err := repo.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := Set(r, "  Jane Doe  ", " jane@example.com "); err != nil {
		t.Fatal(err)
	}
	name, email, err := Get(r)
	if err != nil {
		t.Fatal(err)
	}
	if name != "Jane Doe" || email != "jane@example.com" {
		t.Fatalf("got name=%q email=%q, want trimmed Jane Doe / jane@example.com", name, email)
	}
}

func TestSetRejectsAndWritesNothing(t *testing.T) {
	r, err := repo.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := Set(r, "Jane Doe", "not-an-email"); err == nil {
		t.Fatal("expected error for invalid email")
	}
	name, email, _ := Get(r)
	if name != "" || email != "" {
		t.Fatalf("nothing should be stored on failure, got name=%q email=%q", name, email)
	}
}
