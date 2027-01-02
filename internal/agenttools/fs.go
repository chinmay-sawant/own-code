package agenttools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/remote"

	"github.com/chinmay-sawant/own-code/internal/sensitive"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

const (
	maxReadBytes     = 64 * 1024
	maxListEntries   = 500
	maxSearchResults = 100
	maxSearchFile    = 1 << 20
	maxSearchPattern = 512
	maxPathLen       = 1024
)

// cleanRel lexically validates a workspace-relative path: no absolute paths,
// volumes, NULs, or traversal.
func cleanRel(p string) (string, error) {
	if p == "" {
		p = "."
	}
	if len(p) > maxPathLen || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: bad path", ErrInvalidArgs)
	}
	if filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return "", fmt.Errorf("%w: absolute path %q", ErrOutside, p)
	}
	c := filepath.Clean(filepath.FromSlash(strings.ReplaceAll(p, `\`, "/")))
	if c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: traversal in %q", ErrOutside, p)
	}
	for _, part := range strings.Split(c, string(filepath.Separator)) {
		if part == ".." {
			return "", fmt.Errorf("%w: traversal in %q", ErrOutside, p)
		}
	}
	return c, nil
}

func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

// resolve joins rel to the captured root, resolves symlinks, and rechecks
// containment. Called immediately before every filesystem access.
func (r *registry) resolve(rel string) (string, error) {
	real, err := remote.EvalSymlinks(filepath.Join(r.root, rel))
	if err != nil {
		return "", err
	}
	if !within(r.root, real) {
		return "", fmt.Errorf("%w: %q resolves outside the worktree", ErrOutside, rel)
	}
	if r.hideState != "" {
		if state, err := remote.EvalSymlinks(r.hideState); err == nil && within(state, real) {
			return "", fmt.Errorf("%w: %q is the app's private folder", ErrSensitive, rel)
		}
	}
	return real, nil
}

// ErrSensitive is returned when a path names a secret-bearing or git-ignored file.
var ErrSensitive = errors.New("agenttools: path is sensitive or git-ignored and excluded from agent access")

type ignoredSnapshot struct {
	mu   sync.Mutex
	set  []string
	done bool
}

func (r *registry) ignoredSet(ctx context.Context) ([]string, error) {
	s := r.ignored
	if s == nil {
		return ignoredSet(ctx, r.root)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.done {
		set, err := ignoredSet(ctx, r.root)
		if err != nil {
			return nil, err // try again on the next call
		}
		s.set, s.done = set, true
	}
	return s.set, nil
}

// ErrIgnoredUnknown is returned when git cannot say which files of a repository
// are ignored: reading on would expose them.
var ErrIgnoredUnknown = errors.New("agenttools: could not list git-ignored files, so project files are not read")

// ignoredSet lists git-ignored files and directories (slash paths; dirs end
// in "/") under root. It is empty outside a git repository, and an error when
// git fails inside one.
func ignoredSet(ctx context.Context, root string) ([]string, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name, args := ignoredCommand(runtime.GOOS, root)
	cmd := remote.CommandContext(cctx, name, args...) //nolint:gosec // fixed launcher and subcommand; the root is the operator's own
	hideConsoleWindow(cmd.Cmd)
	out, err := cmd.Output()
	if err != nil {
		if inRepository(root) {
			return nil, ErrIgnoredUnknown
		}
		return nil, nil
	}
	var set []string
	for _, e := range strings.Split(string(out), "\x00") {
		if e != "" {
			set = append(set, e)
		}
	}
	return set, nil
}

// ignoredCommand is the listing command for root. A Windows process runs git
// inside the distro for a \\wsl$ folder, as the app's other git calls do.
func ignoredCommand(goos, root string) (string, []string) {
	list := []string{"ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory"}
	if goos == "windows" && !remote.IsRemotePath(root) {
		if distro, sub, ok := wsl.ParseWSLRoot(root); ok {
			return "wsl.exe", append([]string{"-d", distro, "--exec", "git", "-C", sub}, list...)
		}
	}
	return "git", append([]string{"-C", root}, list...)
}

// inRepository reports whether root or a folder above it is a git checkout:
// a .git file (linked worktree), or a .git folder with a HEAD.
func inRepository(root string) bool {
	for dir := root; ; {
		git := filepath.Join(dir, ".git")
		if st, err := remote.Stat(git); err == nil {
			if !st.IsDir() {
				return true
			}
			if _, err := remote.Stat(filepath.Join(git, "HEAD")); err == nil {
				return true
			}
		}
		up := filepath.Dir(dir)
		if up == dir {
			return false
		}
		dir = up
	}
}

func isIgnored(set []string, rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, e := range set {
		if e == rel || (strings.HasSuffix(e, "/") && (rel+"/" == e || strings.HasPrefix(rel+"/", e))) {
			return true
		}
	}
	return false
}

// blocked reports whether rel (workspace-relative) must be hidden from the model.
func blocked(set []string, rel string) bool {
	return rel != "." && (sensitive.Path(rel) || isIgnored(set, rel))
}

func schema(s string) json.RawMessage { return json.RawMessage(s) }

type readArgs struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
}

func readFileTool() tool {
	return tool{
		spec: Spec{
			Name:        ToolReadFile,
			Description: "Read a UTF-8 text file inside the workspace (relative path). Returns up to 64 KiB from byte offset.",
			Schema:      schema(`{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer","minimum":0}},"required":["path"],"additionalProperties":false}`),
		},
		prepare: func(r *registry, raw json.RawMessage) (any, string, func(context.Context) (Output, error), error) {
			var a readArgs
			if err := decodeStrict(raw, &a); err != nil {
				return nil, "", nil, err
			}
			if a.Path == "" || a.Offset < 0 {
				return nil, "", nil, fmt.Errorf("%w: path required, offset >= 0", ErrInvalidArgs)
			}
			rel, err := cleanRel(a.Path)
			if err != nil {
				return nil, "", nil, err
			}
			a.Path = filepath.ToSlash(rel)
			run := func(ctx context.Context) (Output, error) {
				start := time.Now()
				real, err := r.resolve(rel)
				if err != nil {
					return Output{}, err
				}
				set, err := r.ignoredSet(ctx)
				if err != nil {
					return Output{}, err
				}
				if rr, e := filepath.Rel(r.root, real); blocked(set, rel) || (e == nil && blocked(set, rr)) {
					return Output{}, fmt.Errorf("%w: %s", ErrSensitive, a.Path)
				}
				st, err := remote.Stat(real)
				if err != nil {
					return Output{}, err
				}
				if !st.Mode().IsRegular() {
					return Output{}, fmt.Errorf("%w: not a regular file", ErrInvalidArgs)
				}
				if a.Offset < 0 {
					return Output{}, fmt.Errorf("%w: negative offset", ErrInvalidArgs)
				}
				all, err := remote.ReadFileCapped(real, a.Offset+maxReadBytes+1)
				if err != nil {
					return Output{}, err
				}
				var buf []byte
				if a.Offset < int64(len(all)) {
					buf = all[a.Offset:]
				}
				trunc := len(buf) > maxReadBytes
				if trunc {
					buf = buf[:maxReadBytes]
				}
				if bytes.IndexByte(buf, 0) >= 0 {
					return Output{}, fmt.Errorf("%w: binary file", ErrInvalidArgs)
				}
				text := strings.ToValidUTF8(string(buf), "�")
				if trunc {
					text += fmt.Sprintf("\n[truncated: read limit %d bytes; continue with offset=%d]", maxReadBytes, a.Offset+int64(len(buf)))
				}
				return Output{Text: text, Truncated: trunc, Duration: time.Since(start)}, nil
			}
			return a, "read " + a.Path, run, nil
		},
	}
}

type listArgs struct {
	Path string `json:"path,omitempty"`
}

func listFilesTool() tool {
	return tool{
		spec: Spec{
			Name:        ToolListFiles,
			Description: "List entries of a directory inside the workspace (relative path, default '.').",
			Schema:      schema(`{"type":"object","properties":{"path":{"type":"string"}},"additionalProperties":false}`),
		},
		prepare: func(r *registry, raw json.RawMessage) (any, string, func(context.Context) (Output, error), error) {
			var a listArgs
			if err := decodeStrict(raw, &a); err != nil {
				return nil, "", nil, err
			}
			rel, err := cleanRel(a.Path)
			if err != nil {
				return nil, "", nil, err
			}
			a.Path = filepath.ToSlash(rel)
			run := func(ctx context.Context) (Output, error) {
				start := time.Now()
				real, err := r.resolve(rel)
				if err != nil {
					return Output{}, err
				}
				set, err := r.ignoredSet(ctx)
				if err != nil {
					return Output{}, err
				}
				if blocked(set, rel) {
					return Output{}, fmt.Errorf("%w: %s", ErrSensitive, a.Path)
				}
				ents, err := remote.ReadDir(real)
				if err != nil {
					return Output{}, err
				}
				kept := ents[:0:0]
				for _, e := range ents {
					if !blocked(set, filepath.Join(rel, e.Name())) {
						kept = append(kept, e)
					}
				}
				ents = kept
				var sb strings.Builder
				trunc := false
				for i, e := range ents {
					if i >= maxListEntries {
						trunc = true
						fmt.Fprintf(&sb, "[truncated: more than %d entries]\n", maxListEntries)
						break
					}
					name := e.Name()
					if e.IsDir() {
						name += "/"
					}
					sb.WriteString(name + "\n")
				}
				return Output{Text: sb.String(), Truncated: trunc, Duration: time.Since(start)}, nil
			}
			return a, "list " + a.Path, run, nil
		},
	}
}

type searchArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
}

