// Package store provides unified object access across loose objects and
// packfiles. Commands use store.Read instead of object.Read directly so
// objects stored in packs are found transparently.
package store

import (
	"fmt"

	"go-vcs/storage/object"
	"go-vcs/storage/pack"
	"go-vcs/storage/repo"
)

// Read loads an object from the store, trying loose objects first then packs.
// Returns the object type and its raw content (without the header).
func Read(r *repo.Repo, h object.Hash) (object.Type, []byte, error) {
	// Try loose object
	if object.Exists(r, h) {
		return object.Read(r, h)
	}
	// Try packfiles
	return pack.FindPackFor(r, h)
}

// Exists reports whether an object is present in either loose storage or packs.
func Exists(r *repo.Repo, h object.Hash) bool {
	if object.Exists(r, h) {
		return true
	}
	_, _, err := pack.FindPackFor(r, h)
	return err == nil
}

// Write stores a loose object and returns its hash (delegates to object.Write).
func Write(r *repo.Repo, objType object.Type, content []byte) (object.Hash, error) {
	return object.Write(r, objType, content)
}

// FindByPrefix resolves a short hash, checking both loose objects and packs.
func FindByPrefix(r *repo.Repo, prefix string) (object.Hash, error) {
	// Try loose first
	h, err := object.FindByPrefix(r, prefix)
	if err == nil {
		return h, nil
	}
	// Scan packs for a matching hash
	packPrefix := prefix
	packs, perr := pack.ListPacks(r)
	if perr != nil {
		return object.Hash{}, fmt.Errorf("no object matches prefix %q", prefix)
	}
	var matches []object.Hash
	for _, pk := range packs {
		for _, ph := range pk.ListObjects() {
			if len(ph.String()) >= len(packPrefix) && ph.String()[:len(packPrefix)] == packPrefix {
				matches = append(matches, ph)
			}
		}
	}
	if len(matches) == 0 {
		return object.Hash{}, fmt.Errorf("no object matches prefix %q", prefix)
	}
	if len(matches) > 1 {
		return object.Hash{}, fmt.Errorf("ambiguous prefix %q (matches %d objects)", prefix, len(matches))
	}
	return matches[0], nil
}
