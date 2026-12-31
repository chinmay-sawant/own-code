package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/coverage"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

const coverageCalc = `package calc

// Größe is the multi-byte identifier before a missed block.
func Größe(n int) int {
	if n > 0 {
		return n
	}
	return -n
}

func Sign(größe int) int { if größe < 0 { return -1 }; return 1 }
`

const coverageCalcTest = `package calc

import "testing"

func TestGröße(t *testing.T) {
	if Größe(2) != 2 {
		t.Fatal("size")
	}
}

func TestSign(t *testing.T) {
	if Sign(2) != 1 {
		t.Fatal("sign")
	}
}
`

func coverageProject(t *testing.T) (*App, string) {
	t.Helper()
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"go.mod":            "module example.com/demo\n\ngo 1.22\n",
		"calc/calc.go":      coverageCalc,
		"calc/calc_test.go": coverageCalcTest,
	})
	a := openTestExplorer(t, root)
	a.coverage.base = t.TempDir()
	return a, root
}

func finishCoverage(t *testing.T, a *App) {
	t.Helper()
	finishRun(t, a)
	waitTests(t, a, "coverage", func() bool { return a.coverage.pending.Load() == 0 && !a.coverage.changed.Load() })
}

func runCoverage(t *testing.T, a *App) {
	t.Helper()
	clickAction(t, a, "cov-run-all")
	if files := strings.Join(a.view.Confirm.Files, "\n"); a.view.Confirm.Title != "Run tests with coverage?" ||
		!strings.Contains(files, "go test -json -p 1 -count=1 -coverprofile '<private temp file>' ./...") {
		t.Fatalf("confirmation = %+v", a.view.Confirm)
	}
	clickAction(t, a, "confirm-ok")
	finishCoverage(t, a)
}

// marks lists "line:class" of the marked rows of the first pane.
func coverageMarks(a *App) []string {
	var out []string
	for _, r := range a.view.Rows {
		if r.Cov != "" && r.No > 0 {
			out = append(out, r.Cov+":"+itoa(r.No))
		}
	}
	return out
}

func TestCoverageRunMarkersStaleAndNavigation(t *testing.T) {
	a, root := coverageProject(t)
	ctx := context.Background()
	a.openFile("calc/calc.go")
	runCoverage(t, a)

	report := a.coverage.tracker.Latest()
	if report == nil || len(report.Partial) != 0 || report.Total.Covered == 0 || report.Total.Covered == report.Total.Total {
		t.Fatalf("report = %+v", report)
	}
	want := []string{"covered:5", "covered:6", "missed:8", "mixed:11"}
	if got := coverageMarks(a); !slices.Equal(got, want) {
		t.Fatalf("marks = %q, want %q", got, want)
	}
	panel := a.view.Tests.Coverage
	if !panel.Show || !strings.HasPrefix(panel.Title, "Coverage ") || !strings.HasPrefix(panel.Meta, "workspace · ") ||
		!strings.HasPrefix(panel.File, "calc.go: ") || len(panel.Rows) == 0 || panel.Rows[0].Title != "example.com/demo/calc" {
		t.Fatalf("panel = %+v", panel)
	}
	if left, _ := filepath.Glob(filepath.Join(a.coverage.base, "*")); len(left) != 0 {
		t.Fatalf("artifacts left: %v", left)
	}

	// Next and previous missed: line 8, then the block inside line 11.
	for _, want := range []int{8, 11, 8} {
		if err := a.gotoMissed(ctx, false); err != nil {
			t.Fatal(err)
		}
		// The column counts runes, past a tab and past multi-byte names.
		line, col := offsetLineCol(a.edit.Text(), a.editCaret)
		text := strings.Split(coverageCalc, "\n")[line]
		at := strings.Index(text, map[int]string{8: "return -n", 11: "return -1"}[want])
		if line+1 != want || col != len([]rune(text[:at])) {
			t.Fatalf("next missed: line %d column %d, want %d", line+1, col, want)
		}
	}
	a.shift = true
	if handled, err := a.coverageKeyDown(ctx, "f7"); !handled || err != nil {
		t.Fatal(handled, err)
	}
	a.shift = false
	if line, _ := offsetLineCol(a.edit.Text(), a.editCaret); line+1 != 11 {
		t.Fatalf("previous missed: line %d", line+1)
	}

	// Hide, show: the report stays.
	clickAction(t, a, "cov-toggle")
	if got := coverageMarks(a); got != nil || a.view.Tests.Coverage.Title == "Coverage" {
		t.Fatalf("hidden: %q", got)
	}
	clickAction(t, a, "cov-toggle")
	if got := coverageMarks(a); !slices.Equal(got, want) {
		t.Fatalf("shown again: %q", got)
	}

	// A dirty edit hides the markers; undoing it brings them back.
	before := a.edit.Text()
	a.applyEditText("// x\n" + before)
	a.refresh()
	if got := coverageMarks(a); got != nil || !a.coverage.tracker.Stale() {
		t.Fatalf("dirty: %q stale=%v", got, a.coverage.tracker.Stale())
	}
	a.applyEditText(before)
	a.refresh()
	waitTests(t, a, "clean again", func() bool { return !a.coverage.tracker.Stale() })
	a.refresh()
	if got := coverageMarks(a); !slices.Equal(got, want) {
		t.Fatalf("after undo: %q dirty=%v", got, a.isDirty("calc/calc.go"))
	}

	// An external write is stale until the content matches again.
	path := filepath.Join(root, "calc", "calc.go")
	writeTestFiles(t, root, map[string]string{"calc/calc.go": "// moved\n" + coverageCalc})
	a.testsFileChanged(path)
	waitTests(t, a, "stale", func() bool { return a.coverage.tracker.Stale() })
	a.refresh()
	if got := coverageMarks(a); got != nil || !strings.Contains(a.view.Tests.Coverage.Meta, "stale") {
		t.Fatalf("external write: %q %q", got, a.view.Tests.Coverage.Meta)
	}
	if _, ok := a.coverage.tracker.NextMissed("", "", 1, 0); ok {
		t.Fatal("navigated into a stale file")
	}
	writeTestFiles(t, root, map[string]string{"calc/calc.go": coverageCalc})
	a.testsFileChanged(path)
	waitTests(t, a, "fresh", func() bool { return !a.coverage.tracker.Stale() })

	// A branch change invalidates and rechecks.
	a.changes.Branch = "other"
	a.pollCoverage(ctx)
	waitTests(t, a, "rechecked", func() bool { return !a.coverage.tracker.Stale() })

	// A moved file is stale.
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	a.testsFileChanged(path, path+".bak")
	waitTests(t, a, "moved", func() bool { return a.coverage.tracker.Stale() })

	clickAction(t, a, "cov-clear")
	if a.coverage.tracker.Latest() != nil || a.view.Tests.Coverage.Show || coverageMarks(a) != nil {
		t.Fatal("clear kept the report")
	}
}

