package clistatus

import (
	"io"
	"os"
	"strings"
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
	if err := r.SetUsername("tester"); err != nil {
		t.Fatal(err)
	}
	return r
}

// capture runs fn with stdout redirected and returns what it printed.
func capture(t *testing.T, fn func() error) string {
	t.Helper()
	old := os.Stdout
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = write
	runErr := fn()
	os.Stdout = old
	write.Close()
	out, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("Run returned error: %v", runErr)
	}
	return string(out)
}

// TestRunDelegatesToCore checks the wrapper prints core status output. The
// staged/unstaged classification itself is covered in go-vcs/core/status.
func TestRunDelegatesToCore(t *testing.T) {
	r := setup(t)
	out := capture(t, func() error { return Run(r, nil) })
	if !strings.Contains(out, "On branch master") {
		t.Errorf("output missing branch line: %q", out)
	}
	if !strings.Contains(out, "No commits yet") {
		t.Errorf("output missing 'No commits yet': %q", out)
	}
}
