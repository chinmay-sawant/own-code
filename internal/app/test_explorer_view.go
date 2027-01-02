package app

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

const (
	testRowH       = 22
	testChromeH    = 34 + 42 + 22 + 24 // header, filter, summary, footer
	testDetailMaxH = 300
	testDetailHead = 62
	testLineH      = 15
	testRowPrefix  = "tx-"
)

type testView struct {
	Show     bool
	Running  bool
	Rows     []testRowView
	Summary  string
	Failed   bool // colors the summary
	Note     string
	Empty    string
	Position string // "1-20 of 300", empty when everything fits
	Detail   testDetailView
	Coverage coverageView
}

type testRowView struct {
	Key, Label, Title string
	Glyph, Status     string
	Meta              string
	Indent            int
	Expandable, Open  bool
	Selected          bool
}

type testDetailView struct {
	Show                        bool
	Height                      int
	Title, Status, Glyph, Class string
	Locations                   []testLocationView
	Lines                       []string
	More                        string
}

type testLocationView struct {
	Index int
	Label string
}

type testCounts struct{ total, passed, failed, skipped, running, canceled, stale int }

func (c *testCounts) add(o testCounts) {
	c.total += o.total
	c.passed += o.passed
	c.failed += o.failed
	c.skipped += o.skipped
	c.running += o.running
	c.canceled += o.canceled
	c.stale += o.stale
}

// status is the worst news first; "" means not (completely) run.
func (c testCounts) status() testexplorer.Status {
	switch {
	case c.failed > 0:
		return testexplorer.StatusFailed
	case c.running > 0:
		return testexplorer.StatusRunning
	case c.stale > 0:
		return testexplorer.StatusStale
	case c.canceled > 0:
		return testexplorer.StatusCanceled
	case c.total > 0 && c.skipped == c.total:
		return testexplorer.StatusSkipped
	case c.total > 0 && c.passed+c.skipped == c.total:
		return testexplorer.StatusPassed
	}
	return testexplorer.StatusNone
}

var testGlyphs = map[testexplorer.Status]string{
	testexplorer.StatusNone: "○", testexplorer.StatusRunning: "●", testexplorer.StatusPassed: "✓",
	testexplorer.StatusFailed: "✗", testexplorer.StatusSkipped: "»", testexplorer.StatusCanceled: "■",
	testexplorer.StatusStale: "≈",
}

func testStatusName(s testexplorer.Status) string {
	if s == testexplorer.StatusNone {
		return "never run"
	}
	return string(s)
}

type testNode struct {
	key, label, title string
	depth             int
	kids              []*testNode
	scope             testexplorer.Scope
	sel               testexplorer.Selection
	result            testKey // zero for groups
	counts            testCounts
	status            testexplorer.Status
	openByDefault     bool
	pos               testexplorer.Position
	info              []string // why the listing is incomplete or broken
}

func (a *App) testOpen(n *testNode) bool {
	if open, ok := a.tests.expanded[n.key]; ok {
		return open
	}
	return n.openByDefault
}

// testTree builds the hierarchy with statuses: workspace folder (when there
// are several), module, folder, package, test, subtests.
func (a *App) testTree() []*testNode {
	t := &a.tests
	roots := map[string]bool{}
	for _, m := range t.catalog.Modules {
		roots[m.Root] = true
	}
	var out []*testNode
	byRoot := map[string]*testNode{}
	for _, m := range t.catalog.Modules {
		if len(m.Packages) == 0 && m.Err == "" {
			continue
		}
		mod := &testNode{
			key: "m|" + m.Dir, label: firstNonEmpty(path.Base(m.Path), filepath.Base(m.Dir)), title: m.Path + " in " + m.Dir,
			scope: testexplorer.ScopeModule, sel: testexplorer.Selection{Dir: m.Dir}, openByDefault: true,
		}
		if m.Err != "" {
			mod.info = append(mod.info, m.Err)
		}
		if m.Work != "" && !m.InWork {
			mod.info = append(mod.info, "Not listed in "+m.Work+"; go commands here need GOWORK=off.")
		}
		a.testPackages(mod, m)
		a.testBrokenPackages(mod, m)
		if len(roots) < 2 {
			out = append(out, mod)
			continue
		}
		root := byRoot[m.Root]
		if root == nil {
			root = &testNode{
				key: "r|" + m.Root, label: a.folderName(m.Root), title: m.Root,
				scope: testexplorer.ScopeRoot, sel: testexplorer.Selection{Dir: m.Root}, openByDefault: true,
			}
			byRoot[m.Root] = root
			out = append(out, root)
		}
		root.kids = append(root.kids, mod)
	}
	for _, n := range out {
		a.settleTestNode(n, 0)
	}
	return out
}

