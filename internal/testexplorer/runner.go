package testexplorer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// Runner starts runs. Starting one supersedes the previous one. The zero value
// is ready to use.
type Runner struct {
	mu     sync.Mutex
	nextID uint64
	last   *Run
}

// Run is one execution of a RunSpec.
type Run struct {
	col    *collector
	cancel context.CancelFunc
	done   chan struct{}
	muted  atomic.Bool

	mu          sync.Mutex
	spec        RunSpec
	finished    bool
	canceled    bool
	unsupported string
}

// Snapshot is a consistent copy of a run's state.
type Snapshot struct {
	Spec    RunSpec
	Results []Result // first-seen order; an empty ID.Name is a package
	// Missing are tests that were asked for but did not run, because they
	// were removed or renamed.
	Missing   []ID
	Done      bool
	Canceled  bool
	Malformed int // output lines that were not events
	// Unsupported explains why nothing could run, such as no Go toolchain.
	Unsupported string
}

// Artifact is a file a run was told to write, owned by that run.
type Artifact struct {
	RunID  uint64
	Target Target
	Path   string
}

// Artifacts lists the coverage profiles the run owns.
func (s RunSpec) Artifacts() []Artifact {
	var out []Artifact
	for _, t := range s.Targets {
		if t.CoverProfile != "" {
			out = append(out, Artifact{RunID: s.ID, Target: t, Path: t.CoverProfile})
		}
	}
	return out
}

func cloneSpec(s RunSpec) RunSpec {
	s.Env = slices.Clone(s.Env)
	s.Targets = slices.Clone(s.Targets)
	for i := range s.Targets {
		s.Targets[i].Patterns = slices.Clone(s.Targets[i].Patterns)
		s.Targets[i].Tests = slices.Clone(s.Targets[i].Tests)
	}
	return s
}

// Start cancels any previous run and executes spec in the background. It
// copies spec, assigns ID and Started, and fills SourceRevision when empty.
// changed, if set, is a "take a new Snapshot" signal: it is called from
// background goroutines, very often, must not block, and is not called once a
// newer run has started.
func (r *Runner) Start(ctx context.Context, c Catalog, spec RunSpec, changed func()) *Run {
	ctx, cancel := context.WithCancel(ctx)
	run := &Run{cancel: cancel, done: make(chan struct{}), spec: cloneSpec(spec)}
	run.col = newCollector(c, func() {
		if changed != nil && !run.muted.Load() {
			changed()
		}
	})
	r.mu.Lock()
	r.nextID++
	run.spec.ID, run.spec.Started = r.nextID, time.Now()
	prev := r.last
	r.last = run
	r.mu.Unlock()
	if prev != nil {
		prev.muted.Store(true)
		prev.Cancel()
	}
	go run.execute(ctx, prev)
	return run
}

// Current is the most recently started run, or nil.
func (r *Runner) Current() *Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// Cancel kills the process tree. It does not block; wait on Done.
func (r *Run) Cancel() {
	r.mu.Lock()
	if !r.finished {
		r.canceled = true
		r.col.close()
	}
	r.mu.Unlock()
	r.cancel()
}

// Done is closed once every process of the run has exited.
func (r *Run) Done() <-chan struct{} { return r.done }

// Snapshot copies the current state.
func (r *Run) Snapshot() Snapshot {
	r.mu.Lock()
	s := Snapshot{Spec: cloneSpec(r.spec), Done: r.finished, Canceled: r.canceled, Unsupported: r.unsupported}
	r.mu.Unlock()
	r.col.mu.Lock()
	defer r.col.mu.Unlock()
	s.Results, s.Missing, s.Malformed = r.col.results(), slices.Clone(r.col.missing), r.col.malformed
	return s
}

func (r *Run) execute(ctx context.Context, prev *Run) {
	defer func() {
		r.mu.Lock()
		r.finished = true
		r.canceled = r.canceled || ctx.Err() != nil
		r.mu.Unlock()
		r.cancel()
		close(r.done)
		r.col.changed()
	}()
	if prev != nil {
		<-prev.done // never two go test processes at once
	}
	spec := r.spec // only SourceRevision changes after Start, and only here
	for _, t := range spec.Targets {
		if _, err := remote.LookPath(t.ModuleDir, "go"); err != nil {
			r.mu.Lock()
			r.unsupported = fmt.Sprintf("Go toolchain not found for %s: %v", t.ModuleDir, err)
			r.mu.Unlock()
			return
		}
	}
	if spec.SourceRevision == "" {
		dirs := make([]string, len(spec.Targets))
		for i, t := range spec.Targets {
			dirs[i] = t.ModuleDir
		}
		// An unreadable tree leaves the revision unknown; the run still goes.
		if rev, err := Revision(ctx, dirs...); err == nil {
			r.mu.Lock()
			r.spec.SourceRevision = rev
			r.mu.Unlock()
		}
	}
	if spec.Prepare != nil {
		targets := cloneSpec(spec).Targets
		spec.Prepare(ctx, spec.ID, targets)
		r.mu.Lock()
		r.spec.Targets, spec.Targets = targets, targets
		r.mu.Unlock()
	}
	for i, t := range spec.Targets {
		if ctx.Err() != nil {
			return
		}
		r.col.begin(i, t)
		cmd := remote.CommandContext(ctx, "go", Args(spec, t)...)
		cmd.Dir = t.ModuleDir
		cmd.Env = append(os.Environ(), spec.Env...)
		if t.NoWorkspace {
			cmd.Env = append(cmd.Env, "GOWORK=off")
		}
		cmd.Stdout, cmd.Stderr = r.col.stdout(), r.col.errStream()
		configureProcessGroup(cmd.Cmd)
		cmd.Cancel = func() error { return killProcessTree(cmd.Cmd) }
		// Bounds the wait for a child that outlives go and holds the pipes.
		cmd.WaitDelay = 2 * time.Second
		err := cmd.Run()
		if ctx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
			_ = killProcessTree(cmd.Cmd)
		}
		r.col.finish(err, ctx.Err() != nil)
		r.col.changed()
	}
}

// Revision digests the Go sources and module files under dirs.
func Revision(ctx context.Context, dirs ...string) (string, error) {
	h := sha256.New()
	dirs = slices.Clone(dirs)
	slices.Sort(dirs)
	// Not remote.WalkDir: it joins with filepath, which mangles ssh:// paths.
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := remote.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, d := range entries {
			name, p := d.Name(), joinDir(dir, d.Name())
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case d.IsDir():
				if name != "vendor" && name != "node_modules" && !strings.HasPrefix(name, ".") {
					err = walk(p)
				}
			case d.Type().IsRegular() && (strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.sum"):
				var b []byte
				if b, err = remote.ReadFile(p); err == nil {
					_, _ = fmt.Fprintf(h, "%s\x00%d\x00", p, len(b))
					_, _ = h.Write(b)
				}
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	for _, dir := range slices.Compact(dirs) {
		if err := walk(dir); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
