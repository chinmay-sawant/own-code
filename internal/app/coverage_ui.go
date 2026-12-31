package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/coverage"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// Coverage runs are test runs with a profile per target. internal/coverage does
// the work; this file runs it off the UI loop and keeps it honest about which
// source it describes. coverage_ui_view.go draws it.

type coverageState struct {
	tracker coverage.Tracker // safe for concurrent use

	base      string // profile storage, empty for the user cache
	storeOnce sync.Once
	tip       commitFloatView // the hovered marker's label
	store     *coverage.Store
	storeErr  error

	ctx     context.Context // ends the workers of the current project
	cancel  context.CancelFunc
	jobs    sync.WaitGroup
	pending atomic.Int32           // runs whose report is not ready
	changed atomic.Bool            // a worker has news for the UI loop
	problem atomic.Pointer[string] // why the last run produced no report

	// UI goroutine only.
	hidden bool
	branch string
	plan   testPlan // the last coverage run, for Rerun
	docs   map[string]coveredDoc
	offset int
}

// coveredDoc remembers the digest of an open document until its lines change.
type coveredDoc struct {
	first  *string
	lines  int
	digest coverage.Digest
}

func (c *coverageState) openStore() (*coverage.Store, error) {
	c.storeOnce.Do(func() { c.store, c.storeErr = coverage.NewStore(c.base) })
	return c.store, c.storeErr
}

// CleanupCoverage removes, in the background, profile directories that earlier
// crashed processes left behind. The desktop entry point calls it at startup.
func (a *App) CleanupCoverage() {
	go func() { _, _ = a.coverage.openStore() }()
}

// coverageJob belongs to one run. prepare runs on the run's goroutine and
// finish reads what it left after the run is done.
type coverageJob struct {
	state     *coverageState
	tags      string
	dirs      []coverage.PackageDir
	snapshot  coverage.Snapshot
	artifacts []*coverage.Artifact // by target; nil where there is none
	partial   []string
}

// prepare lists the packages, gives every target a private profile and records
// the sources as they are before go test starts.
func (j *coverageJob) prepare(ctx context.Context, runID uint64, targets []testexplorer.Target) {
	j.artifacts = make([]*coverage.Artifact, len(targets))
	store, err := j.state.openStore()
	if err != nil {
		j.partial = append(j.partial, err.Error())
		return
	}
	for i, t := range targets {
		var env []string
		if t.NoWorkspace {
			env = []string{"GOWORK=off"}
		}
		dirs, err := coverage.ListPackages(ctx, t.Root, t.ModuleDir, t.Patterns, j.tags, env)
		if err != nil {
			j.partial = append(j.partial, err.Error())
			continue
		}
		artifact, err := store.Allocate(ctx, runID, t.Root, t.ModuleDir)
		if err != nil {
			j.partial = append(j.partial, err.Error())
			continue
		}
		j.dirs = append(j.dirs, dirs...)
		j.artifacts[i], targets[i].CoverProfile = artifact, artifact.Path
	}
	if j.snapshot, err = coverage.Capture(ctx, j.dirs); err != nil {
		j.partial = append(j.partial, err.Error())
	}
}

// finish turns the profiles of a finished run into the selected report. A
// canceled or superseded run only removes its artifacts.
func (j *coverageJob) finish(ctx context.Context, run *testexplorer.Run) {
	<-run.Done()
	s := run.Snapshot()
	defer func() {
		for _, a := range j.artifacts {
			_ = a.Close()
		}
	}()
	if s.Canceled || s.Unsupported != "" {
		j.state.tracker.Cancel(s.Spec.ID)
		return
	}
	b := coverage.NewBuilder(s.Spec, j.dirs, j.snapshot)
	for _, reason := range j.partial {
		b.MarkPartial(reason)
	}
	sum := testexplorer.Summarize(s.Results)
	if sum.Failed > 0 {
		b.MarkPartial(fmt.Sprintf("%d test(s) failed", sum.Failed))
	}
	for _, e := range sum.PackageErrors {
		what := "failed"
		if e.Build {
			what = "did not build"
		}
		b.MarkPartial("package " + e.ID.Package + " " + what)
	}
	for i, a := range j.artifacts {
		t := s.Spec.Targets[i]
		if a == nil {
			continue
		}
		data, err := a.Read(ctx)
		var profile *coverage.Profile
		if err == nil {
			profile, err = coverage.Parse(data)
		}
		if err == nil {
			err = b.Add(t, profile)
		}
		if err != nil {
			b.MarkPartial("no usable profile for " + t.ModuleDir + ": " + err.Error())
		}
	}
	report, err := b.Report(ctx)
	if err != nil {
		if ctx.Err() == nil {
			msg := err.Error()
			j.state.problem.Store(&msg)
		}
		return
	}
	// Forget what was known about these files before this run.
	for _, f := range report.Files {
		checkCoverage(&j.state.tracker, f.Root, f.Path)
	}
	j.state.tracker.Publish(report)
}