func TestCoveragePartialCancelAndScope(t *testing.T) {
	a, root := coverageProject(t)
	ctx := context.Background()
	runCoverage(t, a)
	complete := a.coverage.tracker.Latest()

	// A failed test makes the next report partial; the complete one is kept.
	writeTestFiles(t, root, map[string]string{"calc/calc_test.go": strings.Replace(coverageCalcTest, `!= 1`, `!= 9`, 1)})
	runCoverage(t, a)
	partial := a.coverage.tracker.Latest()
	if partial == complete || !slices.Contains(partial.Partial, "1 test(s) failed") || a.coverage.tracker.LastComplete() != complete {
		t.Fatalf("partial = %+v", partial)
	}
	if meta := a.view.Tests.Coverage.Meta; !strings.Contains(meta, "partial") {
		t.Fatalf("meta = %q", meta)
	}

	// A canceled run publishes nothing and leaves no artifacts.
	clickAction(t, a, "cov-rerun")
	clickAction(t, a, "confirm-ok")
	a.stopTestRun()
	finishCoverage(t, a)
	if a.coverage.tracker.Latest() != partial {
		t.Fatal("a canceled run replaced the report")
	}
	// A superseded one neither.
	clickAction(t, a, "cov-rerun")
	clickAction(t, a, "confirm-ok")
	a.startTestRun(testPlan{scope: a.coverage.plan.scope, targets: a.coverage.plan.targets})
	finishCoverage(t, a)
	if a.coverage.tracker.Latest() != partial {
		t.Fatal("a superseded run replaced the report")
	}
	if left, _ := filepath.Glob(filepath.Join(a.coverage.base, "*")); len(left) != 0 {
		t.Fatalf("artifacts left: %v", left)
	}

	// Test scope says that it covers part of the package.
	a.openFile("calc/calc_test.go")
	if err := a.gotoLine(ctx, 6, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.coverageCommand(ctx, "run-cursor"); err != nil {
		t.Fatal(err)
	}
	if !a.confirmOpen || !strings.Contains(a.confirmMsg, coveragePartlyNote) || !a.tests.pending.cover || a.tests.cover {
		t.Fatalf("cursor scope: %q %+v", a.confirmMsg, a.tests.pending)
	}
	a.closeConfirm()
}

// Two folders with a module of the same name and a calc.go each, one of them
// outside the go.work that sits above it.
func TestCoverageTwoRootsAndNoWorkspace(t *testing.T) {
	base := t.TempDir()
	writeTestFiles(t, base, map[string]string{
		"go.work":               "go 1.22\n\nuse ./other\n",
		"other/go.mod":          "module example.com/other\n\ngo 1.22\n",
		"one/go.mod":            "module example.com/demo\n\ngo 1.22\n",
		"one/calc/calc.go":      coverageCalc,
		"one/calc/calc_test.go": coverageCalcTest,
		"two/go.mod":            "module example.com/demo\n\ngo 1.22\n",
		"two/calc/calc.go":      coverageCalc,
		"two/calc/calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestNone(t *testing.T) { Größe(-1) }\n",
	})
	a := openTestExplorer(t, filepath.Join(base, "one"))
	a.coverage.base = t.TempDir()
	if err := a.addFolder(context.Background(), filepath.Join(base, "two")); err != nil {
		t.Fatal(err)
	}
	waitTests(t, a, "two roots", func() bool { return !a.tests.discovering && len(a.tests.catalog.Modules) == 2 })
	runCoverage(t, a)
	report := a.coverage.tracker.Latest()
	if report == nil || len(report.Files) != 2 || len(report.Partial) != 0 {
		t.Fatalf("report = %+v", report)
	}
	for folder, want := range map[string]string{"one": "covered:6", "two": "missed:6"} {
		path, ok := a.ws.PathFor(filepath.Join(base, folder, "calc", "calc.go"))
		if !ok {
			t.Fatal("no workspace path for", folder)
		}
		a.openFile(path)
		a.refresh()
		if got := coverageMarks(a); !slices.Contains(got, want) {
			t.Fatalf("%s (%q): %q, want %s", folder, path, got, want)
		}
		if err := a.gotoMissed(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		if a.activeDocPath() != path {
			t.Fatalf("missed block of %s opened %s", path, a.activeDocPath())
		}
	}
}

// 100,000 lines: only visible rows are decorated, through full draws, toggles
// and in-place scroll patches. The timings are logged, not asserted.
func TestCoverageLargeFileScrollAndToggle(t *testing.T) {
	root := t.TempDir()
	var source, profile strings.Builder
	source.WriteString("package big\n")
	profile.WriteString("mode: count\n")
	const funcs = 33333
	for i := range funcs {
		fmt.Fprintf(&source, "func f%d() int {\n\treturn %d\n}\n", i, i)
		line := 2 + 3*i
		fmt.Fprintf(&profile, "example.com/big/big.go:%d.%d,%d.2 1 %d\n", line, len(fmt.Sprintf("func f%d() int {", i)), line+2, i%2*7)
	}
	writeTestFiles(t, root, map[string]string{"go.mod": "module example.com/big\n\ngo 1.22\n", "big.go": source.String()})
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	ctx := context.Background()
	a.Page().SetSize(1280, 800)
	a.openFile("big.go")
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	timed := func(what string, fn func()) {
		const n = 20
		start := time.Now()
		for range n {
			fn()
		}
		t.Logf("%s: %v each", what, time.Since(start)/n)
	}
	y := 0
	scroll := func() {
		y += 20 * a.zx(rowH)
		if err := a.scrollToPatched(ctx, y); err != nil {
			t.Fatal(err)
		}
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	timed("scroll without coverage", scroll)

	start := time.Now()
	dirs := []coverage.PackageDir{{Root: root, ModuleDir: root, ImportPath: "example.com/big", Dir: root, Files: []string{"big.go"}}}
	snapshot, err := coverage.Capture(ctx, dirs)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := coverage.Parse([]byte(profile.String()))
	if err != nil {
		t.Fatal(err)
	}
	b := coverage.NewBuilder(testexplorer.RunSpec{ID: 1, Scope: testexplorer.ScopeWorkspace, Started: time.Now()}, dirs, snapshot)
	if err := b.Add(testexplorer.Target{Root: root, ModuleDir: root}, parsed); err != nil {
		t.Fatal(err)
	}
	report, err := b.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a.coverage.tracker.Begin(1)
	if !a.coverage.tracker.Publish(report) || report.Total.Total != funcs {
		t.Fatalf("report total %+v, unresolved %v", report.Total, report.Unresolved)
	}
	t.Logf("background parse and report: %v", time.Since(start))

	draw := func() {
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	start = time.Now()
	draw()
	t.Logf("first draw with coverage (digests the open file): %v", time.Since(start))
	if len(coverageMarks(a)) == 0 || !strings.Contains(a.view.Rows[0].CovHint+a.view.Rows[1].CovHint+a.view.Rows[2].CovHint, "hits") {
		t.Fatalf("no marks: %q", coverageMarks(a))
	}
	timed("toggle", func() { a.toggleCoverage(); draw() })
	timed("scroll with coverage", scroll)
	top := a.view.Rows[0].Line
	for _, r := range a.view.Rows {
		// Lines 2+3i and 3+3i hold the block of function i.
		want := ""
		if i := (r.Line - 1) / 3; r.Line > 0 && (r.Line-1)%3 == 1 {
			want = []string{"missed", "covered"}[i%2]
		}
		if r.Cov != want {
			t.Fatalf("after scrolling to line %d: line %d is %q, want %q", top+1, r.Line+1, r.Cov, want)
		}
	}
	timed("decorate visible rows", func() { a.decorateCoverage(a.activeDoc(), a.view.Rows) })

	// Typing drops the markers without hashing, parsing or running anything.
	a.beginEditAt(top, 0)
	a.applyEditText("x" + a.edit.Text())
	draw()
	if coverageMarks(a) != nil || a.coverage.pending.Load() != 0 || a.tests.runner.Current() != nil {
		t.Fatal("typing left markers or started work")
	}
	timed("invalidate per keystroke", func() { a.invalidateCoverage("big.go") })
}
