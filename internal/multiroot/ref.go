// Package multiroot describes a workspace made of several folders: stable root
// identity, file references, the on-disk manifest and path canonicalisation.
// It knows nothing about the editor and never writes into a member folder.
//
// Identity rules every consumer relies on:
//   - A RootID never changes when a folder is renamed or reordered. Keys that
//     are stored or used in maps use the ID, never the display name.
//   - A workspace path is "<rootID>/<slash-relative path>"; the bare "<rootID>"
//     names the folder itself. FileRef is the parsed form.
package multiroot

import (
	"fmt"
	"strings"
)

// RootID is the stable identity of one workspace folder. It is a single path
// segment of lower-case letters, digits, '-' and '_'.
type RootID string

// Valid reports whether id can prefix a workspace path.
func (id RootID) Valid() bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// NewID derives a readable ID from a folder name that no entry of taken uses.
// Call it once when a folder is added; the manifest keeps the result.
func NewID(name string, taken map[RootID]bool) RootID {
	slug := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "root"
	}
	if len(slug) > 48 {
		slug = slug[:48]
	}
	id := RootID(slug)
	for n := 2; taken[id]; n++ {
		id = RootID(fmt.Sprintf("%s-%d", slug, n))
	}
	return id
}

// FileRef names a file or folder inside one root. It is comparable, so it can
// key a map. Path is slash-relative and empty for the root folder.
type FileRef struct {
	Root RootID
	Path string
}

// String is the workspace path form of r.
func (r FileRef) String() string {
	if r.Path == "" {
		return string(r.Root)
	}
	return string(r.Root) + "/" + r.Path
}

// ParseRef splits a workspace path. It rejects absolute paths, "." and ".."
// segments and empty segments, so a ref can never leave its root.
func ParseRef(path string) (FileRef, bool) {
	id, rel, nested := strings.Cut(path, "/")
	if !RootID(id).Valid() || (nested && rel == "") {
		return FileRef{}, false
	}
	if nested {
		for _, part := range strings.Split(rel, "/") {
			if part == "" || part == "." || part == ".." {
				return FileRef{}, false
			}
		}
	}
	return FileRef{Root: RootID(id), Path: rel}, true
}