func checkCoverage(t *coverage.Tracker, root, path string) {
	content, err := remote.ReadFileCapped(path, coverage.MaxSourceBytes+1)
	if err != nil {
		content = nil
	}
	t.Check(root, path, content)
}

// startCoverage attaches a coverage job to a run about to start. The returned
// function must be called with the started run.
func (a *App) startCoverage(spec *testexplorer.RunSpec) func(*testexplorer.Run) {
	c := &a.coverage
	if c.ctx == nil {
		c.ctx, c.cancel = context.WithCancel(context.Background())
	}
	job := &coverageJob{state: c, tags: spec.Tags}
	spec.Prepare = job.prepare
	ctx, page := c.ctx, a.page
	return func(run *testexplorer.Run) {
		c.tracker.Begin(run.Snapshot().Spec.ID)
		c.problem.Store(nil)
		c.pending.Add(1)
		c.jobs.Add(1)
		go func() {
			defer c.jobs.Done()
			job.finish(ctx, run)
			c.pending.Add(-1)
			c.changed.Store(true)
			page.WantFrameIn(0)
		}()
	}
}

// resetCoverage forgets the report and stops its workers, on project switch.
func (a *App) resetCoverage() {
	c := &a.coverage
	if c.cancel != nil {
		c.cancel()
		c.ctx, c.cancel = nil, nil
	}
	c.tracker.Clear()
	c.plan, c.docs, c.offset, c.hidden = testPlan{}, nil, 0, false
	c.tip = commitFloatView{}
	c.problem.Store(nil)
}

// closeCoverage waits until the workers have removed their artifacts. The runs
// must be canceled first.
func (a *App) closeCoverage() {
	a.resetCoverage()
	a.coverage.jobs.Wait()
}

// pollCoverage runs on the UI goroutine.
func (a *App) pollCoverage(ctx context.Context) {
	c := &a.coverage
	report := c.tracker.Latest()
	if branch := a.changes.Branch; branch != c.branch {
		c.branch = branch
		if report != nil {
			for _, root := range a.testRoots() {
				c.tracker.InvalidateRoot(root)
			}
			a.recheckCoverage(a.testRoots()...)
		}
	}
	if !c.changed.Swap(false) {
		return
	}
	for path := range a.dirty {
		a.invalidateCoverage(path)
	}
	a.refresh()
	if a.page != nil {
		_ = a.page.Redraw(ctx)
	}
}

// invalidateCoverage marks a file with unsaved edits stale without reading it.
func (a *App) invalidateCoverage(path string) {
	if a.coverage.tracker.Latest() == nil {
		return
	}
	abs := testAbs(a.ws.Abs(path))
	for _, root := range a.testRoots() {
		a.coverage.tracker.Invalidate(root, abs)
	}
}

// recheckCoverage compares covered files at or below the given disk paths with
// what was covered. It is safe from any goroutine.
func (a *App) recheckCoverage(paths ...string) {
	c := &a.coverage
	report := c.tracker.Latest()
	if report == nil {
		return
	}
	var files []*coverage.File
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = testAbs(p)
		for _, f := range report.Files {
			if pathUnder(p, f.Path) {
				files = append(files, f)
			}
		}
	}
	if len(files) == 0 {
		return
	}
	page := a.page
	go func() {
		for _, f := range files {
			checkCoverage(&c.tracker, f.Root, f.Path)
		}
		c.changed.Store(true)
		page.WantFrameIn(0)
	}()
}

// withCoverage makes the runs requested by fn collect coverage.
func (a *App) withCoverage(fn func()) {
	a.tests.cover = true
	defer func() { a.tests.cover = false }()
	fn()
}

func (a *App) rerunCoverage() {
	if len(a.coverage.plan.targets) == 0 {
		a.showToast("info", "Coverage", "Nothing has run with coverage yet.")
		a.refresh()
		return
	}
	a.requestTestRun(a.coverage.plan)
}

func (a *App) toggleCoverage() {
	a.coverage.hidden = !a.coverage.hidden
	a.coverage.tip = commitFloatView{}
	a.refresh()
}

func (a *App) clearCoverage() {
	a.resetCoverage()
	a.refresh()
}