func searchFilesTool() tool {
	return tool{
		spec: Spec{
			Name:        ToolSearchFiles,
			Description: "Search workspace text files for a literal substring. Returns path:line: text matches.",
			Schema:      schema(`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"}},"required":["pattern"],"additionalProperties":false}`),
		},
		prepare: func(r *registry, raw json.RawMessage) (any, string, func(context.Context) (Output, error), error) {
			var a searchArgs
			if err := decodeStrict(raw, &a); err != nil {
				return nil, "", nil, err
			}
			if a.Pattern == "" || len(a.Pattern) > maxSearchPattern {
				return nil, "", nil, fmt.Errorf("%w: pattern required (max %d bytes)", ErrInvalidArgs, maxSearchPattern)
			}
			rel, err := cleanRel(a.Path)
			if err != nil {
				return nil, "", nil, err
			}
			a.Path = filepath.ToSlash(rel)
			run := func(ctx context.Context) (Output, error) {
				start := time.Now()
				real, err := r.resolve(rel)
				if err != nil {
					return Output{}, err
				}
				set, err := r.ignoredSet(ctx)
				if err != nil {
					return Output{}, err
				}
				if blocked(set, rel) {
					return Output{}, fmt.Errorf("%w: %s", ErrSensitive, a.Path)
				}
				var sb strings.Builder
				n := 0
				trunc := false
				errStop := fmt.Errorf("stop")
				walkErr := remote.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return nil
					}
					if cerr := ctx.Err(); cerr != nil {
						return cerr
					}
					if wr, e := filepath.Rel(r.root, p); e == nil && blocked(set, wr) {
						if d.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if d.IsDir() {
						if d.Name() == ".git" {
							return filepath.SkipDir
						}
						return nil
					}
					if !d.Type().IsRegular() { // skips symlinks
						return nil
					}
					if info, err := d.Info(); err != nil || info.Size() > maxSearchFile {
						return nil
					}
					data, err := remote.ReadFile(p)
					if err != nil || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
						return nil
					}
					relp, _ := filepath.Rel(r.root, p)
					for i, line := range strings.Split(string(data), "\n") {
						if strings.Contains(line, a.Pattern) {
							if n >= maxSearchResults {
								trunc = true
								return errStop
							}
							if len(line) > 300 {
								line = line[:300] + "..."
							}
							fmt.Fprintf(&sb, "%s:%d: %s\n", filepath.ToSlash(relp), i+1, strings.TrimRight(line, "\r"))
							n++
						}
					}
					return nil
				})
				if walkErr != nil && walkErr != errStop {
					return Output{}, walkErr
				}
				if trunc {
					fmt.Fprintf(&sb, "[truncated: more than %d matches]\n", maxSearchResults)
				}
				return Output{Text: sb.String(), Truncated: trunc, Duration: time.Since(start)}, nil
			}
			return a, "search " + a.Path + " for " + fmt.Sprintf("%q", a.Pattern), run, nil
		},
	}
}
