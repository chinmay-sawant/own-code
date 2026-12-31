package coverage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/filelock"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	dirPrefix    = "own-code-cov-"
	lockName     = "lock"
	profileName  = "cover.out"
	freshAge     = time.Minute // a directory this young may not be locked yet
	cleanupLimit = 10 * time.Second
)

// Store allocates private profile locations. Local ones live under one base
// directory; remote ones live in the host's temporary directory.
type Store struct{ base string }

// NewStore uses base, or <user cache>/own-code/coverage when base is empty,
// and removes what earlier crashed processes left there.
func NewStore(base string) (*Store, error) {
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			cache = os.TempDir()
		}
		base = filepath.Join(cache, "own-code", "coverage")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, fmt.Errorf("coverage storage: %w", err)
	}
	s := &Store{base: base}
	return s, s.Cleanup()
}

// Cleanup removes local run directories that no live process holds.
func (s *Store) Cleanup() error {
	entries, err := os.ReadDir(s.base)
	if err != nil {
		return fmt.Errorf("coverage cleanup: %w", err)
	}
	var errs []error
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !e.IsDir() || !strings.HasPrefix(e.Name(), dirPrefix) || time.Since(info.ModTime()) < freshAge {
			continue
		}
		dir := filepath.Join(s.base, e.Name())
		lock, err := filelock.Acquire(filepath.Join(dir, lockName))
		if err != nil {
			continue // in use by a running instance
		}
		_ = lock.Close()
		errs = append(errs, os.RemoveAll(dir))
	}
	return errors.Join(errs...)
}

// Artifact is one private profile location. Close it on every outcome.
type Artifact struct {
	// Path is the -coverprofile value, a path on the host that runs the tests.
	Path      string
	moduleDir string // set for remote artifacts
	dir       string
	lock      *filelock.Lock
}

// Allocate makes a unique location for one go test invocation. root and
// moduleDir are the workspace folder and module of the target; the location is
// kept outside both.
func (s *Store) Allocate(ctx context.Context, runID uint64, root, moduleDir string) (*Artifact, error) {
	if remote.IsRemotePath(moduleDir) {
		return allocateRemote(ctx, runID, moduleDir)
	}
	base := s.base
	if within(base, root) || within(base, moduleDir) {
		base = os.TempDir()
		if within(base, root) || within(base, moduleDir) {
			return nil, fmt.Errorf("no place for coverage data outside %s", root)
		}
	}
	dir, err := os.MkdirTemp(base, fmt.Sprintf("%s%d-", dirPrefix, runID))
	if err != nil {
		return nil, fmt.Errorf("coverage location: %w", err)
	}
	lock, err := filelock.Acquire(filepath.Join(dir, lockName))
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("coverage location: %w", err)
	}
	return &Artifact{Path: filepath.Join(dir, profileName), dir: dir, lock: lock}, nil
}

// allocateRemote also drops host directories older than a day.
func allocateRemote(ctx context.Context, runID uint64, moduleDir string) (*Artifact, error) {
	script := fmt.Sprintf(`t=${TMPDIR:-/tmp}; find "$t" -maxdepth 1 -type d -user "$(id -u)" -name '%[1]s*' -mtime +0 -exec rm -rf {} + 2>/dev/null; mktemp -d "$t/%[1]s%[2]d-XXXXXXXX"`, dirPrefix, runID)
	out, err := hostOutput(ctx, moduleDir, 4096, "sh", "-c", script)
	if err != nil {
		return nil, fmt.Errorf("coverage location on host: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if !strings.Contains(dir, dirPrefix) {
		return nil, fmt.Errorf("coverage location on host: unexpected answer %q", dir)
	}
	return &Artifact{Path: dir + "/" + profileName, dir: dir, moduleDir: moduleDir}, nil
}

// Read returns the profile the run wrote. It reports fs.ErrNotExist when the
// run wrote none, such as after a build failure.
func (a *Artifact) Read(ctx context.Context) ([]byte, error) {
	if a.moduleDir != "" {
		out, err := hostOutput(ctx, a.moduleDir, MaxProfileBytes+1, "cat", a.Path)
		if _, exited := remote.ExitCode(err); exited {
			return nil, fmt.Errorf("read cover profile: %w", fs.ErrNotExist)
		}
		return out, err
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return nil, fmt.Errorf("read cover profile: %w", err)
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, MaxProfileBytes+1))
}

// Close removes the location. It works after the run's context is canceled and
// may be called twice.
func (a *Artifact) Close() error {
	if a == nil || a.dir == "" {
		return nil
	}
	dir := a.dir
	a.dir = ""
	if a.moduleDir != "" {
		ctx, cancel := context.WithTimeout(context.Background(), cleanupLimit)
		defer cancel()
		_, err := hostOutput(ctx, a.moduleDir, 4096, "rm", "-rf", "--", dir)
		return err
	}
	_ = a.lock.Close() // Windows cannot remove an open lock file
	return os.RemoveAll(dir)
}

// hostOutput runs a command on the host that owns dir and keeps at most limit
// bytes of its standard output.
func hostOutput(ctx context.Context, dir string, limit int, name string, args ...string) ([]byte, error) {
	cmd := remote.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out := &capped{limit: limit}
	cmd.Stdout = out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out.buf.Bytes(), err
}

type capped struct {
	buf   bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), c.limit-c.buf.Len())])
	return len(p), nil
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
