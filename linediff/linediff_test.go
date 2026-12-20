package linediff

import (
	"strings"
	"testing"
)

func TestUnifiedEmptyForEqual(t *testing.T) {
	a := []byte("same\n")
	if got := Unified("f.txt", a, a); got != "" {
		t.Fatalf("Unified(equal) = %q, want empty", got)
	}
}

func TestUnifiedShowsAddAndRemove(t *testing.T) {
	got := Unified("f.txt", []byte("one\ntwo\n"), []byte("one\ntwo changed\n"))
	if !strings.Contains(got, "-two") || !strings.Contains(got, "+two changed") {
		t.Fatalf("Unified=%q, want -/+ lines", got)
	}
	if !strings.Contains(got, "f.txt") {
		t.Fatalf("Unified=%q, want the file name", got)
	}
}

func TestUnifiedNewAndDeletedFile(t *testing.T) {
	got := Unified("new.txt", nil, []byte("a\nb\n"))
	if !strings.Contains(got, "+a") || !strings.Contains(got, "+b") {
		t.Fatalf("Unified(new file)=%q, want all additions", got)
	}
	got = Unified("gone.txt", []byte("a\n"), nil)
	if !strings.Contains(got, "-a") {
		t.Fatalf("Unified(deleted file)=%q, want all removals", got)
	}
}

func TestUnifiedEmptyContentNilSafe(t *testing.T) {
	if got := Unified("e.txt", nil, nil); got != "" {
		t.Fatalf("Unified(nil,nil)=%q, want empty", got)
	}
	got := Unified("e.txt", []byte("a\n"), []byte(""))
	if !strings.Contains(got, "-a") {
		t.Fatalf("Unified(content vs empty)=%q, want removal", got)
	}
}
