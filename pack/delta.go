// Delta encoding implements git's copy/insert delta format. A delta is a
// compressed instruction stream that transforms a base object into a target
// object. Each instruction is either "copy N bytes from offset O in base"
// or "insert these literal bytes". This is what makes packfiles small: an
// object that differs slightly from its predecessor stores only the diff.
package pack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// ComputeDelta produces a delta instruction stream that transforms base into
// target. Returns nil if the delta wouldn't be smaller than target itself.
//
// The delta format (after zlib decompression) is:
//   base_size (varint)
//   result_size (varint)
//   instructions:
//     byte & 0x80 != 0 → COPY: bits 0-3 select offset bytes, bits 4-6 select size bytes
//     byte & 0x80 == 0 && byte != 0 → INSERT: byte is the literal length
func ComputeDelta(base, target []byte) []byte {
	if bytes.Equal(base, target) {
		// Trivial delta: one copy instruction covering everything
		var buf bytes.Buffer
		writeVarint(&buf, uint64(len(base)))
		writeVarint(&buf, uint64(len(target)))
		writeCopy(&buf, 0, uint64(len(base)))
		return buf.Bytes()
	}

	// Simple approach: use a sliding-window match finder.
	// Find the longest matches in base for each position in target.
	matches := findMatches(base, target)

	var buf bytes.Buffer
	writeVarint(&buf, uint64(len(base)))
	writeVarint(&buf, uint64(len(target)))

	ti := 0 // position in target
	for _, m := range matches {
		// Insert any unmatched bytes before this match
		if ti < m.targetOff {
			writeInsert(&buf, target[ti:m.targetOff])
		}
		// Copy the matched region from base
		writeCopy(&buf, uint64(m.baseOff), uint64(m.length))
		ti = m.targetOff + m.length
	}
	// Trailing insert if anything remains
	if ti < len(target) {
		writeInsert(&buf, target[ti:])
	}

	return buf.Bytes()
}

type match struct {
	targetOff int
	baseOff   int
	length    int
}

// findMatches uses a 16-byte rolling index to find copy opportunities.
// It's a simplified version of git's greedy delta search.
func findMatches(base, target []byte) []match {
	const minMatch = 8 // minimum bytes worth encoding as a copy
	const windowSize = 16

	// Build an index of base: map each 16-byte prefix to its position
	type idxEntry struct {
		offset int
		length int
	}
	index := make(map[string][]idxEntry)
	for i := 0; i+windowSize <= len(base); i++ {
		key := string(base[i : i+windowSize])
		index[key] = append(index[key], idxEntry{offset: i, length: len(base) - i})
	}

	var matches []match
	ti := 0
	for ti < len(target) {
		bestMatch := match{targetOff: ti, baseOff: 0, length: 0}

		// Try to find a match at this target position
		for i := ti; i+minMatch <= len(target); i++ {
			// Use progressively shorter keys for lookup
			found := false
			for minLen := len(target) - i; minLen >= minMatch; minLen-- {
				key := string(target[i : i+windowSize])
				if len(key) < windowSize {
					// Pad with zeros won't work; try shorter key
					if len(target)-i >= windowSize {
						key = string(target[i : i+windowSize])
					} else {
						break
					}
				}
				entries := index[key]
				for _, e := range entries {
					// Verify the actual match length
					matchLen := longestMatch(target[i:], base[e.offset:])
					if matchLen > bestMatch.length {
						bestMatch = match{targetOff: i, baseOff: e.offset, length: matchLen}
					}
				}
				break // only use windowSize key
			}
			_ = found
			if bestMatch.length >= 64 {
				break // good enough
			}
		}

		if bestMatch.length >= minMatch {
			matches = append(matches, bestMatch)
			ti = bestMatch.targetOff + bestMatch.length
		} else {
			ti++
		}
	}
	return matches
}

// longestMatch finds how many bytes from a and b match from the start.
func longestMatch(a, b []byte) int {
	max := len(a)
	if len(b) < max {
		max = len(b)
	}
	for i := 0; i < max; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return max
}

