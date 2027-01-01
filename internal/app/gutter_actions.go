package app

import (
	"context"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
	"github.com/chinmay-sawant/ownframe"
)

// Gutter buttons: the Quick Fix bulb on lines with diagnostics and the Run
// button beside tests (Run/Debug for Go).

const (
	gutterActFix  = "fix"
	gutterActTest = "test"
)

var testFuncPattern = regexp.MustCompile(`^func ((?:Test|Benchmark|Fuzz|Example)(?:[^a-z(\[\s][\p{L}\p{N}_]*)?)\(`)

// testFuncName is the test a source line declares, or "".
func testFuncName(file, line string) string {
	if !strings.HasSuffix(file, "_test.go") {
		return ""
	}
	m := testFuncPattern.FindStringSubmatch(line)
	if m == nil || m[1] == "TestMain" {
		return ""
	}
	return m[1]
}

// decorateGutterActions picks the button of each row's first gutter cell.
func (a *App) decorateGutterActions(doc *fileDoc, rows []codeRow) {
	if doc == nil {
		return
	}
	isGo := strings.HasSuffix(doc.Path, "_test.go")
	lang := testLangOf(doc.Path)
	var lines []string
	// Splitting a live edit buffer is not free: only for files that can hold tests.
	if lang == testLangRust || (lang != testLangGo && isTestFile(doc.Path, "")) {
		lines = a.gutterLines(doc)
	}
	for i := range rows {
		row := &rows[i]
		switch {
		case row.No == 0:
		case row.DiagMark != "":
			row.Act = gutterActFix
		case isGo:
			var text strings.Builder
			for _, s := range row.Segments {
				text.WriteString(s.Text)
			}
			if testFuncName(doc.Path, text.String()) != "" {
				row.Act = gutterActTest
			}
		case testNameOnLine(doc.Path, lines, row.No-1) != "":
			row.Act = gutterActTest
		}
	}
}

// lineDiagnostic is the start column of the first diagnostic on a 1-based
// line, or -1.
func (a *App) lineDiagnostic(file string, line int) int {
	if a.lspm == nil {
		return -1
	}
	col := -1
	for _, d := range a.lspm.diags[file] {
		if !d.Unopened && d.Line == line-1 && (col < 0 || d.From < col) {
			col = d.From
		}
	}
	return col
}

// quickFixLine puts the caret on the diagnostic and lists its code actions.
func (a *App) quickFixLine(ctx context.Context, line int) error {
	a.setFocusGroup(0)
	doc := a.gutterDoc(0)
	if doc == nil {
		return nil
	}
	col := a.lineDiagnostic(doc.Path, line)
	if col < 0 {
		return nil
	}
	a.beginEditAt(line-1, 0)
	if !a.editing || a.edit == nil {
		return nil
	}
	text := a.edit.Text()
	col = min(col, len([]rune(lineTextAt(text, line-1))))
	a.editCaret = lineRuneOffsetInText(text, line-1) + col
	a.editAnchor = a.editCaret
	a.refresh()
	return a.codeActionsAtCaret(ctx)
}

// gutterTestMenu offers Run and Debug beside the clicked button.
func (a *App) gutterTestMenu(box ownframe.Box, line int) {
	target := "0:" + itoa(line)
	items := []ownframe.MenuItem{{ID: gutterMenuPrefix + "test-run:" + target, Label: "Run Test", Enabled: true}}
	if doc := a.gutterDoc(0); doc != nil && testLangOf(doc.Path) == testLangGo {
		items = append(items, ownframe.MenuItem{ID: gutterMenuPrefix + "test-debug:" + target, Label: "Debug Test", Enabled: true})
	}
	a.presentMenu(int(box.X+box.W), int(box.Y), items)
}

// runGutterTest runs one test of file through the Tests view, waiting for
// discovery when it has not finished.
func (a *App) runGutterTest(ctx context.Context, file, name string) {
	if name == "" || a.ws == nil || a.ws.Sample {
		a.showToast("info", "Nothing to run", "Open a project on disk.")
		return
	}
	a.openTests(ctx)
	if a.startTests() == nil {
		a.showToast("info", "Tests unavailable", "Open a project on disk.")
		return
	}
	abs := testAbs(a.ws.Abs(file))
	find := func() (testexplorer.ID, bool) {
		for _, m := range a.tests.catalog.Modules {
			for _, p := range m.Packages {
				for _, t := range p.Tests {
					if t.ID.Name == name && t.Pos.File == abs {
						return t.ID, true
					}
				}
			}
		}
		return testexplorer.ID{}, false
	}
	run := func() {
		if id, ok := find(); ok {
			a.runTestScope(testexplorer.ScopeTest, testexplorer.Selection{IDs: []testexplorer.ID{id}})
			return
		}
		a.showToast("info", "Nothing to run", name+" was not discovered. Save the file, or check the build tags.")
		a.refresh()
	}
	// openTests restarts discovery; a test already in the catalog need not wait.
	if _, ok := find(); !ok && a.tests.discovering {
		a.tests.queuedRun = run
		a.showToast("info", "Tests", "Discovering tests; "+name+" runs when that finishes.")
		return
	}
	run()
}

// debugGutterTest launches Delve in test mode on one test.
func (a *App) debugGutterTest(ctx context.Context, file, name string) error {
	if name == "" || a.ws == nil || a.ws.Sample {
		a.showToast("info", "Cannot debug", "Open a project on disk.")
		return nil
	}
	if a.isDirty(file) {
		a.showToast("info", "Save first", "Delve builds the file on disk.")
		return nil
	}
	exact := "^" + name + "$"
	args := []string{"-test.run", exact}
	if strings.HasPrefix(name, "Benchmark") {
		args = []string{"-test.run", "^$", "-test.bench", exact}
	}
	// A failed launch is already reported by the debugger.
	_ = a.launchDebug(ctx, "dlv", []string{"dap", "--check-go-version=false"}, path.Dir(filepath.ToSlash(file)), "test", args)
	return nil
}
