package revert

import (
	"testing"

	"go-vcs/core/add"
	"go-vcs/core/commit"

	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

func setupRepo(t *testing.T) *repo.Repo {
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

// commitFiles stages every path→content pair as blobs and makes a commit on top
// of HEAD, returning its id.
func commitFiles(t *testing.T, r *repo.Repo, files map[string]string) string {
	t.Helper()
	var entries []add.Entry
	for path := range UnionKeys(toByteMap(files), nil) {
		h, err := object.Write(r, object.TypeBlob, []byte(files[path]))
		if err != nil {
			t.Fatalf("object.Write: %v", err)
		}
		entries = append(entries, add.Entry{Path: path, Hash: h.String()})
	}
	if err := add.Save(r, entries); err != nil {
		t.Fatalf("add.Save: %v", err)
	}
	id, err := commit.Create(r, "commit")
	if err != nil {
		t.Fatalf("commit.Create: %v", err)
	}
	return id
}

func toByteMap(m map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		out[k] = []byte(v)
	}
	return out
}

// UnionKeys returns the set of both maps' keys (a map[string]bool), so callers
// can iterate the union without duplicates.
func TestUnionKeys(t *testing.T) {
	a := map[string][]byte{"z.txt": nil, "shared": nil}
	b := map[string][]byte{"shared": nil, "a.txt": nil}
	got := UnionKeys(a, b)
	for _, want := range []string{"a.txt", "shared", "z.txt"} {
		if !got[want] {
			t.Errorf("UnionKeys missing %q (got %v)", want, got)
		}
	}
	if len(got) != 3 {
		t.Errorf("UnionKeys size = %d, want 3 (keys %v)", len(got), got)
	}
}

// ChangedPaths lists only paths that differ between base and target: additions,
// deletions, and modifications — not unchanged files.
func TestChangedPaths(t *testing.T) {
	base := map[string][]byte{"keep.txt": []byte("1"), "mod.txt": []byte("old"), "del.txt": []byte("x")}
	target := map[string][]byte{"keep.txt": []byte("1"), "mod.txt": []byte("new"), "add.txt": []byte("y")}

	got := map[string]bool{}
	for _, p := range ChangedPaths(base, target) {
		got[p] = true
	}
	for _, want := range []string{"mod.txt", "del.txt", "add.txt"} {
		if !got[want] {
			t.Errorf("ChangedPaths missing %q (got %v)", want, got)
		}
	}
	if got["keep.txt"] {
		t.Errorf("ChangedPaths should not include unchanged keep.txt")
	}
}

// TreeEqual / ContentEqual must treat a missing path and a differing byte slice
// as unequal, and agree when both maps are identical.
func TestTreeEqualContentEqual(t *testing.T) {
	a := map[string][]byte{"x": []byte("1")}
	if !TreeEqual(a, map[string][]byte{"x": []byte("1")}) {
		t.Error("TreeEqual identical = false")
	}
	if TreeEqual(a, map[string][]byte{"x": []byte("2")}) {
		t.Error("TreeEqual differing content = true")
	}
	if TreeEqual(a, map[string][]byte{"y": []byte("1")}) {
		t.Error("TreeEqual differing keys = true")
	}
	if ContentEqual(a, map[string][]byte{}, "x") {
		t.Error("ContentEqual present-vs-missing = true")
	}
	if !ContentEqual(a, map[string][]byte{"x": []byte("1")}, "x") {
		t.Error("ContentEqual equal content = false")
	}
}

// ShortID keeps the leading 12 characters.
func TestShortID(t *testing.T) {
	if got := ShortID("0123456789abcdef0123456789abcdef01234567"); got != "0123456789ab" {
		t.Errorf("ShortID = %q, want first 12 chars", got)
	}
	if got := ShortID("abc"); got != "abc" {
		t.Errorf("ShortID(short) = %q, want %q", got, "abc")
	}
}

// ResolveTarget rejects an empty argument, resolves a short prefix to the full
// id, and rejects an unknown id.
func TestResolveTarget(t *testing.T) {
	r := setupRepo(t)
	id1 := commitFiles(t, r, map[string]string{"a.txt": "one"})
	commitFiles(t, r, map[string]string{"b.txt": "two"})

	if _, err := ResolveTarget(r, ""); err == nil {
		t.Error("ResolveTarget(empty): expected error, got nil")
	}
	got, err := ResolveTarget(r, id1[:7])
	if err != nil {
		t.Fatalf("ResolveTarget(short): %v", err)
	}
	if got != id1 {
		t.Errorf("ResolveTarget(%s) = %s, want %s", id1[:7], got, id1)
	}
	if _, err := ResolveTarget(r, "ffffffffffffffffffffffffffffffffffffffff"); err == nil {
		t.Error("ResolveTarget(unknown): expected error, got nil")
	}
}

// CommitExists distinguishes real commits from garbage and from non-commits.
func TestCommitExists(t *testing.T) {
	r := setupRepo(t)
	id := commitFiles(t, r, map[string]string{"a.txt": "one"})
	if !CommitExists(r, id) {
		t.Errorf("CommitExists(%s) = false, want true", id[:7])
	}
	if CommitExists(r, "0000000000000000000000000000000000000000") {
		t.Error("CommitExists(unknown) = true, want false")
	}
	blob, _ := object.Write(r, object.TypeBlob, []byte("not a commit"))
	if CommitExists(r, blob.String()) {
		t.Error("CommitExists(blob) = true, want false")
	}
}

// LoadTree reads a commit's files into memory; an empty id yields an empty tree.
func TestLoadTree(t *testing.T) {
	r := setupRepo(t)
	if got, err := LoadTree(r, ""); err != nil || len(got) != 0 {
		t.Errorf("LoadTree(empty) = (%v,%v), want (empty,nil)", got, err)
	}
	id := commitFiles(t, r, map[string]string{"a.txt": "one", "b.txt": "two"})
	got, err := LoadTree(r, id)
	if err != nil {
		t.Fatalf("LoadTree: %v", err)
	}
	if string(got["a.txt"]) != "one" || string(got["b.txt"]) != "two" {
		t.Errorf("LoadTree(%s) = %v, want a=one b=two", id[:7], got)
	}
}

// RebuildIndex writes the given tree as the staged index (helper used by the
// revert command); loading it back must yield exactly those paths and hashes.
func TestRebuildIndex(t *testing.T) {
	r := setupRepo(t)
	tree := map[string][]byte{"a.txt": []byte("one")}
	if err := RebuildIndex(r, tree); err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	entries, err := add.Load(r)
	if err != nil {
		t.Fatalf("add.Load: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "a.txt" {
		t.Fatalf("index = %+v, want one a.txt entry", entries)
	}
	wantHash, _ := object.Write(r, object.TypeBlob, []byte("one"))
	if entries[0].Hash != wantHash.String() {
		t.Errorf("a.txt hash = %s, want %s", entries[0].Hash, wantHash.String())
	}
}
