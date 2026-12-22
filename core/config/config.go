// Package config implements the "config" command's domain logic: reading and
// writing the author identity — name and email — stored in the repository
// config file, and validating it before it is saved. The underlying key/value
// storage lives in the repo package.
package config

import (
	"errors"
	"fmt"
	"strings"

	"go-vcs/storage/repo"
)

// ValidateName reports an error when name is empty once trimmed: an author name
// is mandatory.
func ValidateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("author name is mandatory")
	}
	return nil
}

// ValidateEmail reports an error when email is empty or not a plausible address:
// an author email is mandatory. It checks only the shape (local@domain.tld),
// not that the mailbox exists.
func ValidateEmail(email string) error {
	e := strings.TrimSpace(email)
	if e == "" {
		return errors.New("author email is mandatory: go-vcs config <name> <email>")
	}
	if strings.ContainsAny(e, " \t") {
		return fmt.Errorf("invalid author email %q: contains whitespace", email)
	}
	at := strings.IndexByte(e, '@')
	if at <= 0 || at == len(e)-1 {
		return fmt.Errorf("invalid author email %q: want local@domain", email)
	}
	domain := e[at+1:]
	if !strings.Contains(domain, ".") {
		return fmt.Errorf("invalid author email %q: domain %q is missing a dot", email, domain)
	}
	return nil
}

// Set stores the author name and email after validating that both are present
// and well-formed. Both fields are mandatory; nothing is written on failure.
func Set(r *repo.Repo, name, email string) error {
	name = strings.TrimSpace(name)
	email = strings.TrimSpace(email)
	if err := ValidateName(name); err != nil {
		return err
	}
	if err := ValidateEmail(email); err != nil {
		return err
	}
	if err := r.SetUsername(name); err != nil {
		return fmt.Errorf("write name: %w", err)
	}
	if err := r.SetEmail(email); err != nil {
		return fmt.Errorf("write email: %w", err)
	}
	return nil
}

// Get returns the stored author name and email.
func Get(r *repo.Repo) (name, email string, err error) {
	name, err = r.GetUsername()
	if err != nil {
		return "", "", err
	}
	email, err = r.GetEmail()
	if err != nil {
		return "", "", err
	}
	return name, email, nil
}
