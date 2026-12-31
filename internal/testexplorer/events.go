package testexplorer

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// event is one line of go test -json (test2json and build output).
type event struct {
	Action      string
	Package     string
	ImportPath  string
	Test        string
	Output      string
	Elapsed     float64
	FailedBuild string
}

type entry struct {
	res     Result
	out     retained
	partial string // unfinished output line, for locations
	target  int
}

// collector turns the output of a run's targets into results. Its methods are
// safe for concurrent use.
type collector struct {
	mu        sync.Mutex
	cat       Catalog
	target    Target
	index     int
	entries   []*entry
	byKey     map[resultKey]*entry
	builds    map[string]*retained
	buildPos  map[string][]Position
	stderr    retained
	stray     retained
	malformed int
	size      int
	closed    bool
	missing   []ID
	changed   func()

	stdoutLines, stderrLines lineWriter
}

func newCollector(c Catalog, changed func()) *collector {
	col := &collector{cat: c, byKey: map[resultKey]*entry{}, changed: changed}
	col.stdoutLines.line = col.eventLine
	col.stderrLines.line = func(line []byte, _ bool) { col.stderr.add(string(line)+"\n", maxResultOutput) }
	return col
}

type stream struct {
	c *collector
	w *lineWriter
}

// Write feeds process output. Input after close is discarded, so a canceled or
// superseded process cannot change the results.
func (s stream) Write(p []byte) (int, error) {
	s.c.mu.Lock()
	closed := s.c.closed
	if !closed {
		_, _ = s.w.Write(p)
	}
	s.c.mu.Unlock()
	if !closed {
		s.c.changed()
	}
	return len(p), nil
}

func (c *collector) stdout() stream    { return stream{c, &c.stdoutLines} }
func (c *collector) errStream() stream { return stream{c, &c.stderrLines} }

func (c *collector) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}

// begin starts collecting target number i.
func (c *collector) begin(i int, t Target) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.index, c.target = i, t
	c.builds, c.buildPos = map[string]*retained{}, map[string][]Position{}
	c.stderr, c.stray = retained{}, retained{}
	c.stdoutLines.buf, c.stderrLines.buf = nil, nil
	c.stdoutLines.overlong, c.stderrLines.overlong = false, false
}

func (c *collector) packageDir(pkg string) string {
	if _, p, ok := findPackage(c.cat, pkgKey{c.target.ModuleDir, pkg}); ok {
		return p.Dir
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(pkg, c.target.ModulePath), "/")
	if rel == "" {
		return c.target.ModuleDir
	}
	return ResolvePath(c.target.ModuleDir, path.Clean(rel))
}

func (c *collector) entry(pkg, name string) *entry {
	k := resultKey{c.target.ModuleDir, pkg, name}
	e := c.byKey[k]
	if e == nil {
		id := ID{Root: c.target.Root, Module: c.target.ModuleDir, Package: pkg, Name: name, Variant: VariantInternal}
		if _, p, ok := findPackage(c.cat, pkgKey{id.Module, pkg}); ok {
			top, _, _ := strings.Cut(name, "/")
			for _, t := range p.Tests {
				if t.ID.Name == top {
					id.Variant = t.ID.Variant
					break
				}
			}
		}
		e = &entry{res: Result{ID: id, Status: StatusRunning}}
		c.byKey[k] = e
		c.entries = append(c.entries, e)
	}
	if e.target != c.index+1 { // first sight in this target
		*e = entry{res: Result{ID: e.res.ID, Status: StatusRunning}, target: c.index + 1}
	}
	return e
}

