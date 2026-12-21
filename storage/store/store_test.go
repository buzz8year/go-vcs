package store

import (
	"os"
	"path/filepath"
	"testing"

	"go-vcs/storage/object"
	"go-vcs/storage/pack"
	"go-vcs/storage/repo"
)

// setupRepo opens a fresh state directory in a temp working tree.
func setupRepo(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// removeLoose deletes a loose object file so the store can only reach it via
// its packfile copy — which is exactly the fallback we want to exercise.
func removeLoose(t *testing.T, r *repo.Repo, h object.Hash) {
	t.Helper()
	s := h.String()
	path := filepath.Join(r.Path(repo.ObjectsDir), s[:2], s[2:])
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove loose object %s: %v", s[:7], err)
	}
}

// Write stores a loose object; Read/Exists/FindByPrefix must then agree on it.
func TestLooseRoundTrip(t *testing.T) {
	r := setupRepo(t)

	h, err := Write(r, object.TypeBlob, []byte("the quick brown fox"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	typ, content, err := Read(r, h)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if typ != object.TypeBlob {
		t.Errorf("type = %q, want blob", typ)
	}
	if string(content) != "the quick brown fox" {
		t.Errorf("content = %q, want %q", content, "the quick brown fox")
	}
	if !Exists(r, h) {
		t.Errorf("Exists(%s) = false, want true", h.String()[:7])
	}
	// A unique prefix must resolve back to the full hash.
	got, err := FindByPrefix(r, h.String()[:6])
	if err != nil {
		t.Fatalf("FindByPrefix: %v", err)
	}
	if got != h {
		t.Errorf("FindByPrefix = %s, want %s", got.String(), h.String())
	}
}

// A hash that was never written must be reported as missing, not zero-filled.
func TestMissing(t *testing.T) {
	r := setupRepo(t)
	ghost := object.ComputeHash(object.TypeBlob, []byte("never written"))

	if _, _, err := Read(r, ghost); err == nil {
		t.Error("Read(missing): expected error, got nil")
	}
	if Exists(r, ghost) {
		t.Error("Exists(missing) = true, want false")
	}
	if _, err := FindByPrefix(r, ghost.String()[:6]); err == nil {
		t.Error("FindByPrefix(missing): expected error, got nil")
	}
}

// FindByPrefix must refuse an ambiguous short prefix rather than picking one,
// and must reject a prefix that matches nothing.
func TestFindByPrefixEdgeCases(t *testing.T) {
	r := setupRepo(t)
	a, _ := Write(r, object.TypeBlob, []byte("a"))
	b, _ := Write(r, object.TypeBlob, []byte("b"))

	if a.String()[:1] == b.String()[:1] {
		if _, err := FindByPrefix(r, a.String()[:1]); err == nil {
			t.Error("FindByPrefix(ambiguous): expected error, got nil")
		}
	}
	if _, err := FindByPrefix(r, "zzzzzzzz"); err == nil {
		t.Error("FindByPrefix(no match): expected error, got nil")
	}
}

// The whole point of the store is transparency: once objects are packed and the
// loose copies are gone, Read/Exists/FindByPrefix must still find them through
// the packfile, returning the exact same type/content/hash.
func TestPackFallback(t *testing.T) {
	r := setupRepo(t)

	contents := []string{"one", "two", "three"}
	entries := make([]pack.PackEntry, len(contents))
	hashes := make([]object.Hash, len(contents))
	for i, s := range contents {
		h, err := Write(r, object.TypeBlob, []byte(s))
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
		hashes[i] = h
		entries[i] = pack.PackEntry{Hash: h, Type: object.TypeBlob, Content: []byte(s)}
	}

	w := pack.NewWriter()
	w.AddObjects(entries)
	packHex, err := w.WritePack(r)
	if err != nil {
		t.Fatalf("WritePack: %v", err)
	}

	// Drop the loose copies so only the pack remains.
	for _, h := range hashes {
		removeLoose(t, r, h)
	}

	for i, h := range hashes {
		if !Exists(r, h) {
			t.Errorf("Exists(%s) after packing = false, want true", h.String()[:7])
		}
		typ, content, err := Read(r, h)
		if err != nil {
			t.Fatalf("Read(%s) after packing: %v", h.String()[:7], err)
		}
		if typ != object.TypeBlob || string(content) != contents[i] {
			t.Errorf("Read(%s) = (%q,%q), want (blob,%q)", h.String()[:7], typ, content, contents[i])
		}
		// Prefix resolution must also see the packed object.
		if got, err := FindByPrefix(r, h.String()[:6]); err != nil || got != h {
			t.Errorf("FindByPrefix(%s) after packing = (%s,%v)", h.String()[:6], got.String(), err)
		}
	}
	_ = packHex
}
