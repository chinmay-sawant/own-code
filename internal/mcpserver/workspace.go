package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

const (
	maxFiles     = 20000
	maxFileBytes = 4 << 20
)

var (
	errRefused = errors.New("path is outside the project, sensitive, git-ignored or not a readable file")
	errNotGit  = errors.New("the project folder is not inside a git repository")
)

type workspace struct {
	dir  string // absolute, symlinks resolved
	root *os.Root
}

func openWorkspace(dir string) (*workspace, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("root: %w", err)
	}
	return &workspace{dir: abs, root: root}, nil
}

func (w *workspace) close() { _ = w.root.Close() }

// clean turns a caller's path into a slash-separated path below the root.
func clean(p string) (string, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	if p == "" {
		return ".", nil
	}
	if strings.ContainsRune(p, 0) || !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", errRefused
	}
	p = path.Clean(p)
	if p != "." && sensitive.Path(p) {
		return "", errRefused
	}
	return p, nil
}

// files lists what the tools may see: tracked and untracked, not ignored,
// not sensitive. Outside git it walks the folder.
func (w *workspace) files(ctx context.Context) ([]string, error) {
	var names []string
	if w.inGit(ctx) {
		out, err := w.git(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err != nil {
			return nil, err
		}
		names = strings.Split(string(out), "\x00")
	} else {
		err := fs.WalkDir(w.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case err != nil:
				return nil
			case d.IsDir() && p != "." && (d.Name() == ".git" || d.Name() == "node_modules" || sensitive.Name(d.Name())):
				return fs.SkipDir
			case !d.IsDir():
				names = append(names, p)
			}
			if len(names) >= maxFiles {
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == "" || sensitive.Path(n) })
	slices.Sort(names)
	names = slices.Compact(names)
	return names[:min(len(names), maxFiles)], nil
}

// read returns a listed regular file. A symlink is followed only to another
// listed file.
func (w *workspace) read(listed []string, rel string) ([]byte, error) {
	has := func(p string) bool {
		_, ok := slices.BinarySearch(listed, p)
		return ok
	}
	if !has(rel) {
		return nil, errRefused
	}
	real, err := filepath.EvalSymlinks(filepath.Join(w.dir, filepath.FromSlash(rel)))
	if err != nil {
		return nil, errRefused
	}
	target, err := filepath.Rel(w.dir, real)
	if err != nil || !has(filepath.ToSlash(target)) {
		return nil, errRefused
	}
	// os.Root refuses to leave the folder even if the tree changes under us.
	// Stat first: opening a FIFO would block.
	if info, err := w.root.Lstat(target); err != nil || !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return nil, errRefused
	}
	f, err := w.root.Open(target)
	if err != nil {
		return nil, errRefused
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes))
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return nil, errRefused
	}
	return data, nil
}

// inGit reports whether the folder is inside the work tree git would use. A
// core.worktree that points elsewhere counts as no repository.
func (w *workspace) inGit(ctx context.Context) bool {
	out, err := w.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	top, err := filepath.EvalSymlinks(strings.TrimRight(string(out), "\r\n"))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(top, w.dir)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// git runs one read-only git command in the folder. A repository's own config
// can name programs (fsmonitor, hooks, filters, ssh), so all of them are off.
func (w *workspace) git(ctx context.Context, args ...string) ([]byte, error) {
	// The overrides go through the environment: "-c key=value" splits at the
	// first "=", and a filter name may contain one.
	safe := [][2]string{{"core.fsmonitor", "false"}, {"core.hooksPath", os.DevNull}}
	// Reading the config runs nothing; it names the filters to blank.
	filters, _ := w.run(ctx, safe, []string{"config", "--name-only", "-z", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`})
	for _, key := range strings.Split(string(filters), "\x00") {
		switch {
		case key == "":
		case strings.HasSuffix(key, ".required"):
			safe = append(safe, [2]string{key, "false"})
		default:
			safe = append(safe, [2]string{key, ""})
		}
	}
	if len(args) > 0 && args[0] == "diff" {
		args = append([]string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all"}, args[1:]...)
	}
	return w.run(ctx, safe, args)
}

func (w *workspace) run(ctx context.Context, config [][2]string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // fixed git subcommands; revisions and paths are validated
	cmd.Dir = w.dir
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") })
	cmd.Env = append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=none", "LC_ALL=C")
	cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(config)))
	for i, pair := range config {
		n := strconv.Itoa(i)
		cmd.Env = append(cmd.Env, "GIT_CONFIG_KEY_"+n+"="+pair[0], "GIT_CONFIG_VALUE_"+n+"="+pair[1])
	}
	out, err := cmd.Output()
	if err != nil {
		// Git's stderr can quote file contents and paths; keep it out.
		return nil, fmt.Errorf("git failed: %w", err)
	}
	return out, nil
}
