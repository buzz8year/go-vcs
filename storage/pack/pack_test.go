package pack

import (
	"bytes"
	"testing"

	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// setupRepo opens a fresh state directory in a temp working tree. Pack tests
// need a real *repo.Repo because WritePack writes into the packs/ directory.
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

// blobEntry writes s as a loose blob and returns a PackEntry describing it, so
// the hash matches the content the writer will pack.
func blobEntry(t *testing.T, r *repo.Repo, s string) PackEntry {
	t.Helper()
	h, err := object.Write(r, object.TypeBlob, []byte(s))
	if err != nil {
		t.Fatalf("object.Write: %v", err)
	}
	return PackEntry{Hash: h, Type: object.TypeBlob, Content: []byte(s)}
}

// A delta must transform its base back into the exact target it was computed
// against. These cases cover the interesting shapes: an all-copy delta (no
// literal runs), copies interleaved with inserts, an empty target, and a base
// that shares nothing with the target (pure insert).
func TestDeltaRoundTrip(t *testing.T) {
	cases := []struct {
		name   string
		base   string
		target string
	}{
		{"identical", "hello world", "hello world"},
		{"all-copy append", "hello", "hello world"},
		{"copy around an insert", "the quick brown fox jumps", "the quick brown cat jumps"},
		{"empty target", "abc", ""},
		{"no shared prefix", "aaaa", "bbbb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			delta := ComputeDelta([]byte(c.base), []byte(c.target))
			got, err := ApplyDelta([]byte(c.base), delta)
			if err != nil {
				t.Fatalf("ApplyDelta: %v", err)
			}
			if string(got) != c.target {
				t.Errorf("round-trip mismatch:\n got %q\nwant %q", got, c.target)
			}
		})
	}
}

// ApplyDelta must reject a corrupt stream rather than reading out of bounds.
// An insert that claims more bytes than the delta actually carries is the
// classic malformed case.
func TestApplyDeltaRejectsCorrupt(t *testing.T) {
	// Header: base=3, size=10, then an insert opcode claiming 10 bytes but
	// only 2 present.
	bad := []byte{3, 10, 0x80 | 1, 10, 'x', 'y'}
	if _, err := ApplyDelta([]byte("abc"), bad); err == nil {
		t.Fatal("expected error for truncated insert, got nil")
	}
}

// LookupOffset walks the sorted fanout + names table built into a real .idx.
// It must find an object that is present and report an error for one that is
// not, so the pack reader never silently misses an object.
func TestLookupOffset(t *testing.T) {
	r := setupRepo(t)
	mk := func(s string) object.Hash { return object.ComputeHash(object.TypeBlob, []byte(s)) }

	entries := []PackEntry{
		blobEntry(t, r, "base"),
		blobEntry(t, r, "aaa"),
		blobEntry(t, r, "bbb"),
	}
	w := NewWriter()
	w.AddObjects(entries)
	packHex, err := w.WritePack(r)
	if err != nil {
		t.Fatalf("WritePack: %v", err)
	}
	pr, err := OpenPack(r, packHex)
	if err != nil {
		t.Fatalf("OpenPack: %v", err)
	}

	for _, e := range entries {
		if _, _, err := LookupOffset(pr.idxData, e.Hash); err != nil {
			t.Errorf("LookupOffset(%s) present: %v", e.Hash.String()[:7], err)
		}
	}
	if _, _, err := LookupOffset(pr.idxData, mk("not-in-pack")); err == nil {
		t.Error("LookupOffset(absent): expected error, got nil")
	}
}

// End-to-end: write a set of blobs into a pack and read each one back through
// the index. Several objects share a long prefix, so the writer will store the
// later ones as deltas; reading them must reassemble the exact original bytes,
// exercising the full delta-chain path.
func TestWriteReadPack(t *testing.T) {
	r := setupRepo(t)

	contents := []string{
		"alpha-payload",
		"alpha-payload-with-more",
		"alpha-payload-with-more-and-more",
		"totally-unrelated",
	}
	entries := make([]PackEntry, len(contents))
	for i, s := range contents {
		entries[i] = blobEntry(t, r, s)
	}

	w := NewWriter()
	w.AddObjects(entries)
	packHex, err := w.WritePack(r)
	if err != nil {
		t.Fatalf("WritePack: %v", err)
	}
	if packHex == "" {
		t.Fatal("WritePack returned empty name")
	}

	pr, err := OpenPack(r, packHex)
	if err != nil {
		t.Fatalf("OpenPack: %v", err)
	}
	for i, e := range entries {
		typ, data, err := pr.ReadObject(e.Hash)
		if err != nil {
			t.Fatalf("ReadObject(%s): %v", e.Hash.String()[:7], err)
		}
		if typ != object.TypeBlob {
			t.Errorf("obj %d type = %q, want blob", i, typ)
		}
		if !bytes.Equal(data, []byte(contents[i])) {
			t.Errorf("obj %d data = %q, want %q", i, data, contents[i])
		}
	}

	// An object not in the pack must be reported as missing, not misread.
	absent := object.ComputeHash(object.TypeBlob, []byte("never-packed"))
	if _, _, err := pr.ReadObject(absent); err == nil {
		t.Error("ReadObject for absent hash: expected error, got nil")
	}
}

// Packing nothing is a caller error, not a silent empty pack: WritePack must
// refuse rather than emit a 0-object packfile that would carry a bogus count.
func TestWriteEmptyPackRejected(t *testing.T) {
	r := setupRepo(t)
	w := NewWriter()
	if _, err := w.WritePack(r); err == nil {
		t.Fatal("WritePack with no objects: expected error, got nil")
	}
}
