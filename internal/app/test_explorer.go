package app

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// The Tests view: discovery and runs live in internal/testexplorer; this file
// drives them from the UI loop, test_explorer_view.go draws them.

const (
	testDebounce   = 300 * time.Millisecond
	testSnapGap    = 100 * time.Millisecond
	testCmdPrefix  = "test:"
	testRunKind    = "test-run"
	testDirtyKind  = "test-run-dirty"
	testMaxTargets = 6
)

type testKey struct{ module, pkg, name string }

func testKeyOf(id testexplorer.ID) testKey { return testKey{id.Module, id.Package, id.Name} }

// testResult is a result and the start of the run that produced it.
type testResult struct {
	testexplorer.Result
	at time.Time
}

type testSessionState struct {
	Open     bool            `json:"open,omitempty"`
	Expanded map[string]bool `json:"expanded,omitempty"`
	Filter   string          `json:"filter,omitempty"`
	Tags     string          `json:"tags,omitempty"`
}

type testPlan struct {
	scope   testexplorer.Scope
	targets []testexplorer.Target
	notes   []string
	cover   bool
}

type testExplorer struct {
	open     bool
	expanded map[string]bool // node key -> open, only where it differs from the default
	filter   string
	tags     string

	// feed is read by the watcher goroutines.
	feed        atomic.Pointer[testFeed]
	roots       []string
	catalog     testexplorer.Catalog
	discovering bool
	// queued is a command asked for before the first discovery finished.
	queued      string
	queuedCover bool
	// queuedRun is a gutter or explorer run waiting for discovery.
	queuedRun func()

	runner   testexplorer.Runner
	run      *testexplorer.Run
	signal   chan struct{}
	snapAt   time.Time
	pendSnap bool
	taskID   int
	results  map[testKey]testResult
	learned  map[testKey]testexplorer.Test // runtime subtests, kept across rediscovery
	targets  []testexplorer.Target         // of earlier runs, for Rerun Failed
	touched  map[string]time.Time          // module dir -> newest source change
	last     testexplorer.Snapshot
	pending  testPlan

	cover bool // runs requested now collect coverage (coverage_ui.go)

	// View state (test_explorer_view.go).
	rows         []*testNode
	selected     string
	offset       int
	topKey       string
	visible      int
	detailOffset int
	locations    []testexplorer.Position
}

// testFeed owns the Discoverer. changed is safe from any goroutine.
type testFeed struct {
	disc   *testexplorer.Discoverer
	ctx    context.Context
	cancel context.CancelFunc
	out    chan testexplorer.Catalog
	wake   func()

	mu      sync.Mutex
	timer   *time.Timer
	touched map[string]time.Time // changed Go file -> modification time
}

func (f *testFeed) schedule(after time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timer != nil {
		f.timer.Stop()
	}
	f.timer = time.AfterFunc(after, func() {
		catalog, ok := f.disc.Refresh(f.ctx)
		if !ok {
			return
		}
		// Keep only the newest catalog.
		select {
		case <-f.out:
		default:
		}
		select {
		case f.out <- catalog:
		default:
		}
		f.wake()
	})
}

func (f *testFeed) changed(paths ...string) {
	var abs []string
	touched := false
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = testAbs(p)
		abs = append(abs, p)
		if !testexplorer.AffectsDiscovery(p) {
			continue
		}
		at := time.Now() // deleted files count as changed now
		if info, err := remote.Stat(p); err == nil {
			at = info.ModTime()
		}
		f.mu.Lock()
		f.touched[p] = at
		f.mu.Unlock()
		touched = true
	}
	if len(abs) > 0 && f.disc.Invalidate(abs...) {
		f.schedule(testDebounce)
	}
	if touched {
		f.wake()
	}
}