func (a *App) testPackages(mod *testNode, m testexplorer.Module) {
	rels := make([]string, len(m.Packages))
	below := map[string]int{} // directory -> packages at or below it
	for i, p := range m.Packages {
		rel, err := filepath.Rel(m.Dir, p.Dir)
		if err != nil || remote.IsSSHPath(m.Dir) {
			rel = strings.TrimPrefix(strings.TrimPrefix(p.Dir, m.Dir), "/")
		}
		rels[i] = filepath.ToSlash(firstNonEmpty(rel, "."))
		for d := rels[i]; d != "."; d = path.Dir(d) {
			below[d]++
		}
	}
	folders := map[string]*testNode{}
	// parent is the node for the nearest directory above rel with two or more
	// packages under it.
	var parent func(rel string) (*testNode, string)
	parent = func(rel string) (*testNode, string) {
		for d := path.Dir(rel); d != "."; d = path.Dir(d) {
			if below[d] < 2 {
				continue
			}
			if n := folders[d]; n != nil {
				return n, d
			}
			up, base := parent(d)
			dir := testexplorer.ResolvePath(m.Dir, d)
			n := &testNode{
				key: "f|" + dir, label: strings.TrimPrefix(d, base+"/") + "/", title: dir,
				scope: testexplorer.ScopeFolder, sel: testexplorer.Selection{Dir: dir}, openByDefault: true,
			}
			folders[d] = n
			up.kids = append(up.kids, n)
			return n, d
		}
		return mod, ""
	}
	for i, p := range m.Packages {
		rel := rels[i]
		up, base := mod, ""
		if rel != "." {
			up, base = parent(rel)
		}
		label := strings.TrimPrefix(rel, base+"/")
		if rel == "." {
			label = path.Base(p.ImportPath)
		}
		id := testexplorer.ID{Root: p.Root, Module: m.Dir, Package: p.ImportPath}
		pkg := &testNode{
			key: "p|" + m.Dir + "|" + p.ImportPath, label: label, title: p.ImportPath + " in " + p.Dir,
			scope: testexplorer.ScopePackage, sel: testexplorer.Selection{IDs: []testexplorer.ID{id}},
			result: testKeyOf(id), info: p.Incomplete,
		}
		a.testNames(pkg, p)
		up.kids = append(up.kids, pkg)
	}
}

// testNames adds the tests of one package, subtests below their parents.
func (a *App) testNames(pkg *testNode, p testexplorer.Package) {
	byName := map[string]*testNode{}
	add := func(test testexplorer.Test) {
		name := test.ID.Name
		if byName[name] != nil {
			return
		}
		up, label := pkg, name
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			if up = byName[name[:i]]; up == nil {
				return
			}
			label = name[i+1:]
		}
		n := &testNode{
			key: "t|" + p.ModuleDir + "|" + p.ImportPath + "|" + name, label: label, title: name,
			scope: testexplorer.ScopeTest, sel: testexplorer.Selection{IDs: []testexplorer.ID{test.ID}},
			result: testKeyOf(test.ID), pos: test.Pos,
		}
		byName[name] = n
		up.kids = append(up.kids, n)
	}
	for _, test := range p.Tests {
		add(test)
	}
	var learned []testexplorer.Test
	for k, test := range a.tests.learned {
		if k.module == p.ModuleDir && k.pkg == p.ImportPath {
			learned = append(learned, test)
		}
	}
	sort.Slice(learned, func(i, j int) bool { return learned[i].ID.Name < learned[j].ID.Name })
	for _, test := range learned {
		add(test)
	}
}

