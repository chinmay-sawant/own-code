package multiroot

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	// Suffix marks a manifest file name.
	Suffix = ".own-workspace.json"
	// Version is the newest manifest schema this build reads and writes.
	Version = 1
)

// ErrNewerVersion reports a manifest written by a newer build. Load rejects it
// and Save refuses to replace it.
var ErrNewerVersion = errors.New("workspace file was saved by a newer own-code")

// Folder is one member. In memory Path is absolute (or ssh://); in the file it
// is slash-relative to the manifest directory when portable.
type Folder struct {
	ID   RootID `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Manifest is the shareable workspace definition, in display order. It holds no
// sessions, credentials, history or machine settings; those stay in the user
// config directory, keyed by the manifest path.
type Manifest struct {
	Version int      `json:"version"`
	Folders []Folder `json:"folders"`
}

// IsManifestPath reports whether path is named like a manifest.
func IsManifestPath(path string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(path)), Suffix)
}

func readManifest(path string) (Manifest, error) {
	var m Manifest
	data, err := os.ReadFile(path) //nolint:gosec // the user names the manifest
	if err != nil {
		return m, fmt.Errorf("workspace file: %w", err)
	}
	// Read the version alone first: a newer schema may not fit Manifest.
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return m, fmt.Errorf("workspace file %s: %w", path, err)
	}
	if head.Version > Version {
		return m, fmt.Errorf("%s: %w (version %d)", path, ErrNewerVersion, head.Version)
	}
	if head.Version < 1 {
		return m, fmt.Errorf("workspace file %s: missing version", path)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("workspace file %s: %w", path, err)
	}
	return m, nil
}

// Load reads and validates a manifest and makes folder paths absolute. Missing
// folders are not an error here.
func Load(path string) (Manifest, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("workspace file: %w", err)
	}
	m, err := readManifest(abs)
	if err != nil {
		return Manifest{}, err
	}
	seen := map[RootID]bool{}
	for i := range m.Folders {
		f := &m.Folders[i]
		if !f.ID.Valid() || seen[f.ID] {
			return Manifest{}, fmt.Errorf("workspace file %s: folder %d has a missing, invalid or repeated id", path, i+1)
		}
		seen[f.ID] = true
		if strings.TrimSpace(f.Path) == "" {
			return Manifest{}, fmt.Errorf("workspace file %s: folder %q has no path", path, f.ID)
		}
		if !remote.IsSSHPath(f.Path) {
			p := filepath.FromSlash(f.Path)
			if !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(abs), p)
			}
			f.Path = filepath.Clean(p)
		}
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
	}
	return m, nil
}

// Save writes m to path through a temporary file. Folders inside the manifest
// directory, or beside it, are stored relative; others stay absolute. An
// existing file from a newer version is left untouched.
func Save(path string, m Manifest) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("workspace file: %w", err)
	}
	if _, err := readManifest(abs); errors.Is(err, ErrNewerVersion) {
		return err
	}
	out := Manifest{Version: Version, Folders: append([]Folder{}, m.Folders...)}
	for i := range out.Folders {
		out.Folders[i].Path = portablePath(filepath.Dir(abs), out.Folders[i].Path)
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("workspace file: %w", err)
	}
	if err := remote.WriteFileAtomic(abs, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("workspace file: %w", err)
	}
	return nil
}

// portablePath keeps a relative form that climbs at most one level. Anything
// further depends on this machine's layout.
func portablePath(base, path string) string {
	if remote.IsSSHPath(path) || !filepath.IsAbs(path) {
		return path
	}
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return path
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, "../../") || rel == "../.." {
		return path
	}
	return rel
}