func testAbs(p string) string {
	if remote.IsSSHPath(p) || remote.IsRemotePath(p) {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// testsFileChanged records a saved, created, renamed or deleted disk path.
func (a *App) testsFileChanged(paths ...string) {
	a.recheckCoverage(paths...)
	if f := a.tests.feed.Load(); f != nil {
		f.changed(paths...)
	}
}

// testsPathsChanged is testsFileChanged for workspace paths.
func (a *App) testsPathsChanged(minted, removed []string, renames map[string]string) {
	if a.tests.feed.Load() == nil {
		return
	}
	paths := slices.Concat(minted, removed)
	for from, to := range renames {
		paths = append(paths, from, to)
	}
	for i, p := range paths {
		paths[i] = a.ws.Abs(p)
	}
	a.testsFileChanged(paths...)
}

// testRoots are the folders tests are discovered in.
func (a *App) testRoots() []string {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		return nil
	}
	if !a.ws.composite() {
		return []string{testAbs(a.ws.Root)}
	}
	var out []string
	for _, r := range a.ws.Roots() {
		if r.Err == "" {
			out = append(out, r.Dir)
		}
	}
	return out
}

func (a *App) testOptions() testexplorer.DiscoverOptions {
	roots, filter := a.testRoots(), a.scanFilter
	return testexplorer.DiscoverOptions{Tags: a.tests.tags, Exclude: func(dir string) bool {
		for _, root := range roots {
			if rel, err := filepath.Rel(root, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				return filter.excludedByScan(filepath.ToSlash(rel), true)
			}
		}
		return false
	}}
}

// startTests makes sure discovery runs for the current workspace folders.
func (a *App) startTests() *testFeed {
	roots := a.testRoots()
	f := a.tests.feed.Load()
	if f == nil {
		if len(roots) == 0 {
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		page := a.page
		f = &testFeed{
			disc: testexplorer.NewDiscoverer(roots, a.testOptions()), ctx: ctx, cancel: cancel,
			out: make(chan testexplorer.Catalog, 1), touched: map[string]time.Time{},
			wake: func() { page.WantFrameIn(0) },
		}
		a.tests.roots = roots
		a.tests.discovering = true
		a.tests.feed.Store(f)
		f.schedule(0)
		return f
	}
	if !slices.Equal(roots, a.tests.roots) {
		a.tests.roots = roots
		a.configureTests()
	}
	return f
}

func (a *App) configureTests() {
	if f := a.tests.feed.Load(); f != nil {
		f.disc.Configure(a.tests.roots, a.testOptions())
		a.tests.discovering = true
		f.schedule(0)
	}
}

// rediscoverTests reads every test file again.
func (a *App) rediscoverTests() {
	if f := a.startTests(); f != nil {
		f.disc.Rediscover()
		a.tests.discovering = true
		f.schedule(0)
	}
}

func (a *App) openTests(ctx context.Context) {
	a.review.full = false
	if a.mode != "explorer" {
		a.setMode(ctx, "explorer")
		if a.mode != "explorer" {
			return // a dirty merge asked first
		}
	}
	a.tests.open = true
	// Folders the watcher does not cover may have changed meanwhile.
	a.rediscoverTests()
	a.refresh()
}

// resetTests drops everything tied to the current workspace.
func (a *App) resetTests() {
	t := &a.tests
	if f := t.feed.Swap(nil); f != nil {
		f.cancel()
	}
	if t.run != nil {
		t.run.Cancel()
		a.removeActivityTask(t.taskID)
		t.run = nil
	}
	a.resetCoverage()
	t.open, t.expanded, t.filter, t.tags = false, nil, "", ""
	t.roots, t.catalog, t.discovering = nil, testexplorer.Catalog{}, false
	t.queued, t.queuedRun = "", nil
	t.results, t.learned, t.targets, t.touched = nil, nil, nil, nil
	t.last, t.pending, t.rows, t.selected, t.offset, t.topKey = testexplorer.Snapshot{}, testPlan{}, nil, "", 0, ""
}

// closeTests stops the run and waits for its processes, on quit.
func (a *App) closeTests() {
	if f := a.tests.feed.Swap(nil); f != nil {
		f.cancel()
	}
	if run := a.tests.runner.Current(); run != nil {
		run.Cancel()
		<-run.Done()
	}
	a.closeCoverage()
}

// pollTests takes finished discovery and run progress on the UI goroutine.
func (a *App) pollTests(ctx context.Context) {
	a.pollCoverage(ctx)
	t := &a.tests
	f := t.feed.Load()
	if f == nil && !t.open {
		return
	}
	// Workspace folders may have changed, or the view was restored.
	if f = a.startTests(); f == nil {
		return
	}
	changed := false
	select {
	case catalog := <-f.out:
		a.applyTestCatalog(catalog)
		changed = true
	default:
	}
	if run := t.queuedRun; run != nil && !t.discovering {
		t.queuedRun, changed = nil, true
		run()
	}
	if name := t.queued; name != "" && !t.discovering {
		t.queued = ""
		run := func() { _ = a.testCommand(ctx, testCmdPrefix+name) }
		if t.queuedCover {
			a.withCoverage(run)
		} else {
			run()
		}
	}
	f.mu.Lock()
	for path, at := range f.touched {
		for _, m := range t.catalog.Modules {
			if pathUnder(m.Dir, path) {
				if t.touched == nil {
					t.touched = map[string]time.Time{}
				}
				if at.After(t.touched[m.Dir]) {
					t.touched[m.Dir] = at
					changed = true
				}
			}
		}
	}
	clear(f.touched)
	f.mu.Unlock()
	if a.pollTestRun() {
		changed = true
	}
	if changed && t.open {
		a.refresh()
		if a.page != nil {
			_ = a.page.Redraw(context.Background())
		}
	}
}

func pathUnder(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

func (a *App) applyTestCatalog(c testexplorer.Catalog) {
	t := &a.tests
	t.catalog, t.discovering = c, false
	// Forget results and learned subtests of tests that are gone.
	known, modules := map[testKey]bool{}, map[string]bool{}
	open := map[testKey]bool{} // packages whose listing may be incomplete
	for _, m := range c.Modules {
		modules[m.Dir] = true
		for _, p := range m.Packages {
			known[testKey{m.Dir, p.ImportPath, ""}] = true
			open[testKey{m.Dir, p.ImportPath, ""}] = len(p.Incomplete) > 0
			for _, test := range p.Tests {
				known[testKey{m.Dir, p.ImportPath, test.ID.Name}] = true
			}
		}
	}
	gone := func(k testKey) bool {
		pkg := testKey{k.module, k.pkg, ""}
		if !modules[k.module] {
			return true
		}
		if !known[pkg] {
			// A failure without a listed package (a broken build) stays.
			return k.name != ""
		}
		top, _, _ := strings.Cut(k.name, "/")
		return k.name != "" && !open[pkg] && !known[testKey{k.module, k.pkg, top}]
	}
	for k := range t.results {
		if gone(k) {
			delete(t.results, k)
		}
	}
	for k := range t.learned {
		if gone(k) {
			delete(t.learned, k)
		}
	}
}

// pollTestRun applies the current run's state, at most every testSnapGap.
func (a *App) pollTestRun() bool {
	t := &a.tests
	if t.run == nil {
		return false
	}
	select {
	case <-t.signal:
		t.pendSnap = true
	default:
	}
	done := false
	select {
	case <-t.run.Done():
		done = true
	default:
	}
	if !done {
		if !t.pendSnap {
			return false
		}
		if wait := testSnapGap - time.Since(t.snapAt); wait > 0 {
			page := a.page
			time.AfterFunc(wait, func() { page.WantFrameIn(0) })
			return false
		}
	}
	t.pendSnap, t.snapAt = false, time.Now()
	s := t.run.Snapshot()
	t.last = s
	a.mergeTestResults(s)
	if done {
		t.run = nil
		a.finishTestRun(s)
	}
	return true
}

func (a *App) mergeTestResults(s testexplorer.Snapshot) {
	t := &a.tests
	if t.results == nil {
		t.results, t.learned = map[testKey]testResult{}, map[testKey]testexplorer.Test{}
	}
	for _, r := range s.Results {
		k := testKeyOf(r.ID)
		t.results[k] = testResult{r, s.Spec.Started}
		if strings.Contains(r.ID.Name, "/") {
			t.learned[k] = testexplorer.Test{ID: r.ID, Kind: testexplorer.KindSubtest, Dynamic: true}
		}
	}
}

func (a *App) rawTestResults() []testexplorer.Result {
	keys := make([]testKey, 0, len(a.tests.results))
	for k := range a.tests.results {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		x, y := keys[i], keys[j]
		return x.module+"\x00"+x.pkg+"\x00"+x.name < y.module+"\x00"+y.pkg+"\x00"+y.name
	})
	out := make([]testexplorer.Result, len(keys))
	for i, k := range keys {
		out[i] = a.tests.results[k].Result
	}
	return out
}

func (a *App) finishTestRun(s testexplorer.Snapshot) {
	for _, id := range s.Missing {
		delete(a.tests.results, testKeyOf(id))
		delete(a.tests.learned, testKeyOf(id))
	}
	sum := testexplorer.Summarize(s.Results)
	result := fmt.Sprintf("%d passed, %d failed, %d skipped", sum.Passed, sum.Failed, sum.Skipped)
	switch {
	case s.Unsupported != "":
		result = s.Unsupported
		a.showToast("error", "Tests did not run", s.Unsupported)
	case s.Canceled:
		result = "Canceled"
	case len(sum.PackageErrors) > 0:
		result += fmt.Sprintf(", %d package errors", len(sum.PackageErrors))
	}
	a.finishActivityTask(a.tests.taskID, result)
}

// startTestRun is the only place a run starts.
func (a *App) startTestRun(plan testPlan) {
	t := &a.tests
	spec := testexplorer.RunSpec{Scope: plan.scope, Targets: plan.targets, Tags: t.tags}
	var collect func(*testexplorer.Run)
	if plan.cover {
		a.coverage.plan = plan
		collect = a.startCoverage(&spec)
	}
	if t.run != nil {
		a.removeActivityTask(t.taskID)
	}
	// A superseded run reports no more; its unfinished tests were canceled.
	for k, r := range t.results {
		if r.Status == testexplorer.StatusRunning {
			r.Status = testexplorer.StatusCanceled
			t.results[k] = r
		}
	}
	a.forgetTestResults(spec.Targets)
	// RerunFailed only needs the recent targets.
	t.targets = append(t.targets, spec.Targets...)
	t.targets = t.targets[max(0, len(t.targets)-64):]
	if t.signal == nil {
		t.signal = make(chan struct{}, 1)
	}
	signal, page := t.signal, a.page
	run := t.runner.Start(context.Background(), t.catalog, spec, func() {
		select {
		case signal <- struct{}{}:
			page.WantFrameIn(0)
		default:
		}
	})
	if collect != nil {
		collect(run)
	}
	t.run, t.last = run, run.Snapshot()
	t.taskID = a.startActivityTask("Tests", "Running "+testScopeLabel(spec.Targets), run.Cancel)
}

func testScopeLabel(targets []testexplorer.Target) string {
	if len(targets) == 1 {
		return strings.Join(targets[0].Patterns, " ") + " in " + filepath.Base(targets[0].ModuleDir)
	}
	return fmt.Sprintf("%d targets", len(targets))
}

// forgetTestResults drops the results a run is about to replace.
func (a *App) forgetTestResults(targets []testexplorer.Target) {
	dirs := map[testKey]string{}
	for _, m := range a.tests.catalog.Modules {
		for _, p := range m.Packages {
			dirs[testKey{m.Dir, p.ImportPath, ""}] = p.Dir
		}
	}
	for k := range a.tests.results {
		for _, target := range targets {
			if k.module != target.ModuleDir {
				continue
			}
			dir, listed := dirs[testKey{k.module, k.pkg, ""}]
			if listed && !testPatternsMatch(target, dir) {
				continue
			}
			if listed && len(target.Tests) > 0 && !slices.ContainsFunc(target.Tests, func(id testexplorer.ID) bool {
				return id.Package == k.pkg && (k.name == id.Name || strings.HasPrefix(k.name, id.Name+"/"))
			}) {
				continue
			}
			delete(a.tests.results, k)
			break
		}
	}
}

func testPatternsMatch(t testexplorer.Target, dir string) bool {
	for _, p := range t.Patterns {
		base, all := strings.CutSuffix(p, "/...")
		abs := testexplorer.ResolvePath(t.ModuleDir, base)
		if dir == abs || all && pathUnder(abs, dir) {
			return true
		}
	}
	return false
}

// requestTestRun shows what would run and asks before starting it.
func (a *App) requestTestRun(plan testPlan) {
	plan.cover = plan.cover || a.tests.cover
	a.confirmKind = testRunKind
	a.confirmTitle = "Run tests?"
	if plan.cover {
		a.confirmTitle = "Run tests with coverage?"
		partly := slices.ContainsFunc(plan.targets, func(t testexplorer.Target) bool { return t.Run != "" || t.Bench != "" })
		if partly && !slices.Contains(plan.notes, coveragePartlyNote) {
			plan.notes = append(plan.notes, coveragePartlyNote)
		}
	}
	a.tests.pending = plan
	a.confirmMsg = strings.Join(plan.notes, " ")
	a.confirmPaths = nil
	if dirty := a.dirtyTestFiles(plan.targets); len(dirty) > 0 {
		a.confirmKind = testDirtyKind
		a.confirmTitle = "Unsaved changes"
		a.confirmPaths = dirty
		a.confirmMsg = strings.TrimSpace(fmt.Sprintf("%d unsaved file(s): %s. %s", len(dirty), strings.Join(dirty, ", "), a.confirmMsg))
	}
	a.confirmOpen = true
	a.refresh()
}

// dirtyTestFiles are unsaved files inside a module that is about to run.
func (a *App) dirtyTestFiles(targets []testexplorer.Target) []string {
	var out []string
	for path := range a.dirty {
		abs := testAbs(a.ws.Abs(path))
		if slices.ContainsFunc(targets, func(t testexplorer.Target) bool { return pathUnder(t.ModuleDir, abs) }) {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// testCommandLine shows one target the way a shell would spell it.
func testCommandLine(spec testexplorer.RunSpec, t testexplorer.Target) string {
	args := testexplorer.Args(spec, t)
	for i, arg := range args {
		if strings.ContainsAny(arg, " ^$|[](){}*?\\'\"&;<>") {
			args[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
	}
	return "go " + strings.Join(args, " ")
}

func (a *App) testConfirmView() confirmView {
	plan := a.tests.pending
	var lines []string
	for i, t := range plan.targets {
		if i == testMaxTargets {
			lines = append(lines, fmt.Sprintf("+%d more targets", len(plan.targets)-i))
			break
		}
		if plan.cover {
			t.CoverProfile = "<private temp file>"
		}
		line := testCommandLine(testexplorer.RunSpec{Tags: a.tests.tags}, t)
		if t.NoWorkspace {
			line = "GOWORK=off " + line
		}
		lines = append(lines, "in "+t.ModuleDir, line)
		if t.Note != "" {
			lines = append(lines, t.Note)
		}
	}
	if plan.cover {
		lines = append(lines, "The profile is written outside the project and removed after the run.")
	}
	if flags := os.Getenv("GOFLAGS"); flags != "" {
		lines = append(lines, "GOFLAGS="+flags)
	}
	label, hint := "Run", "Enter run · Esc cancel"
	if a.confirmKind == testDirtyKind {
		label, hint = "Save and Run", "Enter save and run · Esc cancel"
	}
	return confirmView{Show: true, Test: true, Kind: a.confirmKind, Title: a.confirmTitle, Message: a.confirmMsg,
		Files: lines, OkLabel: label, OkHint: hint}
}

// confirmTestRun starts the pending plan, saving the dirty files first when
// save is set.
func (a *App) confirmTestRun(ctx context.Context, save bool) error {
	if !a.confirmOpen || (a.confirmKind != testRunKind && a.confirmKind != testDirtyKind) {
		return nil
	}
	dirty := slices.Clone(a.confirmPaths)
	plan := a.tests.pending
	a.closeConfirm()
	if save {
		for _, path := range dirty {
			if a.isDirty(path) && !a.savePath(path) {
				a.showToast("error", "Tests not run", path+" could not be saved.")
				return a.page.Redraw(ctx)
			}
		}
	}
	a.startTestRun(plan)
	a.refresh()
	return a.page.Redraw(ctx)
}

// runTestScope plans a scope and asks to run it.
func (a *App) runTestScope(scope testexplorer.Scope, sel testexplorer.Selection) {
	targets, err := testexplorer.PlanTargets(a.tests.catalog, scope, sel)
	if err != nil {
		msg := strings.TrimPrefix(err.Error(), "testexplorer: ")
		if a.tests.discovering {
			msg = "Tests are still being discovered."
		}
		a.showToast("info", "Nothing to run", msg)
		a.refresh()
		return
	}
	a.requestTestRun(testPlan{scope: scope, targets: targets})
}

func (a *App) rerunFailedTests() {
	targets, notes := testexplorer.RerunFailed(a.tests.catalog, testexplorer.Snapshot{
		Spec: testexplorer.RunSpec{Targets: a.tests.targets}, Results: a.rawTestResults(),
	})
	if len(targets) == 0 {
		msg := strings.Join(notes, " ")
		if msg == "" {
			msg = "No failed tests."
		}
		a.showToast("info", "Nothing to rerun", msg)
		a.refresh()
		return
	}
	a.requestTestRun(testPlan{scope: testexplorer.ScopeTest, targets: targets, notes: notes})
}

func (a *App) stopTestRun() {
	if a.tests.run != nil {
		a.cancelActivityTask(a.tests.taskID)
		a.tests.run.Cancel()
		a.refresh()
	}
}

func testPaletteCatalog() []paletteRow {
	row := func(id, name, dir string) paletteRow {
		return paletteRow{Cmd: testCmdPrefix + id, Name: "Test: " + name, Dir: dir}
	}
	return []paletteRow{
		row("show", "Show Test Explorer", "Discover Go tests without running them"),
		row("all", "Run All Tests", "Every module of the workspace"),
		row("cursor", "Run Test at Cursor", "The test function around the caret"),
		row("package", "Run Package of Current File", "go test for one package"),
		row("folder", "Run Folder of Current File", "This folder and the packages below it"),
		row("module", "Run Module of Current File", "go test ./... in the owning module"),
		row("root", "Run Workspace Folder of Current File", "Every module in that folder"),
		row("failed", "Rerun Failed Tests", "Only what failed last time"),
		row("stop", "Stop Test Run", "Kill the running go test processes"),
		row("refresh", "Rediscover Tests", "Read every test file again"),
	}
}

// testDynamicRows offers "test tags <list>".
func testDynamicRows(query string) []paletteRow {
	words, ok := paletteCommandWords(strings.TrimPrefix(query, ">"))
	if !ok || len(words) < 3 || !strings.EqualFold(words[0], "test") || !strings.EqualFold(words[1], "tags") {
		return nil
	}
	tags := strings.Join(words[2:], ",")
	return []paletteRow{{Cmd: testCmdPrefix + "tags:" + tags, Name: "Test: tags " + strings.Join(words[2:], " "),
		Dir: `Go build tags for discovery and runs ("none" clears them)`}}
}

func (a *App) testCommand(ctx context.Context, id string) error {
	a.paletteOpen, a.paletteQuery, a.paletteIndex = false, "", 0
	name := strings.TrimPrefix(id, testCmdPrefix)
	if sub, ok := strings.CutPrefix(name, coverageCmdPrefix); ok {
		return a.coverageCommand(ctx, sub)
	}
	redraw := func() error {
		a.refresh()
		return a.page.Redraw(ctx)
	}
	switch {
	case name == "show":
		a.openTests(ctx)
		return redraw()
	case name == "stop":
		a.stopTestRun()
		return redraw()
	case name == "refresh":
		a.rediscoverTests()
		return redraw()
	case strings.HasPrefix(name, "tags:"):
		tags := strings.TrimPrefix(name, "tags:")
		if tags == "none" {
			tags = ""
		}
		a.tests.tags = tags
		a.configureTests()
		a.showToast("info", "Test build tags", firstNonEmpty(tags, "none"))
		return redraw()
	}
	a.openTests(ctx)
	if a.startTests() == nil {
		a.showToast("info", "Tests unavailable", "Open a project on disk.")
		return redraw()
	}
	if a.tests.discovering && len(a.tests.catalog.Modules) == 0 {
		a.tests.queued, a.tests.queuedCover = name, a.tests.cover
		a.showToast("info", "Tests", "Discovering tests; the command runs when that finishes.")
		return redraw()
	}
	switch name {
	case "all":
		a.runTestScope(testexplorer.ScopeWorkspace, testexplorer.Selection{})
	case "failed":
		a.rerunFailedTests()
	default:
		a.runTestsAtFile(name)
	}
	return redraw()
}

// runTestsAtFile runs the scope around the active file.
func (a *App) runTestsAtFile(scope string) {
	path := a.activeDocPath()
	if path == "" {
		a.showToast("info", "Nothing to run", "No file is open.")
		return
	}
	file := testAbs(a.ws.Abs(path))
	dir := filepath.Dir(file)
	// The deepest module holding the file owns it.
	var module testexplorer.Module
	for _, m := range a.tests.catalog.Modules {
		if pathUnder(m.Dir, file) && len(m.Dir) > len(module.Dir) {
			module = m
		}
	}
	if module.Dir == "" {
		a.showToast("info", "Nothing to run", "The file is not inside a Go module.")
		return
	}
	switch scope {
	case "folder":
		a.runTestScope(testexplorer.ScopeFolder, testexplorer.Selection{Dir: dir})
		return
	case "module":
		a.runTestScope(testexplorer.ScopeModule, testexplorer.Selection{Dir: module.Dir})
		return
	case "root":
		a.runTestScope(testexplorer.ScopeRoot, testexplorer.Selection{Dir: module.Root})
		return
	}
	for _, p := range module.Packages {
		if p.Dir != dir {
			continue
		}
		id := testexplorer.ID{Root: p.Root, Module: p.ModuleDir, Package: p.ImportPath}
		if scope == "package" {
			a.runTestScope(testexplorer.ScopePackage, testexplorer.Selection{IDs: []testexplorer.ID{id}})
			return
		}
		// The caret line while editing, else the top visible line.
		line := a.topSourceLine() + 1
		if a.editing && a.edit != nil && a.edit.Path == path {
			row, _ := offsetLineCol(a.edit.Text(), a.editCaret)
			line = row + 1
		}
		var found testexplorer.Test
		for _, test := range p.Tests {
			if test.Pos.File == file && test.Pos.Line <= line && test.Pos.Line > found.Pos.Line {
				found = test
			}
		}
		if found.ID.Name != "" {
			a.runTestScope(testexplorer.ScopeTest, testexplorer.Selection{IDs: []testexplorer.ID{found.ID}})
			return
		}
	}
	a.showToast("info", "Nothing to run", "No test found here.")
}

func (a *App) testSessionState() *testSessionState {
	t := &a.tests
	if !t.open && len(t.expanded) == 0 && t.filter == "" && t.tags == "" {
		return nil
	}
	return &testSessionState{Open: t.open, Expanded: maps.Clone(t.expanded), Filter: t.filter, Tags: t.tags}
}

// restoreTestState applies a saved view; discovery starts on the next tick.
func (a *App) restoreTestState(s *testSessionState) {
	if s == nil {
		s = &testSessionState{}
	}
	t := &a.tests
	t.open, t.expanded, t.filter = s.Open, maps.Clone(s.Expanded), s.Filter
	if t.tags != s.Tags {
		t.tags = s.Tags
		a.configureTests()
	}
	if t.open && a.page != nil {
		a.page.WantFrameIn(0)
	}
}
