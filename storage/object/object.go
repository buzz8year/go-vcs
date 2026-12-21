// Package object implements git-compatible content-addressed storage.
// Objects (blobs, trees, commits) are identified by the SHA-1 of
// "<type> <size>\0<content>" — exactly how git computes object IDs.
// Loose objects are stored zlib-compressed under vcs/objects/ab/cdef...,
// mirroring git's on-disk layout.
package object

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go-vcs/storage/file"
	"go-vcs/storage/repo"
)

// Type identifies an object kind.
type Type string

const (
	TypeBlob   Type = "blob"
	TypeTree   Type = "tree"
	TypeCommit Type = "commit"
)

// Hash is a 20-byte raw SHA-1 object ID.
type Hash [20]byte

// String returns the 40-hex-char representation.
func (h Hash) String() string { return hex.EncodeToString(h[:]) }

// Short returns the 7-char abbreviated form.
func (h Hash) Short() string { return h.String()[:7] }

// IsZero reports whether the hash is all-zeros (used to mean "absent").
func (h Hash) IsZero() bool { return h == Hash{} }

// ParseHash converts a 40-hex string to a Hash.
func ParseHash(s string) (Hash, error) {
	s = strings.TrimSpace(s)
	if len(s) != 40 {
		return Hash{}, fmt.Errorf("invalid hash length %d (want 40): %q", len(s), s)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return Hash{}, fmt.Errorf("invalid hash hex: %w", err)
	}
	var h Hash
	copy(h[:], b)
	return h, nil
}

// ComputeHash returns the git object ID for the given type and content.
func ComputeHash(objType Type, content []byte) Hash {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", objType, len(content))
	h.Write(content)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// Serialize produces the full on-disk representation (header + content).
func Serialize(objType Type, content []byte) []byte {
	header := fmt.Sprintf("%s %d\x00", objType, len(content))
	out := make([]byte, 0, len(header)+len(content))
	out = append(out, header...)
	out = append(out, content...)
	return out
}

// ParseTypeAndSize splits a raw serialized object into type and content.
func ParseTypeAndSize(raw []byte) (Type, []byte, error) {
	i := 0
	for i < len(raw) && raw[i] != ' ' {
		i++
	}
	if i == 0 || i >= len(raw) || raw[i] != ' ' {
		return "", nil, errors.New("malformed object header")
	}
	objType := Type(raw[:i])
	j := i + 1
	for j < len(raw) && raw[j] != 0 {
		j++
	}
	if j >= len(raw) {
		return "", nil, errors.New("malformed object header: no NUL terminator")
	}
	content := raw[j+1:]
	return objType, content, nil
}

// objectPath returns the filesystem path for a loose object: objects/ab/cdef...
func objectPath(r *repo.Repo, h Hash) string {
	s := h.String()
	return filepath.Join(r.Path(repo.ObjectsDir), s[:2], s[2:])
}

// Write stores a loose object (zlib-compressed) and returns its hash.
// It is idempotent: writing the same content twice produces the same hash
// and the second write is a no-op.
func Write(r *repo.Repo, objType Type, content []byte) (Hash, error) {
	h := ComputeHash(objType, content)
	path := objectPath(r, h)
	if _, err := os.Stat(path); err == nil {
		return h, nil // already stored
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Hash{}, fmt.Errorf("create object directory: %w", err)
	}
	serialized := Serialize(objType, content)
	compressed, err := zlibCompress(serialized)
	if err != nil {
		return Hash{}, err
	}
	if err := file.WriteAtomic(path, compressed); err != nil {
		return Hash{}, err
	}
	return h, nil
}

// Read loads a loose object by hash and returns its type and content.
func Read(r *repo.Repo, h Hash) (Type, []byte, error) {
	path := objectPath(r, h)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("object %s not found", h)
		}
		return "", nil, err
	}
	decompressed, err := zlibDecompress(raw)
	if err != nil {
		return "", nil, fmt.Errorf("decompress object %s: %w", h, err)
	}
	objType, content, err := ParseTypeAndSize(decompressed)
	if err != nil {
		return "", nil, fmt.Errorf("parse object %s: %w", h, err)
	}
	return objType, content, nil
}

// Exists reports whether an object is present in the store.
func Exists(r *repo.Repo, h Hash) bool {
	_, err := os.Stat(objectPath(r, h))
	return err == nil
}

// FindByPrefix resolves a short hash prefix (≥4 chars) to a full 40-hex hash
// by scanning the object directories.
func FindByPrefix(r *repo.Repo, prefix string) (Hash, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if len(prefix) < 4 {
		return Hash{}, fmt.Errorf("prefix too short (minimum 4 characters): %q", prefix)
	}
	if len(prefix) >= 40 {
		return ParseHash(prefix[:40])
	}
	objDir := r.Path(repo.ObjectsDir)
	entries, err := os.ReadDir(objDir)
	if err != nil {
		return Hash{}, fmt.Errorf("read objects directory: %w", err)
	}
	dirPrefix := prefix[:2]
	var matches []string
	for _, e := range entries {
		if !e.IsDir() || len(e.Name()) != 2 {
			continue
		}
		if !strings.HasPrefix(e.Name(), dirPrefix) {
			continue
		}
		subDir := filepath.Join(objDir, e.Name())
		files, err := os.ReadDir(subDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			full := e.Name() + f.Name()
			if strings.HasPrefix(full, prefix) {
				matches = append(matches, full)
			}
		}
	}
	if len(matches) == 0 {
		return Hash{}, fmt.Errorf("no object matches prefix %q", prefix)
	}
	if len(matches) > 1 {
		return Hash{}, fmt.Errorf("ambiguous prefix %q (matches %d objects)", prefix, len(matches))
	}
	return ParseHash(matches[0])
}

func zlibCompress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func zlibDecompress(data []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}