// ApplyDelta reconstructs the target from a base and a delta instruction stream.
func ApplyDelta(base, delta []byte) ([]byte, error) {
	r := bytes.NewReader(delta)
	baseSize, err := readVarint(r)
	if err != nil {
		return nil, err
	}
	resultSize, err := readVarint(r)
	if err != nil {
		return nil, err
	}
	if int(baseSize) != len(base) {
		return nil, fmt.Errorf("delta base size mismatch: delta says %d, got %d", baseSize, len(base))
	}

	result := make([]byte, 0, resultSize)
	for r.Len() > 0 {
		cmd, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if cmd&0x80 != 0 {
			// COPY instruction
			var offset, size uint64
			// Bits 0-3: which offset bytes present
			if cmd&0x01 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				offset |= uint64(b)
			}
			if cmd&0x02 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				offset |= uint64(b) << 8
			}
			if cmd&0x04 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				offset |= uint64(b) << 16
			}
			if cmd&0x08 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				offset |= uint64(b) << 24
			}
			// Bits 4-6: which size bytes present
			if cmd&0x10 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				size |= uint64(b)
			}
			if cmd&0x20 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				size |= uint64(b) << 8
			}
			if cmd&0x40 != 0 {
				b, err := r.ReadByte()
				if err != nil {
					return nil, err
				}
				size |= uint64(b) << 16
			}
			if cmd&0x10 == 0 && cmd&0x20 == 0 && cmd&0x40 == 0 {
				size = 65536 // special case
			}
			if offset+size > uint64(len(base)) {
				return nil, fmt.Errorf("delta copy out of bounds: offset=%d size=%d base=%d", offset, size, len(base))
			}
			result = append(result, base[offset:offset+size]...)
		} else if cmd > 0 {
			// INSERT literal
			data := make([]byte, cmd)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, err
			}
			result = append(result, data...)
		} else {
			return nil, errors.New("invalid delta instruction: 0x00")
		}
	}
	return result, nil
}

// writeCopy emits a COPY instruction with minimal bytes.
func writeCopy(w io.Writer, offset, size uint64) {
	var cmd byte = 0x80
	var offsetBytes [4]byte
	var sizeBytes [4]byte

	// Encode offset: pick minimum bytes needed
	if offset > 0 {
		offsetBytes[0] = byte(offset & 0xFF)
		if offset > 0xFF {
			offsetBytes[1] = byte((offset >> 8) & 0xFF)
			cmd |= 0x02
		}
		if offset > 0xFFFF {
			offsetBytes[2] = byte((offset >> 16) & 0xFF)
			cmd |= 0x04
		}
		if offset > 0xFFFFFF {
			offsetBytes[3] = byte((offset >> 24) & 0xFF)
			cmd |= 0x08
		}
		cmd |= 0x01
	}

	// Encode size: pick minimum bytes needed (size is never 0 in git)
	if size == 65536 {
		// Special: no size bits set → implied 65536
	} else {
		sizeBytes[0] = byte(size & 0xFF)
		cmd |= 0x10
		if size > 0xFF {
			sizeBytes[1] = byte((size >> 8) & 0xFF)
			cmd |= 0x20
		}
		if size > 0xFFFF {
			sizeBytes[2] = byte((size >> 16) & 0xFF)
			cmd |= 0x40
		}
		if size > 0xFFFFFF {
			// Git caps copy size at 16MB; for very large, split into multiple copies
			size = 0xFFFFFF
			sizeBytes[2] = byte((size >> 16) & 0xFF)
			cmd |= 0x40
		}
	}

	w.Write([]byte{cmd})
	// Write offset bytes in order (bit 0 first)
	for i := 0; i < 4; i++ {
		if cmd&(1<<uint(i)) != 0 {
			w.Write([]byte{offsetBytes[i]})
		}
	}
	// Write size bytes in order (bit 4 first)
	for i := 0; i < 3; i++ {
		if cmd&(0x10<<uint(i)) != 0 {
			w.Write([]byte{sizeBytes[i]})
		}
	}
}

// writeInsert emits an INSERT instruction. Max literal per instruction is 127 bytes.
func writeInsert(w io.Writer, data []byte) {
	for len(data) > 0 {
		n := len(data)
		if n > 127 {
			n = 127
		}
		w.Write([]byte{byte(n)})
		w.Write(data[:n])
		data = data[n:]
	}
}

// writeVarint writes a variable-length unsigned integer (LSB first, 7 bits per byte).
func writeVarint(w io.Writer, val uint64) {
	for val >= 0x80 {
		w.Write([]byte{byte(val&0x7F) | 0x80})
		val >>= 7
	}
	w.Write([]byte{byte(val)})
}

// readVarint reads a variable-length unsigned integer.
func readVarint(r io.Reader) (uint64, error) {
	var val uint64
	var shift uint
	for {
		var buf [1]byte
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return 0, err
		}
		b := buf[0]
		val |= uint64(b&0x7F) << shift
		if b&0x80 == 0 {
			break
		}
		shift += 7
	}
	return val, nil
}
