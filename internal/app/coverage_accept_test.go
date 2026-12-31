package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// V.04: identically named tests in two roots; fix the one failure, rerun the
// failed ones with coverage, then modify the file.
func TestCoverageAcceptTwoRootsFixRerunAndStale(t *testing.T) {
	base := t.TempDir()
	const source = "package calc\n\nfunc Double(n int) int {\n\treturn %s\n}\n"
	const test = "package calc\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n"
	code := func(expr string) string { return strings.Replace(source, "%s", expr, 1) }
	writeTestFiles(t, base, map[string]string{
		"one/go.mod":       "module example.com/demo\n\ngo 1.22\n",
		"one/calc.go":      code("n * 2"),
		"one/calc_test.go": test,
		"two/go.mod":       "module example.com/demo\n\ngo 1.22\n",
		"two/calc.go":      code("n * 3"),
		"two/calc_test.go": test,
	})
	ctx := context.Background()
	a := openTestExplorer(t, filepath.Join(base, "one"))
	a.coverage.base = t.TempDir()
	if err := a.addFolder(ctx, filepath.Join(base, "two")); err != nil {
		t.Fatal(err)
	}
	waitTests(t, a, "two roots", func() bool { return !a.tests.discovering && len(a.tests.catalog.Modules) == 2 })
	clickAction(t, a, "test-run-all")
	clickAction(t, a, "confirm-ok")
	finishRun(t, a)

	status := func(folder string) testexplorer.Status {
		t.Helper()
		for _, r := range a.rawTestResults() {
			if r.ID.Name == "TestDouble" && r.ID.Module == filepath.Join(base, folder) {
				return r.Status
			}
		}
		t.Fatalf("no result for %s", folder)
		return ""
	}
	if status("one") != testexplorer.StatusPassed || status("two") != testexplorer.StatusFailed {
		t.Fatalf("first run: one=%s two=%s", status("one"), status("two"))
	}

	// Fix the failure in the second root only.
	writeTestFiles(t, base, map[string]string{"two/calc.go": code("n * 2")})
	a.testsFileChanged(filepath.Join(base, "two", "calc.go"))
	if err := a.coverageCommand(ctx, "rerun-failed"); err != nil {
		t.Fatal(err)
	}
	if targets := a.tests.pending.targets; len(targets) != 1 || targets[0].ModuleDir != filepath.Join(base, "two") {
		t.Fatalf("rerun targets = %+v", targets)
	}
	clickAction(t, a, "confirm-ok")
	finishCoverage(t, a)
	report := a.coverage.tracker.Latest()
	if report == nil || len(report.Files) != 1 || report.Total.Covered != report.Total.Total || a.coverage.tracker.Stale() {
		t.Fatalf("report = %+v", report)
	}
	if status("one") != testexplorer.StatusPassed || status("two") != testexplorer.StatusPassed {
		t.Fatalf("rerun: one=%s two=%s", status("one"), status("two"))
	}

	// The unrelated root changes: the report of the second stays current.
	writeTestFiles(t, base, map[string]string{"one/calc.go": code("n + n")})
	a.testsFileChanged(filepath.Join(base, "one", "calc.go"))
	a.refresh()
	if a.coverage.tracker.Stale() || status("two") != testexplorer.StatusPassed {
		t.Fatalf("unrelated change: stale=%v two=%s", a.coverage.tracker.Stale(), status("two"))
	}

	// The covered file changes: its report is stale.
	writeTestFiles(t, base, map[string]string{"two/calc.go": code("2 * n")})
	a.testsFileChanged(filepath.Join(base, "two", "calc.go"))
	waitTests(t, a, "stale", func() bool { return a.coverage.tracker.Stale() })
}
