package object

import (
	"strings"
	"testing"
	"time"

	"go-vcs/storage/repo"
)

func openRepo(t *testing.T) *repo.Repo {
	t.Helper()
	r, err := repo.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open repo: %v", err)
	}
	return r
}

func TestWriteReadBlobRoundTrip(t *testing.T) {
	r := openRepo(t)
	const content = "hello world\n"

	h, err := Write(r, TypeBlob, []byte(content))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := h.String(); len(got) != 40 || strings.TrimLeft(got, "0123456789abcdef") != "" {
		t.Errorf("hash %q is not a 40-hex git object id", got)
	}

	typ, data, err := Read(r, h)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if typ != TypeBlob {
		t.Errorf("type = %q, want %q", typ, TypeBlob)
	}
	if string(data) != content {
		t.Errorf("content = %q, want %q", data, content)
	}
}

func TestHashMatchesKnownGitBlob(t *testing.T) {
	// git hash-object of "hello world\n" is 3b18e512dba79e4c8300dd08aeb37f8e728b8dad
	h := ComputeHash(TypeBlob, []byte("hello world\n"))
	const want = "3b18e512dba79e4c8300dd08aeb37f8e728b8dad"
	if got := h.String(); got != want {
		t.Errorf("hash = %s, want %s", got, want)
	}
}

func TestSerializeHeaderFormat(t *testing.T) {
	content := []byte("abc")
	raw := Serialize(TypeBlob, content)
	want := "blob 3\x00abc"
	if string(raw) != want {
		t.Errorf("Serialize = %q, want %q", raw, want)
	}
	typ, data, err := ParseTypeAndSize(raw)
	if err != nil {
		t.Fatalf("ParseTypeAndSize: %v", err)
	}
	if typ != TypeBlob || string(data) != "abc" {
		t.Errorf("round trip mismatch: type=%q data=%q", typ, data)
	}
}

func TestWriteEmptyBlobAllowed(t *testing.T) {
	r := openRepo(t)
	// Git permits empty blobs (the empty-file hash e69de29b...).
	h, err := Write(r, TypeBlob, nil)
	if err != nil {
		t.Fatalf("Write empty: %v", err)
	}
	typ, data, err := Read(r, h)
	if err != nil {
		t.Fatalf("Read empty: %v", err)
	}
	if typ != TypeBlob || len(data) != 0 {
		t.Errorf("empty blob round-trip mismatch: type=%q len=%d", typ, len(data))
	}
}

func TestFindByPrefix(t *testing.T) {
	r := openRepo(t)
	h, err := Write(r, TypeBlob, []byte("unique content\n"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	prefix := h.String()[:7]
	got, err := FindByPrefix(r, prefix)
	if err != nil {
		t.Fatalf("FindByPrefix(%q): %v", prefix, err)
	}
	if got != h {
		t.Errorf("resolved %s, want %s", got, h)
	}
	if _, err := FindByPrefix(r, "zz"); err == nil {
		t.Error("expected error for non-matching prefix")
	}
}

func TestTreeBuildAndLookup(t *testing.T) {
	r := openRepo(t)

	blobA, _ := Write(r, TypeBlob, []byte("a\n"))
	blobDir, _ := Write(r, TypeBlob, []byte("nested\n"))

	paths := map[string]Hash{
		"a.txt":     blobA,
		"sub/b.txt": blobDir,
	}
	root, err := BuildTreeFromPaths(r, paths)
	if err != nil {
		t.Fatalf("BuildTreeFromPaths: %v", err)
	}

	got, err := LookupFile(r, root, "sub/b.txt")
	if err != nil {
		t.Fatalf("LookupFile: %v", err)
	}
	if got != blobDir {
		t.Errorf("lookup = %s, want %s", got, blobDir)
	}

	files, err := ListFiles(r, root)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 2 || files["a.txt"] != blobA || files["sub/b.txt"] != blobDir {
		t.Errorf("ListFiles = %v", files)
	}
	if _, err := LookupFile(r, root, "missing.txt"); err == nil {
		t.Error("expected error for missing path")
	}
}

func TestCommitStoreAndRead(t *testing.T) {
	r := openRepo(t)
	blob, _ := Write(r, TypeBlob, []byte("payload\n"))
	root, err := BuildTreeFromPaths(r, map[string]Hash{"f.txt": blob})
	if err != nil {
		t.Fatalf("BuildTreeFromPaths: %v", err)
	}

	c := Commit{
		Tree:   root,
		Author: Person{Name: "Ada", Email: "ada@example.com", Time: time.Unix(1700000000, 0).In(time.FixedZone("", -7*3600))},
	}
	c.Message = "initial commit"
	ch, err := StoreCommit(r, c)
	if err != nil {
		t.Fatalf("StoreCommit: %v", err)
	}

	got, err := ReadCommit(r, ch)
	if err != nil {
		t.Fatalf("ReadCommit: %v", err)
	}
	if got.Tree != c.Tree {
		t.Errorf("tree = %s, want %s", got.Tree, c.Tree)
	}
	if got.Message != c.Message {
		t.Errorf("message = %q, want %q", got.Message, c.Message)
	}
	if got.Author.Name != "Ada" || got.Author.Email != "ada@example.com" {
		t.Errorf("author = %+v", got.Author)
	}
}