// gotoMissed jumps to the next or previous missed block from the caret.
func (a *App) gotoMissed(ctx context.Context, back bool) error {
	var path, root string
	line, col := 1, 0
	if doc := a.activeDoc(); doc != nil {
		path = testAbs(a.ws.Abs(doc.Path))
		line = a.topSourceLine() + 1
		if a.editing && a.edit != nil && a.edit.Path == doc.Path {
			row, c := offsetLineCol(a.edit.Text(), a.editCaret)
			line, col = row+1, c
		}
	}
	roots := a.testRoots()
	if i := slices.IndexFunc(roots, func(r string) bool { return pathUnder(r, path) }); i >= 0 {
		root = roots[i]
		// The deepest workspace folder owns a file of nested folders.
		for _, r := range roots {
			if pathUnder(r, path) && len(r) > len(root) {
				root = r
			}
		}
	}
	seek := a.coverage.tracker.NextMissed
	if back {
		seek = a.coverage.tracker.PrevMissed
	}
	at, ok := seek(root, path, line, col)
	if !ok {
		a.showToast("info", "Coverage", "No missed block in up-to-date coverage.")
		a.refresh()
		return nil
	}
	pos := testexplorer.Position{File: at.Path, Line: at.Pos.Line, Column: at.Pos.Col + 1}
	if err := a.openTestPosition(ctx, pos); err != nil {
		return err
	}
	// Opening the buffer places the column on the tab-expanded line; once it is
	// open the column counts source runes, so the next search moves on.
	if a.editing && a.edit != nil && testAbs(a.ws.Abs(a.edit.Path)) == at.Path {
		return a.gotoLine(ctx, pos.Line, pos.Column)
	}
	return nil
}

// coverageKeyDown is F7 and Shift+F7: next and previous missed block.
func (a *App) coverageKeyDown(ctx context.Context, key string) (bool, error) {
	if key != "f7" || a.ctrl || a.alt || a.dialogOpen() || a.coverage.tracker.Latest() == nil {
		return false, nil
	}
	if err := a.gotoMissed(ctx, a.shift); err != nil {
		return true, err
	}
	return true, a.page.Redraw(ctx)
}

const (
	coverageCmdPrefix  = "cov-"
	coveragePartlyNote = "Only the selected tests run: statements that other tests reach show as missed."
)

func coveragePaletteCatalog() []paletteRow {
	row := func(id, name, dir string) paletteRow {
		return paletteRow{Cmd: testCmdPrefix + id, Name: name, Dir: dir}
	}
	run := func(scope, name, dir string) paletteRow {
		return row(coverageCmdPrefix+"run-"+scope, "Coverage: "+name, dir)
	}
	return []paletteRow{
		run("all", "Run All Tests with Coverage", "Every module of the workspace"),
		run("cursor", "Run Test at Cursor with Coverage", "Covers only what that test reaches"),
		run("package", "Run Package of Current File with Coverage", "go test -coverprofile for one package"),
		run("folder", "Run Folder of Current File with Coverage", "This folder and the packages below it"),
		run("module", "Run Module of Current File with Coverage", "go test ./... in the owning module"),
		run("root", "Run Workspace Folder of Current File with Coverage", "Every module in that folder"),
		row("cov-rerun", "Coverage: Rerun", "The last coverage run again"),
		row("cov-rerun-failed", "Coverage: Rerun Failed Tests with Coverage", "Covers only what the failed tests reach"),
		row("cov-show", "Coverage: Show Summary", "Totals and packages in the Tests view"),
		row("cov-toggle", "Coverage: Show or Hide Markers", "Keeps the report"),
		row("cov-next", "Coverage: Next Missed Block", "F7"),
		row("cov-prev", "Coverage: Previous Missed Block", "Shift+F7"),
		row("cov-clear", "Coverage: Clear", "Forget the report"),
	}
}

func (a *App) coverageCommand(ctx context.Context, name string) error {
	var err error
	switch name {
	case "rerun":
		a.rerunCoverage()
	case "rerun-failed":
		a.withCoverage(a.rerunFailedTests)
	case "show":
		a.openTests(ctx)
	case "toggle":
		a.toggleCoverage()
	case "clear":
		a.clearCoverage()
	case "next", "prev":
		err = a.gotoMissed(ctx, name == "prev")
	default:
		if scope, ok := strings.CutPrefix(name, "run-"); ok {
			a.withCoverage(func() { err = a.testCommand(ctx, testCmdPrefix+scope) })
		}
	}
	if err != nil {
		return err
	}
	a.refresh()
	return a.page.Redraw(ctx)
}

func coverageActions() map[string]clickActionSpec {
	do := func(fn func(*App)) clickActionSpec {
		return clickActionSpec{Handler: func(a *App, _ context.Context, _ ownframe.Box) error { fn(a); return nil }}
	}
	jump := func(back bool) clickActionSpec {
		return clickActionSpec{Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.gotoMissed(ctx, back) }}
	}
	return map[string]clickActionSpec{
		"cov-run-all": do(func(a *App) {
			a.withCoverage(func() { a.runTestScope(testexplorer.ScopeWorkspace, testexplorer.Selection{}) })
		}),
		"cov-run-one": do(func(a *App) { a.withCoverage(a.runSelectedTest) }),
		"cov-rerun":   do((*App).rerunCoverage),
		"cov-toggle":  do((*App).toggleCoverage),
		"cov-clear":   do((*App).clearCoverage),
		"cov-next":    jump(false),
		"cov-prev":    jump(true),
	}
}