// locations resolves the references in a line, ignoring the test machinery's
// own frames.
func (c *collector) locations(base, line string, into []Position) []Position {
	for _, p := range Locations(line) {
		slashed := strings.ReplaceAll(p.File, `\`, "/")
		if len(into) >= maxFailures || strings.Contains(slashed, "/src/testing/") ||
			strings.Contains(slashed, "/src/runtime/") || path.Base(slashed) == "_testmain.go" {
			continue
		}
		// Test logs name a bare file in the package directory. A path with a
		// directory is the compiler's, relative to where go ran; before Go
		// 1.24 those errors arrive as plain output, not as build events.
		dir := base
		if strings.ContainsAny(p.File, `/\`) {
			dir = c.target.ModuleDir
		}
		p.File = ResolvePath(dir, p.File)
		if !slices.Contains(into, p) {
			into = append(into, p)
		}
	}
	return into
}

func (c *collector) output(e *entry, s string) {
	limit := maxResultOutput
	if c.size > maxRunOutput {
		c.shed()
		if c.size > maxRunOutput {
			limit = 2 << 10
		}
	}
	before := e.out.size()
	e.out.add(s, limit)
	c.size += e.out.size() - before

	e.partial += s
	for {
		line, rest, ok := strings.Cut(e.partial, "\n")
		if !ok {
			break
		}
		e.res.Failures = c.locations(c.packageDir(e.res.ID.Package), line, e.res.Failures)
		e.partial = rest
	}
	if len(e.partial) > 4<<10 {
		e.partial = e.partial[:4<<10]
	}
}

// shed drops the output of passed and skipped results.
func (c *collector) shed() {
	for _, e := range c.entries {
		if (e.res.Status == StatusPassed || e.res.Status == StatusSkipped) && e.out.size() > 0 {
			c.size -= e.out.size()
			e.out = retained{dropped: e.out.size() + e.out.dropped}
		}
	}
}

// eventLine handles one stdout line; c.mu is held.
func (c *collector) eventLine(line []byte, overlong bool) {
	var ev event
	if overlong || json.Unmarshal(line, &ev) != nil || ev.Action == "" {
		c.malformed++
		c.stray.add(string(line[:min(len(line), 4<<10)])+"\n", maxResultOutput)
		return
	}
	switch ev.Action {
	case "build-output":
		b := c.builds[ev.ImportPath]
		if b == nil {
			b = &retained{}
			c.builds[ev.ImportPath] = b
		}
		b.add(ev.Output, maxResultOutput)
		// The compiler names files relative to the working directory.
		c.buildPos[ev.ImportPath] = c.locations(c.target.ModuleDir, strings.TrimRight(ev.Output, "\n"), c.buildPos[ev.ImportPath])
		return
	case "build-fail":
		return
	}
	if ev.Package == "" {
		return
	}
	pkg := c.entry(ev.Package, "")
	e := pkg
	if ev.Test != "" {
		e = c.entry(ev.Package, ev.Test)
	}
	switch ev.Action {
	case "run":
		e.res.Status = StatusRunning
	case "pause":
		e.res.Paused = true
	case "cont":
		e.res.Paused = false
	case "output":
		c.output(e, ev.Output)
	case "pass", "fail", "skip":
		e.res.Status = map[string]Status{"pass": StatusPassed, "fail": StatusFailed, "skip": StatusSkipped}[ev.Action]
		e.res.Elapsed = time.Duration(ev.Elapsed * float64(time.Second))
		e.res.Paused = false
		if e == pkg {
			c.endPackage(pkg, ev.FailedBuild)
		}
	}
}

// endPackage settles tests that never reported, as after a panic, and attaches
// build output.
func (c *collector) endPackage(pkg *entry, failedBuild string) {
	status := StatusPassed
	if pkg.res.Status == StatusFailed {
		status = StatusFailed
	}
	for _, e := range c.entries {
		if e != pkg && e.target == c.index+1 && e.res.ID.Package == pkg.res.ID.Package && e.res.Status == StatusRunning {
			e.res.Status, e.res.Paused = status, false
		}
	}
	text, _ := pkg.out.text()
	if failedBuild == "" && !strings.Contains(text, "[build failed]") && !strings.Contains(text, "[setup failed]") {
		return
	}
	pkg.res.BuildFailed = true
	if b := c.builds[failedBuild]; b != nil {
		build, _ := b.text()
		rest := pkg.out
		pkg.out = retained{}
		pkg.out.add(build+text, maxResultOutput)
		pkg.out.dropped += rest.dropped + b.dropped
		c.size += pkg.out.size() - rest.size()
		pkg.res.Failures = append(slices.Clone(c.buildPos[failedBuild]), pkg.res.Failures...)
	}
}

// finish settles the current target once its process is gone. runErr is nil
// for a zero exit.
func (c *collector) finish(runErr error, canceled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.stdoutLines.flush()
		c.stderrLines.flush()
	}
	var failed, pkgFailed *entry
	seen := false
	for _, e := range c.entries {
		if e.target != c.index+1 {
			continue
		}
		seen = true
		if e.res.Status == StatusRunning {
			switch {
			case canceled:
				e.res.Status = StatusCanceled
			case runErr != nil:
				e.res.Status = StatusFailed
				if e.res.ID.Name == "" {
					c.output(e, fmt.Sprintf("go test exited without a result: %v\n", runErr))
				}
			default:
				e.res.Status = StatusPassed
			}
			e.res.Paused = false
		}
		if e.res.Status == StatusFailed {
			failed = e
			if e.res.ID.Name == "" && pkgFailed == nil {
				pkgFailed = e
			}
		}
	}
	targetEntry := func() *entry { return c.entry(strings.Join(c.target.Patterns, " "), "") }
	switch {
	case canceled:
		if !seen {
			targetEntry().res.Status = StatusCanceled
		}
		return
	case runErr != nil:
		errText, _ := c.stderr.text()
		strayText, _ := c.stray.text()
		text := errText + strayText
		e := pkgFailed
		if e == nil && failed == nil {
			e = targetEntry()
			e.res.Status = StatusFailed
			if text == "" {
				text = fmt.Sprintf("go test failed: %v\n", runErr)
			}
		}
		if e != nil && text != "" {
			c.output(e, text)
		}
	}
	for _, id := range c.target.Tests {
		if c.byKey[keyOf(id)] != nil {
			continue
		}
		if p := c.byKey[resultKey{id.Module, id.Package, ""}]; p != nil && !p.res.BuildFailed && p.res.Status != StatusFailed {
			c.missing = append(c.missing, id)
		}
	}
}

func (c *collector) results() []Result {
	out := make([]Result, len(c.entries))
	for i, e := range c.entries {
		r := e.res
		r.Output, r.Truncated = e.out.text()
		if r.Status == StatusFailed {
			r.Failures = slices.Clone(r.Failures)
		} else {
			r.Failures = nil
		}
		out[i] = r
	}
	return out
}
