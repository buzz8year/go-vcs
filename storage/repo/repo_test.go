package repo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCreatesState(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ConfigFile, IndexFile, LogFile, HEADFile} {
		if _, err := os.Stat(r.Path(name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(r.CommitDir); err != nil {
		t.Fatalf("missing commits dir: %v", err)
	}
}

func TestUsernameRoundTrip(t *testing.T) {
	r, _ := Open(t.TempDir())
	if u, _ := r.GetUsername(); u != "" {
		t.Fatalf("expected empty username, got %q", u)
	}
	if err := r.SetUsername("Jane Doe"); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "Jane Doe" {
		t.Fatalf("got %q", u)
	}
}

func TestHEADRoundTrip(t *testing.T) {
	r, _ := Open(t.TempDir())
	if h, _ := r.HEAD(); h != "" {
		t.Fatalf("expected empty HEAD, got %q", h)
	}
	if err := r.SetHEAD("abc123"); err != nil {
		t.Fatal(err)
	}
	if h, _ := r.HEAD(); h != "abc123" {
		t.Fatalf("got %q", h)
	}
}

func TestValidateTrackedPath(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ok := []string{"a.txt", "src/b.txt", "./a.txt", "a/../b"}
	for _, p := range ok {
		if err := r.ValidateTrackedPath(p); err != nil {
			t.Errorf("ValidateTrackedPath(%q) = %v, want nil", p, err)
		}
	}
	bad := []string{"", "/etc/passwd", "../escape", "a/../../escape"}
	for _, p := range bad {
		if err := r.ValidateTrackedPath(p); err == nil {
			t.Errorf("ValidateTrackedPath(%q) = nil, want error", p)
		}
	}
}

func TestCommitPathConfinesValidatedPaths(t *testing.T) {
	r, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef01234567"
	// A validated, relative tracked path must resolve inside the commit dir.
	for _, p := range []string{"a.txt", "src/b.txt"} {
		got := r.CommitPath(id, p)
		want := filepath.Join(r.CommitDir, id, filepath.Clean(p))
		if got != want {
			t.Errorf("CommitPath(%q) = %q, want %q", p, got, want)
		}
		if !strings.HasPrefix(got, filepath.Join(r.CommitDir, id)) {
			t.Errorf("CommitPath(%q) escaped the commit dir: %s", p, got)
		}
	}
}

func TestDiscoverWalksUp(t *testing.T) {
	root := t.TempDir()
	if _, err := Open(root); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Discover(sub); got != root {
		t.Fatalf("expected %s, got %s", root, got)
	}
}

func TestBranchDefault(t *testing.T) {
	r, _ := Open(t.TempDir())
	b, err := r.Branch()
	if err != nil || b != DefaultBranch {
		t.Fatalf("Branch=%q,%v, want %q with no error", b, err, DefaultBranch)
	}
}

func TestBranchRoundTripAndTips(t *testing.T) {
	r, _ := Open(t.TempDir())
	if err := r.SetBranch("feature"); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.Branch(); b != "feature" {
		t.Fatalf("Branch=%q, want feature", b)
	}
	if err := r.SetBranchTip("feature", "abc"); err != nil {
		t.Fatal(err)
	}
	tip, err := r.BranchTip("feature")
	if err != nil || tip != "abc" {
		t.Fatalf("BranchTip=%q,%v want abc", tip, err)
	}
	if tip, _ := r.BranchTip("nope"); tip != "" {
		t.Fatalf("missing branch tip=%q, want empty", tip)
	}
	names, err := r.BranchNames()
	if err != nil || len(names) != 1 || names[0] != "feature" {
		t.Fatalf("BranchNames=%v,%v", names, err)
	}
	// Detached is a reserved name and cannot be created as a branch.
	if err := r.SetBranchTip(DetachedBranch, "x"); err == nil {
		t.Fatal("expected error creating a branch named detached")
	}
	if err := r.SetBranchTip("bad name", "x"); err == nil {
		t.Fatal("expected error for branch name with a space")
	}
	if err := r.SetBranch(DetachedBranch); err != nil {
		t.Fatalf("SetBranch(detached) = %v, want nil", err)
	}
}

func TestControlCharactersRejected(t *testing.T) {
	r, _ := Open(t.TempDir())
	for _, p := range []string{"a\tb", "a\nb", "a\x00b"} {
		if err := r.ValidateTrackedPath(p); err == nil {
			t.Errorf("ValidateTrackedPath(%q) = nil, want error", p)
		}
	}
}

func TestLockBlocksConcurrentHolder(t *testing.T) {
	r, _ := Open(t.TempDir())
	if err := r.Lock(0); err != nil {
		t.Fatal(err)
	}
	other, _ := Open(r.Root())
	if err := other.Lock(0); err == nil {
		other.Unlock()
		t.Fatal("second Lock should fail while the first is held")
	}
	r.Unlock()
	if err := other.Lock(0); err != nil {
		t.Fatalf("Lock after Unlock = %v, want nil", err)
	}
	other.Unlock()
}

func TestLockIsMandatory(t *testing.T) {
	r, _ := Open(t.TempDir())
	if err := r.Lock(0); err != nil {
		t.Fatal(err)
	}
	defer r.Unlock()

	// An "external" process (not go-vcs) tries to create a file inside vcs/.
	// Because Lock sets the directory to 0o555, this must fail with a
	// permission error.
	outside := r.Path(filepath.Join("objects", "external.txt"))
	err := os.WriteFile(outside, []byte("I am not go-vcs\n"), 0o644)
	if err == nil {
		t.Fatal("external write while lock held = nil, want permission error")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("external write error = %v, want permission denied", err)
	}
}

func TestLockReleasedOnProcessDeath(t *testing.T) {
	// With flock, the kernel releases the lock automatically when the holding
	// process dies (its fd is closed). A stale lock file on disk does not
	// block a new Lock call.
	r, _ := Open(t.TempDir())
	// Simulate a crash: write a lock file with no process actually flocking it.
	lockPath := r.Path(LockFile)
	if err := os.WriteFile(lockPath, []byte("12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Lock should succeed immediately — no one holds the flock.
	if err := r.Lock(0); err != nil {
		t.Fatalf("Lock with stale file = %v, want nil (flock releases on process death)", err)
	}
	r.Unlock()
}

func TestEmailRoundTrip(t *testing.T) {
	r, _ := Open(t.TempDir())
	if e, _ := r.GetEmail(); e != "" {
		t.Fatalf("expected empty email, got %q", e)
	}
	if err := r.SetEmail("jane@example.com"); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.GetEmail(); e != "jane@example.com" {
		t.Fatalf("email = %q, want jane@example.com", e)
	}
}

func TestConfigPreservesBothKeys(t *testing.T) {
	r, _ := Open(t.TempDir())
	if err := r.SetUsername("Jane"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEmail("jane@example.com"); err != nil {
		t.Fatal(err)
	}
	// Re-setting one key must not wipe the other.
	if err := r.SetUsername("Jane Doe"); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.GetEmail(); e != "jane@example.com" {
		t.Fatalf("email lost on rename: %q", e)
	}
	if err := r.SetEmail("jane2@example.com"); err != nil {
		t.Fatal(err)
	}
	if u, _ := r.GetUsername(); u != "Jane Doe" {
		t.Fatalf("username lost on re-email: %q", u)
	}
}
