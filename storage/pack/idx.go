// Pack index (v2 format). The .idx file allows random access into a .pack
// file. It contains a 256-entry fanout table (bucket counts indexed by the
// first byte of each object's SHA-1), followed by sorted 20-byte object
// names, CRC-32 checksums, and 4-byte (or 8-byte for large packs) offsets
// into the packfile. Lookup is binary search on the sorted names.
package pack

import (
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"sort"

	"go-vcs/storage/object"
)

// buildIdxV2 produces a complete .idx file body for the given packed objects.
func buildIdxV2(packed []packedObject, offsets []uint32, packSHA [20]byte) []byte {
	// Build sorted list of entries by hash
	type idxEntry struct {
		hash  object.Hash
		crc32 uint32
		off   uint32
	}
	entries := make([]idxEntry, len(packed))
	for i, p := range packed {
		entries[i] = idxEntry{
			hash:  p.hash,
			crc32: crc32.ChecksumIEEE(packDataForCRC(p, offsets[i])),
			off:   offsets[i],
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].hash.String() < entries[j].hash.String()
	})

	// Any 8-byte offsets needed? (offset > 2^31)
	// For simplicity, all packs are small enough for 4-byte offsets.
	// Large offset support would require the 8-byte table.

	var buf []byte
	// Magic + version
	buf = append(buf, 0xFF, 0xF0, 0xFC, 0xCD)
	var verBuf [4]byte
	binary.BigEndian.PutUint32(verBuf[:], 2)
	buf = append(buf, verBuf[:]...)

	// Fanout table: 256 uint32 entries
	var fanout [256]uint32
	for _, e := range entries {
		bucket := e.hash[0]
		fanout[bucket]++
	}
	// Make cumulative
	for i := 1; i < 256; i++ {
		fanout[i] += fanout[i-1]
	}
	for i := 0; i < 256; i++ {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], fanout[i])
		buf = append(buf, b[:]...)
	}

	// Sorted object names (20 bytes each)
	for _, e := range entries {
		buf = append(buf, e.hash[:]...)
	}

	// CRC32 table
	for _, e := range entries {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], e.crc32)
		buf = append(buf, b[:]...)
	}

	// 4-byte pack offsets
	for _, e := range entries {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], e.off)
		buf = append(buf, b[:]...)
	}

	// Trailer: pack SHA-1 + idx SHA-1
	buf = append(buf, packSHA[:]...)
	idxChecksum := sha1.Sum(buf)
	buf = append(buf, idxChecksum[:]...)

	return buf
}

// packDataForCRC computes the CRC32 over the on-disk representation of one
// packed object (type/size header + compressed data, including base hash for REF_DELTA).
func packDataForCRC(p packedObject, offset uint32) []byte {
	var buf []byte
	// We need the raw uncompressed payload size for the type+size header
	// Recompute from the compressed data
	raw, err := zlibDecompress(p.data)
	if err != nil {
		// Fallback: use just the compressed bytes
		return p.data
	}
	var header []byte
	writeTypeSize(&headerWriter{&header}, p.typ, int64(len(raw)))
	buf = append(buf, header...)
	if p.typ == typeREFDelta {
		buf = append(buf, p.baseHash[:]...)
	}
	buf = append(buf, p.data...)
	return buf
}

// headerWriter wraps a byte slice pointer to implement io.Writer.
type headerWriter struct {
	buf *[]byte
}

func (w *headerWriter) Write(p []byte) (int, error) {
	*w.buf = append(*w.buf, p...)
	return len(p), nil
}

// LookupOffset finds the pack offset for a given object hash by binary search
// on the sorted names in the index. Returns offset and CRC, or an error if not found.
func LookupOffset(idxData []byte, hash object.Hash) (uint32, uint32, error) {
	if len(idxData) < 8 {
		return 0, 0, fmt.Errorf("idx too short")
	}
	// Verify magic + version
	if idxData[0] != 0xFF || idxData[1] != 0xF0 || idxData[2] != 0xFC || idxData[3] != 0xCD {
		return 0, 0, fmt.Errorf("bad idx magic")
	}
	version := binary.BigEndian.Uint32(idxData[4:8])
	if version != 2 {
		return 0, 0, fmt.Errorf("unsupported idx version %d", version)
	}

	// Read fanout table
	fanoutBase := 8
	fanout := make([]uint32, 256)
	for i := 0; i < 256; i++ {
		fanout[i] = binary.BigEndian.Uint32(idxData[fanoutBase+i*4:])
	}
	numObjects := fanout[255]

	// Sections after fanout
	namesBase := int(fanoutBase) + 256*4
	crcBase := namesBase + int(numObjects)*20
	off4Base := crcBase + int(numObjects)*4
	off8Base := off4Base + int(numObjects)*4
	// Binary search on sorted names
	bucket := int(hash[0])
	lo := uint32(0)
	if bucket > 0 {
		lo = fanout[bucket-1]
	}
	hi := fanout[bucket]

	for lo < hi {
		mid := (lo + hi) / 2
		name := idxData[namesBase+int(mid)*20 : namesBase+int(mid)*20+20]
		cmp := compareBytes(hash[:], name)
		if cmp < 0 {
			hi = mid
		} else if cmp > 0 {
			lo = mid + 1
		} else {
			off := binary.BigEndian.Uint32(idxData[off4Base+int(mid)*4:])
			crc := binary.BigEndian.Uint32(idxData[crcBase+int(mid)*4:])
			// If high bit set, it's an index into the 8-byte table
			if off&0x80000000 != 0 {
				idx8 := off & 0x7FFFFFFF
				if int(idx8)*8 >= len(idxData)-off8Base {
					return 0, 0, fmt.Errorf("8-byte offset index out of range")
				}
				off = uint32(binary.BigEndian.Uint64(idxData[off8Base+int(idx8)*8:]))
			}
			return off, crc, nil
		}
	}
	return 0, 0, fmt.Errorf("object not found in pack index")
}

func compareBytes(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}
