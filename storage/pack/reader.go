// Reader for packfiles. Loads objects from .pack/.idx pairs, resolving
// delta chains (following REF_DELTA bases recursively).
package pack

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go-vcs/storage/object"
	"go-vcs/storage/repo"
)

// PackReader reads objects from a single packfile.
type PackReader struct {
	packData []byte // entire .pack in memory (for simplicity)
	idxData  []byte // entire .idx in memory
}

// OpenPack loads a .pack/.idx pair by pack SHA-1 hex.
func OpenPack(r *repo.Repo, packHex string) (*PackReader, error) {
	packDir := r.Path(repo.PackDir)
	packPath := filepath.Join(packDir, "pack-"+packHex+".pack")
	idxPath := filepath.Join(packDir, "pack-"+packHex+".idx")

	packData, err := os.ReadFile(packPath)
	if err != nil {
		return nil, fmt.Errorf("read pack %s: %w", packHex, err)
	}
	idxData, err := os.ReadFile(idxPath)
	if err != nil {
		return nil, fmt.Errorf("read idx %s: %w", packHex, err)
	}
	return &PackReader{packData: packData, idxData: idxData}, nil
}

// ReadObject retrieves and returns the type and full (undeltified) content
// for the object with the given hash.
func (pr *PackReader) ReadObject(h object.Hash) (object.Type, []byte, error) {
	offset, _, err := LookupOffset(pr.idxData, h)
	if err != nil {
		return "", nil, err
	}
	return pr.readAtOffset(offset, h)
}

// readAtOffset reads a pack entry at the given byte offset.
func (pr *PackReader) readAtOffset(offset uint32, want object.Hash) (object.Type, []byte, error) {
	// Skip the 12-byte header
	// The offset stored in the index is an absolute byte position in the .pack
	// file (the first object sits at offset 12, after the 12-byte header), so
	// it must NOT be rebased by another 12 here.
	r := bytes.NewReader(pr.packData[int(offset):])
	typ, size, err := readTypeSize(r)
	if err != nil {
		return "", nil, fmt.Errorf("read type/size at offset %d: %w", offset, err)
	}

	var baseHash object.Hash
	if typ == typeREFDelta {
		// 20-byte base object hash follows the header
		var buf [20]byte
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return "", nil, err
		}
		copy(baseHash[:], buf[:])
	}

	// Read compressed data (zlib stream). We don't know the exact compressed
	// length, so decompress greedily — zlib stream ends at the next object.
	compressedData := pr.packData[12+int(offset)+int(bytesWritten(r)):]
	// Actually we need to read from r as a zlib reader directly.
	// The zlib stream will decompress to exactly `size` bytes.
	decompressed, err := zlibDecompressFromReader(r)
	if err != nil {
		return "", nil, fmt.Errorf("zlib decompress at offset %d: %w", offset, err)
	}
	_ = compressedData

	if typ == typeCommit || typ == typeTree || typ == typeBlob || typ == typeTag {
		objType := typeFromNum(typ)
		return objType, decompressed, nil
	}

	if typ == typeREFDelta {
		// Resolve the base object recursively
		baseType, baseContent, err := pr.ReadObject(baseHash)
		if err != nil {
			return "", nil, fmt.Errorf("delta base %s: %w", baseHash, err)
		}
		result, err := ApplyDelta(baseContent, decompressed)
		if err != nil {
			return "", nil, fmt.Errorf("apply delta for %s: %w", want, err)
		}
		return baseType, result, nil
	}

	if typ == typeOFSDelta {
		// We only write REF_DELTA, so OFS_DELTA should not appear.
		return "", nil, fmt.Errorf("OFS_DELTA not supported in reader")
	}

	_ = size
	return "", nil, fmt.Errorf("unknown pack type %d at offset %d", typ, offset)
}

// bytesWritten returns how many bytes the reader has consumed. Since we used
// a bytes.Reader, position = offset in the slice.
func bytesWritten(r *bytes.Reader) int64 {
	return r.Size() - int64(r.Len())
}

// zlibDecompressFromReader decompresses a zlib stream from the reader position.
func zlibDecompressFromReader(r io.Reader) ([]byte, error) {
	zr, err := zlib.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// ListObjects returns all object hashes in this pack.
func (pr *PackReader) ListObjects() []object.Hash {
	if len(pr.idxData) < 8 {
		return nil
	}
	fanoutBase := 8
	fanout := make([]uint32, 256)
	for i := 0; i < 256; i++ {
		fanout[i] = readUint32BE(pr.idxData[fanoutBase+i*4:])
	}
	numObjects := fanout[255]
	namesBase := fanoutBase + 256*4

	hashes := make([]object.Hash, numObjects)
	for i := uint32(0); i < numObjects; i++ {
		copy(hashes[i][:], pr.idxData[namesBase+int(i)*20:namesBase+int(i)*20+20])
	}
	return hashes
}

func readUint32BE(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// FindPackFor checks all packs in the repo for an object.
// Returns the type and content, or an error if not found in any pack.
func FindPackFor(r *repo.Repo, h object.Hash) (object.Type, []byte, error) {
	packDir := r.Path(repo.PackDir)
	entries, err := os.ReadDir(packDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("object %s not found", h)
		}
		return "", nil, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".pack") {
			continue
		}
		packHex := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "pack-"), ".pack")
		pr, err := OpenPack(r, packHex)
		if err != nil {
			continue
		}
		typ, content, err := pr.ReadObject(h)
		if err == nil {
			return typ, content, nil
		}
	}
	return "", nil, fmt.Errorf("object %s not found in any pack", h)
}

// ListPacks opens all pack readers in the repo's pack directory.
func ListPacks(r *repo.Repo) ([]*PackReader, error) {
	packDir := r.Path(repo.PackDir)
	entries, err := os.ReadDir(packDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var readers []*PackReader
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".pack") {
			continue
		}
		packHex := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "pack-"), ".pack")
		pr, err := OpenPack(r, packHex)
		if err != nil {
			continue
		}
		readers = append(readers, pr)
	}
	return readers, nil
}
