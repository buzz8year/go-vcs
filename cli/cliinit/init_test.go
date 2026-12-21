package cliinit

import (
	"testing"

	"go-vcs/storage/repo"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(r, []string{"init"}); err != nil {
		t.Fatal(err)
	}
}
