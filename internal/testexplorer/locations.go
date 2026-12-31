package testexplorer

import (
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

var (
	// A location that opens the line may contain spaces, as compiler, t.Log,
	// panic and testify ("Error Trace:") output does.
	leadingLocation = regexp.MustCompile(`^\s*(?:Error Trace:\s*)?((?:ssh://[^/\s]+|[A-Za-z]:)?[^:\t]*?\.go):(\d+)(?::(\d+))?`)
	// Anywhere else a path ends at whitespace.
	inlineLocation = regexp.MustCompile(`((?:ssh://[^/\s]+|\b[A-Za-z]:)?[^\s:"'()\[\]=]+\.go):(\d+)(?::(\d+))?`)
)

func position(m []string) Position {
	line, _ := strconv.Atoi(m[2])
	col, _ := strconv.Atoi(m[3])
	return Position{File: m[1], Line: line, Column: col}
}

// Locations returns the file:line[:column] references in one output line, with
// paths as printed.
func Locations(line string) []Position {
	var out []Position
	if m := leadingLocation.FindStringSubmatch(line); m != nil {
		// "see x.go:3" is prose; a spaced path has a directory separator.
		if !strings.Contains(m[1], " ") || strings.ContainsAny(m[1], `/\`) {
			out = append(out, position(m))
			line = line[len(m[0]):]
		}
	}
	for _, m := range inlineLocation.FindAllStringSubmatch(line, -1) {
		out = append(out, position(m))
	}
	return out
}

func isDriveOrUNC(p string) bool {
	return (len(p) > 2 && p[1] == ':' && (p[2] == '/' || p[2] == '\\')) || strings.HasPrefix(p, `\\`)
}

// ResolvePath turns a path printed by a go process running for base into a
// path the workspace can open. When base is remote, host paths are mapped back
// to their ssh:// or \\wsl$ form.
func ResolvePath(base, file string) string {
	if strings.HasPrefix(file, "ssh://") || isDriveOrUNC(file) {
		return file
	}
	if host, ok := remote.HostPath(base); ok && remote.IsRemotePath(base) {
		if !path.IsAbs(file) {
			file = path.Join(host, file)
		}
		return remote.UIPathFor(base, file)
	}
	if filepath.IsAbs(file) {
		return filepath.Clean(file)
	}
	return filepath.Join(base, file)
}

// Location is where to jump for a result: its first failure position, or else
// the declaration of the test (or of the parent test of a dynamic subtest).
func Location(c Catalog, r Result) (Position, bool) {
	if len(r.Failures) > 0 {
		return r.Failures[0], true
	}
	_, p, ok := findPackage(c, pkgKey{r.ID.Module, r.ID.Package})
	if !ok {
		return Position{}, false
	}
	for name := r.ID.Name; name != ""; {
		for _, t := range p.Tests {
			if t.ID.Name == name && t.Pos.File != "" {
				return t.Pos, true
			}
		}
		name = name[:max(strings.LastIndexByte(name, '/'), 0)]
	}
	return Position{}, false
}
