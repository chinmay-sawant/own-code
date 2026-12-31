package multiroot

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// Root is one folder of an open workspace.
type Root struct {
	ID   RootID
	Name string
	// Dir is the path used for I/O, as the manifest names it (absolute or ssh://).
	Dir string
	// Duplicate is the earlier root that is the same folder under another
	// spelling or symlink. A duplicate must not be loaded or written.
	Duplicate RootID
	// Parent is the closest root that contains this one, if roots are nested.
	Parent RootID

	parts []string // canonical segments of Dir
}

// Registry resolves paths against the roots of one workspace. It is immutable
// after NewRegistry, so background goroutines may read it.
type Registry struct {
	roots []Root
	// fold compares local paths without case (Windows and macOS).
	fold bool
}

// canonicalParts is the comparable form of a directory or file path: symlinks
// resolved as far as the path exists, separators normalised, and the owning
// filesystem as the first segment so equal paths on two hosts stay distinct.
// ssh paths are compared lexically; no connection is made.
func canonicalParts(p string) []string {
	if target, sub, ok := remote.ParseSSHPath(p); ok {
		user, host, found := strings.Cut(target, "@")
		if !found {
			user, host = "", target
		}
		host = strings.TrimSuffix(strings.ToLower(host), ":22")
		return append([]string{"ssh:" + user + "@" + host}, splitParts(path.Clean("/"+sub))...)
	}
	if distro, sub, ok := wsl.ParseWSLRoot(p); ok {
		return append([]string{"wsl:" + strings.ToLower(distro)}, splitParts(path.Clean("/"+sub))...)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	return append([]string{"local:"}, splitParts(filepath.ToSlash(evalExisting(abs)))...)
}

// evalExisting resolves symlinks of the longest existing prefix of abs.
func evalExisting(abs string) string {
	rest := ""
	for cur := abs; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func splitParts(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

// NewRegistry builds the registry in the given order and marks duplicate and
// nested folders.
func NewRegistry(folders []Folder) *Registry {
	g := &Registry{fold: runtime.GOOS == "windows" || runtime.GOOS == "darwin"}
	for _, f := range folders {
		r := Root{ID: f.ID, Name: f.Name, Dir: f.Path, parts: canonicalParts(f.Path)}
		info := statLocal(f.Path)
		for _, old := range g.roots {
			same := len(old.parts) == len(r.parts) && g.hasPrefix(r.parts, old.parts)
			// SameFile catches case-insensitive mounts and bind mounts.
			if other := statLocal(old.Dir); !same && info != nil && other != nil {
				same = os.SameFile(info, other)
			}
			if same && old.Duplicate == "" {
				r.Duplicate = old.ID
				break
			}
		}
		g.roots = append(g.roots, r)
	}
	for i := range g.roots {
		best := 0
		for _, other := range g.roots {
			n := len(other.parts)
			if other.Duplicate == "" && n < len(g.roots[i].parts) && n > best && g.hasPrefix(g.roots[i].parts, other.parts) {
				best, g.roots[i].Parent = n, other.ID
			}
		}
	}
	return g
}

func statLocal(p string) os.FileInfo {
	if remote.IsSSHPath(p) || remote.IsRemotePath(p) {
		return nil
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil
	}
	return info
}

// hasPrefix reports whether parts starts with prefix on whole segments.
func (g *Registry) hasPrefix(parts, prefix []string) bool {
	if len(parts) < len(prefix) {
		return false
	}
	for i, want := range prefix {
		if parts[i] == want {
			continue
		}
		// Case folding applies to local paths only; Linux guests and ssh
		// hosts are case sensitive.
		if !g.fold || parts[0] != "local:" || !strings.EqualFold(parts[i], want) {
			return false
		}
	}
	return true
}

// Roots returns a copy of the roots in manifest order.
func (g *Registry) Roots() []Root { return append([]Root(nil), g.roots...) }

// Root finds one root by ID.
func (g *Registry) Root(id RootID) (Root, bool) {
	for _, r := range g.roots {
		if r.ID == id {
			return r, true
		}
	}
	return Root{}, false
}

// Match finds the root owning an absolute or ssh:// path. The deepest root
// wins, so a nested folder owns its own files.
func (g *Registry) Match(abs string) (FileRef, bool) {
	if !filepath.IsAbs(abs) && !remote.IsSSHPath(abs) {
		return FileRef{}, false
	}
	parts := canonicalParts(abs)
	var ref FileRef
	best := 0
	for _, r := range g.roots {
		if r.Duplicate == "" && len(r.parts) > best && g.hasPrefix(parts, r.parts) {
			best = len(r.parts)
			ref = FileRef{Root: r.ID, Path: strings.Join(parts[best:], "/")}
		}
	}
	return ref, best > 0
}
