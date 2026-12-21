package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExists(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.txt")
	if Exists(p) {
		t.Fatal("should not exist")
	}
	if err := WriteLines(p, []string{"y"}); err != nil {
		t.Fatal(err)
	}
	if !Exists(p) {
		t.Fatal("should exist")
	}
}

func TestReadWriteLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.txt")
	if err := WriteLines(p, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadLines(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("got %v", got)
	}
}

func TestAppendLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	for _, line := range []string{"one", "two"} {
		if err := AppendLine(p, line); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReadLines(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestEnsureFileDoesNotClobber(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.txt")
	if err := EnsureFile(p); err != nil {
		t.Fatal(err)
	}
	if err := WriteLines(p, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	if err := EnsureFile(p); err != nil {
		t.Fatal(err)
	}
	got, _ := ReadLines(p)
	if len(got) != 1 || got[0] != "keep" {
		t.Fatalf("clobbered: %v", got)
	}
}

func TestCalculateHash(t *testing.T) {
	p := filepath.Join(t.TempDir(), "h.txt")
	if err := WriteLines(p, []string{"data"}); err != nil {
		t.Fatal(err)
	}
	h1, err := CalculateHash(p)
	if err != nil {
		t.Fatal(err)
	}
	if h1 == "" {
		t.Fatal("empty hash")
	}
	if err := WriteLines(p, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	h2, _ := CalculateHash(p)
	if h1 == h2 {
		t.Fatal("hash unchanged after edit")
	}
}

func TestCopyFileCreatesDirs(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "s.txt")
	dst := filepath.Join(dir, "sub", "d.txt")
	if err := WriteLines(src, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := CopyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, _ := ReadLines(dst)
	if len(got) != 1 || got[0] != "x" {
		t.Fatalf("got %v", got)
	}
}

func TestWriteAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "head")

	if err := WriteAtomic(path, []byte("first\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "first\n" {
		t.Errorf("content = %q, want %q", got, "first\n")
	}

	// Replace the file; the destination must hold only the new content.
	if err := WriteAtomic(path, []byte("second\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "second\n" {
		t.Errorf("content after rewrite = %q, want %q", got, "second\n")
	}

	// No leftover temp files should remain in the directory.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".go-vcs-tmp-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}
