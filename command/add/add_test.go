package add

import (
	"os"
	"path/filepath"
	"testing"

	"go-vcs/object"
	"go-vcs/repo"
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

func TestAppendTrackedFile(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	files, _ := GetTrackedFiles(r)
	if len(files) != 1 || files[0] != "a.txt" {
		t.Fatalf("got %v", files)
	}
	// Adding the same file again is a no-op.
	if err := AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	files, _ = GetTrackedFiles(r)
	if len(files) != 1 {
		t.Fatalf("duplicate added: %v", files)
	}
}

func TestRejectDirectory(t *testing.T) {
	r := setup(t)
	if err := os.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AppendTrackedFile(r, "d"); err == nil {
		t.Fatal("expected error for directory")
	}
}

func TestGetTrackedFilesSorted(t *testing.T) {
	r := setup(t)
	for _, n := range []string{"b.txt", "a.txt"} {
		if err := os.WriteFile(n, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := AppendTrackedFile(r, n); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := GetTrackedFiles(r)
	if len(files) != 2 || files[0] != "a.txt" || files[1] != "b.txt" {
		t.Fatalf("unsorted: %v", files)
	}
}

func TestUntrack(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Untrack(r, []string{"untrack", "a.txt"}); err != nil {
		t.Fatal(err)
	}
	files, _ := GetTrackedFiles(r)
	if len(files) != 0 {
		t.Fatalf("still tracked: %v", files)
	}
	if _, err := os.Stat("a.txt"); err != nil {
		t.Fatal("untrack must not delete the working file")
	}
}

func TestAppendTrackedFileRejectsEscapingPath(t *testing.T) {
	r := setup(t)
	for _, p := range []string{"../escape.txt", "/etc/passwd", "a/../../escape"} {
		if err := AppendTrackedFile(r, p); err == nil {
			t.Errorf("AppendTrackedFile(%q) = nil, want error for path that escapes the root", p)
		}
	}
}

func TestAppendTrackedFileNormalisesPath(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile(filepath.Join(r.Root(), "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// "./a.txt" must collapse to the same tracked entry as "a.txt".
	if err := AppendTrackedFile(r, "./a.txt"); err != nil {
		t.Fatal(err)
	}
	files, err := GetTrackedFiles(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "a.txt" {
		t.Errorf("tracked = %v, want [a.txt]", files)
	}
}

func TestStageContentWritesHashRow(t *testing.T) {
	r := setup(t)
	if err := StageContent(r, "b.txt", []byte("B\n")); err != nil {
		t.Fatalf("StageContent: %v", err)
	}
	entries, err := Load(r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "b.txt" || entries[0].Hash == "" {
		t.Fatalf("entries = %+v", entries)
	}
	h, err := object.ParseHash(entries[0].Hash)
	if err != nil {
		t.Fatalf("hash %q not a git object id: %v", entries[0].Hash, err)
	}
	if !object.Exists(r, h) {
		t.Fatalf("blob %s not stored", entries[0].Hash)
	}
	_, got, err := object.Read(r, h)
	if err != nil || string(got) != "B\n" {
		t.Fatalf("blob=%q,%v want B", got, err)
	}
}

func TestStagePath(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile(filepath.Join(r.Root(), "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StagePath(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	entries, _ := Load(r)
	if len(entries) != 1 || entries[0].Hash == "" {
		t.Fatalf("staged entry missing: %+v", entries)
	}
	// The staged hash is a git object id: 40 hex chars.
	h, err := object.ParseHash(entries[0].Hash)
	if err != nil {
		t.Fatalf("staged hash %q is not a git object id: %v", entries[0].Hash, err)
	}
	if len(entries[0].Hash) != 40 {
		t.Fatalf("hash length = %d, want 40", len(entries[0].Hash))
	}
	if !object.Exists(r, h) {
		t.Fatal("staged content not stored as a blob object")
	}
	typ, content, err := object.Read(r, h)
	if err != nil {
		t.Fatalf("read staged blob: %v", err)
	}
	if typ != object.TypeBlob || string(content) != "one\n" {
		t.Errorf("stored blob = %q/%q, want blob/one", typ, content)
	}

	// Stage a modification: the blob is rewritten and the index updated.
	if err := os.WriteFile(filepath.Join(r.Root(), "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StagePath(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	entries, _ = Load(r)
	if len(entries) != 1 || entries[0].Hash == "" || entries[0].Hash == h.String() {
		t.Fatalf("modification not staged: %+v", entries)
	}
	h2, err := object.ParseHash(entries[0].Hash)
	if err != nil {
		t.Fatalf("new staged hash %q: %v", entries[0].Hash, err)
	}
	_, content2, err := object.Read(r, h2)
	if err != nil || string(content2) != "two\n" {
		t.Fatalf("modified blob = %q/%v", content2, err)
	}
}

func TestStageDeletionDropsRow(t *testing.T) {
	r := setup(t)
	if err := os.WriteFile("a.txt", []byte("A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendTrackedFile(r, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("b.txt", []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendTrackedFile(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := StagePath(r, "b.txt"); err != nil {
		t.Fatal(err)
	}
	names, err := GetTrackedFiles(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == "b.txt" {
			t.Fatalf("b.txt still tracked after staged deletion: %v", names)
		}
	}
}

func TestLoadLegacyRowWithoutHash(t *testing.T) {
	r := setup(t)
	// An index row written before staging existed carries no hash.
	if err := os.WriteFile(r.Path(repo.IndexFile), []byte("a.txt\t\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := Load(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" || entries[0].Hash != "" {
		t.Fatalf("entries=%v, want one legacy row", entries)
	}
}
