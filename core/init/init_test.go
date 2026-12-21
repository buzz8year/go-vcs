package init

import (
	"strings"
	"testing"

	"go-vcs/storage/repo"
)

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := Describe(r)
	if !strings.Contains(got, r.Dir) {
		t.Fatalf("Describe should report the repository directory, got %q", got)
	}
}
