// Package pack implements git's packfile format with delta compression.
//
// A packfile (.pack) contains many objects, each stored either in full or
// as a delta against another object. A companion index (.idx) maps object
// IDs to byte offsets via a sorted fanout table for O(log n) lookup.
package pack

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"go-vcs/storage/file"
	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// Object type numbers used in pack entries (git convention).
const (
	typeCommit   = 1
	typeTree     = 2
	typeBlob     = 3
	typeTag      = 4
	typeOFSDelta = 6
	typeREFDelta = 7
)

var packHeader = []byte{'P', 'A', 'C', 'K'}

// PackEntry is one object to be written into a pack.
type PackEntry struct {
	Hash    object.Hash
	Type    object.Type
	Content []byte // full (undeltified) raw content
}

// packedObject holds the final delta/full payload for one object.
type packedObject struct {
	hash     object.Hash
	typ      byte        // pack type number (1/2/3 or 7)
	data     []byte      // zlib-compressed payload
	baseHash object.Hash // for REF_DELTA: the base object
}

// Writer builds a .pack + .idx pair.
type Writer struct {
	entries []PackEntry
}

// NewWriter creates a pack writer.
func NewWriter() *Writer { return &Writer{} }

// AddObjects stages objects for packing.
func (w *Writer) AddObjects(entries []PackEntry) {
	w.entries = append(w.entries, entries...)
}

// WritePack finalizes, writes the .pack and .idx, and returns the pack SHA-1 hex.
func (w *Writer) WritePack(r *repo.Repo) (string, error) {
	if len(w.entries) == 0 {
		return "", errors.New("no objects to pack")
	}

	// Sort entries by type, then hash — deterministic ordering
	sorted := make([]PackEntry, len(w.entries))
	copy(sorted, w.entries)
	sort.Slice(sorted, func(i, j int) bool {
		ti := typeNum(sorted[i].Type)
		tj := typeNum(sorted[j].Type)
		if ti != tj {
			return ti < tj
		}
		return bytes.Compare(sorted[i].Hash[:], sorted[j].Hash[:]) < 0
	})

	// Build a lookup for delta base candidates
	baseMap := make(map[object.Hash][]byte)
	for _, e := range sorted {
		baseMap[e.Hash] = e.Content
	}

	// Delta each object against a nearby same-type predecessor
	packed := make([]packedObject, len(sorted))
	for i, e := range sorted {
		var deltaData []byte
		var baseHash object.Hash
		ptyp := typeNum(e.Type)

		// Try delta against up to 10 preceding same-type objects
		for j := i - 1; j >= 0 && j >= i-10; j-- {
			if typeNum(sorted[j].Type) != ptyp {
				continue
			}
			d := ComputeDelta(sorted[j].Content, e.Content)
			if d != nil && len(d) < len(e.Content)*7/10 {
				deltaData = d
				baseHash = sorted[j].Hash
				ptyp = typeREFDelta
				break
			}
		}

		payload := e.Content
		if deltaData != nil {
			payload = deltaData
		}

		compressed, err := zlibBytes(payload)
		if err != nil {
			return "", err
		}
		packed[i] = packedObject{
			hash:     e.Hash,
			typ:      ptyp,
			data:     compressed,
			baseHash: baseHash,
		}
	}

	// Write the pack file
	var packBuf bytes.Buffer
	packBuf.Write(packHeader)
	_ = binary.Write(&packBuf, binary.BigEndian, uint32(2)) // version
	_ = binary.Write(&packBuf, binary.BigEndian, uint32(len(packed)))

	offsets := make([]uint32, len(packed))
	for i, p := range packed {
		offsets[i] = uint32(packBuf.Len())
		writeTypeSize(&packBuf, p.typ, int64(len(rawPayload(p))))
		// For REF_DELTA the raw payload includes the 20-byte base hash prefix
		if p.typ == typeREFDelta {
			packBuf.Write(p.baseHash[:])
		}
		packBuf.Write(p.data)
	}

	// Trailer: SHA-1 of everything written so far
	packSHA := sha1.Sum(packBuf.Bytes())
	packBuf.Write(packSHA[:])

	packHex := fmt.Sprintf("%x", packSHA)
	packDir := r.Path(repo.PackDir)
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		return "", err
	}
	packPath := filepath.Join(packDir, "pack-"+packHex+".pack")
	if err := file.WriteAtomic(packPath, packBuf.Bytes()); err != nil {
		return "", err
	}

	// Build and write the .idx
	idxBuf := buildIdxV2(packed, offsets, packSHA)
	idxPath := filepath.Join(packDir, "pack-"+packHex+".idx")
	if err := file.WriteAtomic(idxPath, idxBuf); err != nil {
		return "", err
	}

	return packHex, nil
}

// rawPayload returns the uncompressed payload for size computation.
func rawPayload(p packedObject) []byte {
	// p.data is already compressed; we need the uncompressed size for the header.
	// We'll compute it during packing. For now, decompress to get size.
	raw, err := zlibDecompress(p.data)
	if err != nil {
		return p.data
	}
	return raw
}

// typeNum maps object.Type to the pack type number.
func typeNum(t object.Type) byte {
	switch t {
	case object.TypeCommit:
		return typeCommit
	case object.TypeTree:
		return typeTree
	case object.TypeBlob:
		return typeBlob
	default:
		return typeBlob
	}
}

// typeFromNum maps a pack type number to object.Type.
func typeFromNum(n byte) object.Type {
	switch n {
	case typeCommit:
		return object.TypeCommit
	case typeTree:
		return object.TypeTree
	case typeBlob:
		return object.TypeBlob
	default:
		return object.TypeBlob
	}
}

// writeTypeSize writes the variable-length type+size header.
func writeTypeSize(w io.Writer, typ byte, size int64) {
	var first byte = typ << 4
	first |= byte(size & 0xF)
	if size > 15 {
		first |= 0x80
	}
	w.Write([]byte{first})
	size >>= 4
	for size > 0 {
		b := byte(size & 0x7F)
		size >>= 7
		if size > 0 {
			b |= 0x80
		}
		w.Write([]byte{b})
	}
}

// readTypeSize reads the variable-length type+size header.
func readTypeSize(r io.Reader) (typ byte, size int64, err error) {
	var buf [1]byte
	if _, err = io.ReadFull(r, buf[:]); err != nil {
		return
	}
	b := buf[0]
	typ = (b >> 4) & 7
	size = int64(b & 0xF)
	shift := uint(4)
	for b&0x80 != 0 {
		if _, err = io.ReadFull(r, buf[:]); err != nil {
			return
		}
		b = buf[0]
		size |= int64(b&0x7F) << shift
		shift += 7
	}
	return
}

func zlibBytes(data []byte) ([]byte, error) {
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