// testBrokenPackages shows failures that no listed package accounts for, such
// as a module that go could not load.
func (a *App) testBrokenPackages(mod *testNode, m testexplorer.Module) {
	var names []string
	for k, r := range a.tests.results {
		if k.module == m.Dir && k.name == "" && r.Status == testexplorer.StatusFailed &&
			!slices.ContainsFunc(m.Packages, func(p testexplorer.Package) bool { return p.ImportPath == k.pkg }) {
			names = append(names, k.pkg)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		mod.kids = append(mod.kids, &testNode{
			key: "p|" + m.Dir + "|" + name, label: name, title: name, scope: testexplorer.ScopeModule,
			sel: testexplorer.Selection{Dir: m.Dir}, result: testKey{m.Dir, name, ""},
		})
	}
}

// testStatus is a result's status, stale once its module's sources moved on.
func (a *App) testStatus(r testResult) testexplorer.Status {
	if r.Status != testexplorer.StatusRunning && r.Status != testexplorer.StatusNone &&
		a.tests.touched[r.ID.Module].After(r.at) {
		return testexplorer.StatusStale
	}
	return r.Status
}

func (a *App) settleTestNode(n *testNode, depth int) {
	n.depth = depth
	for _, kid := range n.kids {
		a.settleTestNode(kid, depth+1)
		n.counts.add(kid.counts)
	}
	var own testResult
	if n.result.module != "" {
		own = a.tests.results[n.result]
	}
	status := a.testStatus(own)
	isTest := n.scope == testexplorer.ScopeTest
	switch {
	case isTest && len(n.kids) == 0:
		n.counts = testCounts{total: 1}
		n.countStatus(status)
	case status == testexplorer.StatusFailed && n.counts.failed == 0:
		// A failure of its own: a parent test, a build or a package error.
		if isTest || own.BuildFailed || n.result.name == "" {
			n.counts.failed++
			n.counts.total = max(n.counts.total, 1)
		}
	case isTest && status == testexplorer.StatusRunning && n.counts.running == 0:
		n.counts.running++
	}
	n.status = n.counts.status()
}

func (n *testNode) countStatus(s testexplorer.Status) {
	switch s {
	case testexplorer.StatusPassed:
		n.counts.passed++
	case testexplorer.StatusFailed:
		n.counts.failed++
	case testexplorer.StatusSkipped:
		n.counts.skipped++
	case testexplorer.StatusRunning:
		n.counts.running++
	case testexplorer.StatusCanceled:
		n.counts.canceled++
	case testexplorer.StatusStale:
		n.counts.stale++
	}
}

// flattenTests lists the visible rows. A filter keeps matches, their
// ancestors and everything below a match, all open.
func (a *App) flattenTests(nodes []*testNode) []*testNode {
	filter := strings.ToLower(strings.TrimSpace(a.tests.filter))
	var out []*testNode
	var walk func(n *testNode, matched bool) bool
	walk = func(n *testNode, matched bool) bool {
		matched = matched || filter != "" && strings.Contains(strings.ToLower(n.label+" "+n.title), filter) &&
			n.scope != testexplorer.ScopeModule && n.scope != testexplorer.ScopeRoot
		at := len(out)
		out = append(out, n)
		keep := filter == "" || matched
		if filter != "" || a.testOpen(n) {
			for _, kid := range n.kids {
				if walk(kid, matched) {
					keep = true
				}
			}
		}
		if !keep {
			out = out[:at]
		}
		return keep
	}
	for _, n := range nodes {
		walk(n, false)
	}
	return out
}

// testViewState lays the Tests sidebar out for the current window.
func (a *App) testViewState() testView {
	t := &a.tests
	if !t.open || a.mode != "explorer" {
		return testView{}
	}
	nodes := a.testTree()
	v := testView{Show: true, Running: t.run != nil}
	t.rows = a.flattenTests(nodes)
	var all testCounts
	for _, n := range nodes {
		all.add(n.counts)
	}
	if len(nodes) > 0 {
		v.Summary, v.Failed = a.testSummary(all), all.failed > 0
	}

	switch {
	case a.testRoots() == nil:
		v.Empty = "Open a Go project on disk to explore its tests."
	case t.discovering && len(t.catalog.Modules) == 0:
		v.Empty = "Discovering tests…"
	case len(nodes) == 0:
		v.Empty = "No Go tests found. Tests are read from *_test.go files in Go modules."
	case len(t.rows) == 0:
		v.Empty = "No tests match the filter."
	}
	switch {
	case len(t.catalog.Errors) > 0:
		v.Note = strings.Join(t.catalog.Errors, " ")
	case t.last.Done && len(t.last.Missing) > 0:
		v.Note = fmt.Sprintf("%d selected test(s) no longer exist.", len(t.last.Missing))
	case t.discovering && len(t.catalog.Modules) > 0:
		v.Note = "Discovering…"
	}
	v.Note = shortPath(v.Note)

	height := a.viewportH
	if height <= 0 {
		height = defaultHeight
	}
	height -= a.zx(windowControlTop) + a.zx(windowControlBottom)
	v.Coverage = a.coverageViewState(height / 3)
	height -= v.Coverage.Height
	selected := slices.IndexFunc(t.rows, func(n *testNode) bool { return n.key == t.selected })
	if selected >= 0 {
		v.Detail = a.testDetail(t.rows[selected], min(a.zx(testDetailMaxH), height*45/100))
		height -= v.Detail.Height
	}
	height -= a.zx(testChromeH)
	if v.Note != "" {
		height -= a.zx(18)
	}
	t.visible = max(1, height/a.zx(testRowH))

	// Rows above the window may appear during a run; the top row stays put.
	if t.topKey != "" {
		if i := slices.IndexFunc(t.rows, func(n *testNode) bool { return n.key == t.topKey }); i >= 0 {
			t.offset = i
		}
	}
	t.offset = max(0, min(t.offset, len(t.rows)-t.visible))
	t.topKey = ""
	if t.offset > 0 {
		t.topKey = t.rows[t.offset].key
	}
	end := min(len(t.rows), t.offset+t.visible)
	for _, n := range t.rows[t.offset:end] {
		v.Rows = append(v.Rows, a.testRow(n))
	}
	if len(t.rows) > t.visible {
		v.Position = fmt.Sprintf("%d–%d of %d", t.offset+1, end, len(t.rows))
	}
	return v
}

func (a *App) testSummary(c testCounts) string {
	parts := []string{fmt.Sprintf("%d tests", c.total)}
	if c.passed+c.failed+c.skipped+c.running+c.canceled+c.stale > 0 {
		parts = []string{fmt.Sprintf("%d passed", c.passed), fmt.Sprintf("%d failed", c.failed)}
		if c.skipped > 0 {
			parts = append(parts, fmt.Sprintf("%d skipped", c.skipped))
		}
		if c.canceled > 0 {
			parts = append(parts, fmt.Sprintf("%d canceled", c.canceled))
		}
		if c.stale > 0 {
			parts = append(parts, fmt.Sprintf("%d stale", c.stale))
		}
	}
	if a.tests.run != nil {
		parts = append([]string{"Running…"}, parts...)
	} else if len(a.tests.results) > 0 {
		var elapsed time.Duration
		for k, r := range a.tests.results {
			if k.name == "" {
				elapsed += r.Elapsed
			}
		}
		parts = append(parts, testElapsed(elapsed))
	}
	return strings.Join(parts, " · ")
}

func testElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func (a *App) testRow(n *testNode) testRowView {
	var meta []string
	r := a.tests.results[n.result]
	switch {
	case len(n.info) > 0 && n.counts.total == 0:
		meta = append(meta, "incomplete")
	case len(n.kids) > 0 && n.counts.failed > 0:
		meta = append(meta, fmt.Sprintf("%d/%d failed", n.counts.failed, n.counts.total))
	case len(n.kids) > 0:
		meta = append(meta, fmt.Sprint(n.counts.total))
	case r.Paused:
		meta = append(meta, "paused")
	case n.status != testexplorer.StatusNone && n.status != testexplorer.StatusPassed:
		meta = append(meta, string(n.status))
	}
	if r.BuildFailed {
		meta = []string{"build failed"}
	}
	if len(n.kids) == 0 && r.Status != "" && r.Status != testexplorer.StatusRunning {
		meta = append(meta, testElapsed(r.Elapsed))
	}
	open := len(n.kids) > 0 && (a.tests.filter != "" || a.testOpen(n))
	return testRowView{
		Key: n.key, Label: n.label, Title: shortPath(n.title) + " · " + testStatusName(n.status),
		Glyph: testGlyphs[n.status], Status: firstNonEmpty(string(n.status), "none"), Meta: strings.Join(meta, " "),
		Indent: 6 + 10*n.depth, Expandable: len(n.kids) > 0, Open: open, Selected: n.key == a.tests.selected,
	}
}

func (a *App) testDetail(n *testNode, height int) testDetailView {
	t := &a.tests
	r := t.results[n.result]
	d := testDetailView{
		Show: true, Height: height, Title: shortPath(n.title), Glyph: testGlyphs[n.status],
		Class: firstNonEmpty(string(n.status), "none"), Status: testStatusName(n.status),
	}
	if r.Status != "" && r.Status != testexplorer.StatusRunning {
		d.Status += " · " + testElapsed(r.Elapsed)
	}
	if r.Truncated {
		d.Status += " · output truncated"
	}

	t.locations = t.locations[:0]
	for _, p := range r.Failures {
		t.locations = append(t.locations, p)
		d.Locations = append(d.Locations, testLocationView{len(t.locations) - 1, fmt.Sprintf("%s:%d", filepath.Base(p.File), p.Line)})
		if len(d.Locations) == 3 {
			break
		}
	}

	lines := slices.Clone(n.info)
	if out := strings.TrimRight(r.Output, "\n"); out != "" {
		for _, line := range strings.Split(out, "\n") {
			// The window drops leading blanks and tabs.
			trimmed := strings.TrimLeft(line, " \t")
			indent := strings.Count(line[:len(line)-len(trimmed)], "\t")*4 + strings.Count(line[:len(line)-len(trimmed)], " ")
			lines = append(lines, strings.Repeat("\u00a0", indent/2)+trimmed)
		}
	}
	if len(n.kids) > 0 && n.counts.failed > 0 {
		var walk func(*testNode)
		walk = func(m *testNode) {
			for _, kid := range m.kids {
				if len(kid.kids) == 0 && kid.status == testexplorer.StatusFailed {
					lines = append(lines, "✗ "+kid.title)
				}
				walk(kid)
			}
		}
		walk(n)
	}
	if len(lines) == 0 {
		switch {
		case n.status == testexplorer.StatusNone && n.pos.File != "":
			lines = []string{"Not run yet.", fmt.Sprintf("Declared in %s:%d", filepath.Base(n.pos.File), n.pos.Line)}
		case n.status == testexplorer.StatusNone:
			lines = []string{"Not run yet.", n.title}
		default:
			lines = []string{"No output."}
		}
	}
	if n.status == testexplorer.StatusStale {
		lines = append([]string{"Sources changed since this ran."}, lines...)
	}
	for i := range lines {
		lines[i] = shortPath(lines[i])
	}
	room := max(1, (height-a.zx(testDetailHead))/a.zx(testLineH))
	t.detailOffset = max(0, min(t.detailOffset, len(lines)-room))
	end := min(len(lines), t.detailOffset+room)
	d.Lines = lines[t.detailOffset:end]
	if len(lines) > room {
		d.More = fmt.Sprintf("lines %d–%d of %d", t.detailOffset+1, end, len(lines))
	}
	return d
}

func (a *App) testNodeByKey(key string) (*testNode, int) {
	for i, n := range a.tests.rows {
		if n.key == key {
			return n, i
		}
	}
	return nil, -1
}

func (a *App) selectTest(key string) {
	if a.tests.selected != key {
		a.tests.selected, a.tests.detailOffset = key, 0
	}
}

func (a *App) setTestOpen(n *testNode, open bool) {
	if len(n.kids) == 0 || a.tests.filter != "" {
		return
	}
	if a.tests.expanded == nil {
		a.tests.expanded = map[string]bool{}
	}
	if open == n.openByDefault {
		delete(a.tests.expanded, n.key)
	} else {
		a.tests.expanded[n.key] = open
	}
}

// clickTest selects a row and folds or unfolds it. A second activation of a
// selected test without subtests jumps to it.
func (a *App) clickTest(ctx context.Context, key string) error {
	n, _ := a.testNodeByKey(key)
	if n == nil {
		return nil
	}
	again := a.tests.selected == key
	a.selectTest(key)
	switch {
	case len(n.kids) > 0:
		a.setTestOpen(n, !a.testOpen(n))
	case again && n.scope == testexplorer.ScopeTest:
		return a.jumpToTest(ctx)
	}
	a.refresh()
	return nil
}

// jumpToTest opens the first failure of the selected item, or its declaration.
func (a *App) jumpToTest(ctx context.Context) error {
	n, _ := a.testNodeByKey(a.tests.selected)
	if n == nil {
		return nil
	}
	r := a.tests.results[n.result].Result
	r.ID.Module, r.ID.Package, r.ID.Name = n.result.module, n.result.pkg, n.result.name
	pos, ok := testexplorer.Location(a.tests.catalog, r)
	if !ok {
		a.showToast("info", "No location", "Nothing to open for this item.")
		a.refresh()
		return nil
	}
	return a.openTestPosition(ctx, pos)
}

// openTestPosition opens a location. Test output is untrusted text, so it only
// reaches files inside the workspace.
func (a *App) openTestPosition(ctx context.Context, pos testexplorer.Position) error {
	open, ok := a.ws.PathFor(pos.File)
	if !a.ws.composite() {
		rel, err := filepath.Rel(testAbs(a.ws.Root), pos.File)
		open, ok = filepath.ToSlash(rel), err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if ok && !remote.IsSSHPath(pos.File) {
		ok = a.termLinkInsideWorkspace(pos.File)
	}
	if ok {
		if info, err := remote.Stat(pos.File); err != nil || info.IsDir() {
			ok = false
		}
	}
	if !ok {
		a.showToast("info", "File not opened", pos.File+" is missing or outside the workspace.")
		a.refresh()
		return nil
	}
	a.openFileAtPreview(a.activeGroup(), open, true)
	if a.ws.ByPath[open] == nil {
		return nil
	}
	return a.gotoLine(ctx, max(1, pos.Line), max(1, pos.Column))
}

func (a *App) runSelectedTest() {
	if n, _ := a.testNodeByKey(a.tests.selected); n != nil {
		a.runTestScope(n.scope, n.sel)
	}
}

func (a *App) scrollTests(rows int) {
	a.tests.offset += rows
	a.tests.topKey = ""
	a.refresh()
}

func (a *App) collapseTests() {
	a.tests.expanded = nil
	var walk func(*testNode)
	walk = func(n *testNode) {
		a.setTestOpen(n, n.scope != testexplorer.ScopePackage && n.scope != testexplorer.ScopeTest)
		for _, kid := range n.kids {
			walk(kid)
		}
	}
	for _, n := range a.testTree() {
		walk(n)
	}
	a.tests.offset, a.tests.topKey = 0, ""
	a.refresh()
}

func (a *App) testClickPrefix(ctx context.Context, _ ownframe.Box, key string) error {
	return a.clickTest(ctx, key)
}

func (a *App) testLocationClick(ctx context.Context, _ ownframe.Box, index string) error {
	if i, ok := actionIndex(index, ""); ok && i >= 0 && i < len(a.tests.locations) {
		return a.openTestPosition(ctx, a.tests.locations[i])
	}
	return nil
}

// testKeyDown handles the keys of a focused test row.
func (a *App) testKeyDown(ctx context.Context, key string) (bool, error) {
	focus := a.page.Form().FocusID()
	if !strings.HasPrefix(focus, testRowPrefix) || !a.view.Tests.Show || a.dialogOpen() || a.ctrl || a.alt {
		return false, nil
	}
	n, i := a.testNodeByKey(strings.TrimPrefix(focus, testRowPrefix))
	if n == nil {
		return false, nil
	}
	t := &a.tests
	move := func(to int) (bool, error) {
		to = max(0, min(to, len(t.rows)-1))
		a.selectTest(t.rows[to].key)
		a.refresh()
		// The detail pane changes the window, so place it after that.
		if to < t.offset {
			a.scrollTests(to - t.offset)
		} else if to >= t.offset+t.visible {
			a.scrollTests(to - t.offset - t.visible + 1)
		}
		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}
		return true, a.page.Form().Focus(ctx, testRowPrefix+t.selected)
	}
	switch key {
	case "enter", "numpadenter":
		// The submit that follows activates the row; clicking here too would
		// fold it twice.
		return true, nil
	case "arrowdown":
		return move(i + 1)
	case "arrowup":
		return move(i - 1)
	case "pagedown":
		return move(i + t.visible - 1)
	case "pageup":
		return move(i - t.visible + 1)
	case "home":
		return move(0)
	case "end":
		return move(len(t.rows) - 1)
	case "arrowright":
		a.setTestOpen(n, true)
		return move(i)
	case "arrowleft":
		if len(n.kids) > 0 && a.testOpen(n) && t.filter == "" {
			a.setTestOpen(n, false)
			return move(i)
		}
		for j := i - 1; j >= 0; j-- {
			if t.rows[j].depth < n.depth {
				return move(j)
			}
		}
		return true, nil
	case "space":
		a.selectTest(n.key)
		a.setTestOpen(n, !a.testOpen(n))
		return move(i)
	case "r":
		a.selectTest(n.key)
		a.runSelectedTest()
		return true, a.page.Redraw(ctx)
	case "c":
		a.selectTest(n.key)
		a.withCoverage(a.runSelectedTest)
		return true, a.page.Redraw(ctx)
	case "o":
		a.selectTest(n.key)
		a.refresh()
		if err := a.jumpToTest(ctx); err != nil {
			return true, err
		}
		return true, a.page.Redraw(ctx)
	}
	return false, nil
}

// testWheelAt scrolls the test list or the detail pane under the pointer.
func (a *App) testWheelAt(ctx context.Context, x, y, dy float64) (bool, error) {
	if !a.view.Tests.Show || dy == 0 {
		return false, nil
	}
	over := func(id string) bool {
		box, ok := findBoxID(a.page.Boxes(), id)
		return ok && x >= box.X && x < box.X+box.W && y >= box.Y && y < box.Y+box.H
	}
	rows := 3
	if dy > 0 {
		rows = -3
	}
	switch {
	case over("test-list"):
		a.scrollTests(rows)
	case over("coverage-list"):
		a.coverage.offset -= rows / 3
		a.refresh()
	case over("test-detail"):
		a.tests.detailOffset += rows
		a.refresh()
	default:
		return false, nil
	}
	return true, a.page.Redraw(ctx)
}
