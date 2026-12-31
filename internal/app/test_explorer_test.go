package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

const testExplorerParse = `package parser

import "testing"

func TestParse(t *testing.T) {
	for _, name := range []string{"valid", "bad+input"} {
		t.Run(name, func(t *testing.T) {
			if name == "%s" {
				t.Errorf("cannot parse %%s", name)
			}
		})
	}
}
`

func writeTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// twoModules is the worked failure: only bad+input of module b fails.
func twoModules(t *testing.T) (*App, string) {
	t.Helper()
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"a/go.mod":                "module example.com/a\n\ngo 1.22\n",
		"a/parser/parser_test.go": strings.Replace(testExplorerParse, "%s\" {", "none\" {", 1),
		"b/go.mod":                "module example.com/b\n\ngo 1.22\n",
		"b/parser/parser_test.go": strings.Replace(testExplorerParse, "%s\" {", "bad+input\" {", 1),
	})
	// The template writes %% for Errorf.
	for _, name := range []string{"a/parser/parser_test.go", "b/parser/parser_test.go"} {
		p := filepath.Join(root, name)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFiles(t, root, map[string]string{name: strings.ReplaceAll(string(b), "%%", "%")})
	}
	return openTestExplorer(t, root), root
}

func openTestExplorer(t *testing.T, root string) *App {
	t.Helper()
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.Page().SetSize(1280, 800)
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.openTests(context.Background())
	waitTests(t, a, "discovery", func() bool { return !a.tests.discovering })
	return a
}

func waitTests(t *testing.T, a *App, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if err := a.tickWatch(context.Background()); err != nil {
			t.Fatal(err)
		}
		if done() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func finishRun(t *testing.T, a *App) {
	t.Helper()
	if a.tests.run == nil {
		t.Fatalf("no run started: confirm %v %q toast %+v", a.confirmOpen, a.confirmKind, a.toast)
	}
	waitTests(t, a, "the run", func() bool { return a.tests.run == nil })
}

func clickAction(t *testing.T, a *App, action string) {
	t.Helper()
	ctx := context.Background()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, box := range a.Page().Boxes() {
		if box.Action == action {
			if err := a.onClick(ctx, box); err != nil {
				t.Fatal(err)
			}
			if err := a.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("no box with action %q", action)
}

func rowFor(t *testing.T, a *App, suffix string) testRowView {
	t.Helper()
	for _, row := range a.view.Tests.Rows {
		if strings.HasSuffix(row.Key, suffix) {
			return row
		}
	}
	var keys []string
	for _, row := range a.view.Tests.Rows {
		keys = append(keys, row.Key)
	}
	t.Fatalf("no row %q in %q", suffix, keys)
	return testRowView{}
}

func TestExplorerTwoModuleFailure(t *testing.T) {
	a, root := twoModules(t)
	ctx := context.Background()
	if a.view.Tests.Summary != "2 tests" || len(a.tests.results) != 0 {
		t.Fatalf("after discovery: %q, %d results", a.view.Tests.Summary, len(a.tests.results))
	}

	clickAction(t, a, "test-run-all")
	view := a.view.Confirm
	if !view.Show || !view.Test || a.tests.run != nil ||
		!slices.Contains(view.Files, "in "+filepath.Join(root, "b")) ||
		!slices.Contains(view.Files, "go test -json -p 1 -count=1 ./...") {
		t.Fatalf("confirmation = %+v", view)
	}
	clickAction(t, a, "confirm-ok")
	finishRun(t, a)
	if a.tests.last.Spec.ID == 0 || a.tests.last.Spec.SourceRevision == "" {
		t.Fatalf("run spec = %+v", a.tests.last.Spec)
	}
	if got := a.view.Tests.Summary; !strings.HasPrefix(got, "3 passed · 1 failed") {
		t.Fatalf("summary = %q", got)
	}

	// Open module b's package and test, then the failing case.
	moduleB := filepath.Join(root, "b")
	pkg := "p|" + moduleB + "|example.com/b/parser"
	test := "t|" + moduleB + "|example.com/b/parser|TestParse"
	clickAction(t, a, "tx:"+pkg)
	clickAction(t, a, "tx:"+test)
	bad := test + "/bad+input"
	clickAction(t, a, "tx:"+bad)
	if row := rowFor(t, a, "/bad+input"); row.Status != "failed" || !row.Selected {
		t.Fatalf("row = %+v", row)
	}
	detail := a.view.Tests.Detail
	if len(detail.Locations) != 1 || !strings.Contains(strings.Join(detail.Lines, "\n"), "cannot parse bad+input") {
		t.Fatalf("detail = %+v", detail)
	}
	clickAction(t, a, "tx-loc:0")
	if got := a.activeDocPath(); got != "b/parser/parser_test.go" {
		t.Fatalf("jumped to %q", got)
	}
	want := filepath.Join(moduleB, "parser", "parser_test.go")
	if pos := a.tests.locations[0]; pos.File != want || pos.Line != 9 {
		t.Fatalf("location = %+v", pos)
	}

	// Rerun excludes module a and the valid case.
	clickAction(t, a, "test-rerun-failed")
	targets := a.tests.pending.targets
	if len(targets) != 1 || targets[0].ModuleDir != moduleB ||
		!slices.Contains(a.view.Confirm.Files, `go test -json -p 1 -count=1 -run '^TestParse$/^bad[+]input$' ./parser`) {
		t.Fatalf("rerun = %+v, %q", targets, a.view.Confirm.Files)
	}
	clickAction(t, a, "confirm-ok")
	finishRun(t, a)
	if got := a.view.Tests.Summary; !strings.HasPrefix(got, "3 passed · 1 failed") {
		t.Fatalf("summary after rerun = %q", got)
	}

	// Fix b: the save marks the module stale, the rerun clears the failure.
	source, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	writeTestFiles(t, root, map[string]string{"b/parser/parser_test.go": strings.Replace(string(source), `"bad+input" {`, `"never" {`, 1)})
	a.testsFileChanged(want)
	waitTests(t, a, "stale", func() bool { return !a.tests.discovering && rowFor(t, a, "/bad+input").Status == "stale" })
	a.rerunFailedTests()
	if err := a.onKeyDown(ctx, "enter"); err != nil {
		t.Fatal(err)
	}
	finishRun(t, a)
	if row := rowFor(t, a, "/bad+input"); row.Status != "passed" {
		t.Fatalf("after fix: %+v", row)
	}
	a.rerunFailedTests()
	if a.confirmOpen || a.toast.Message != "No failed tests." {
		t.Fatalf("rerun after fix: confirm %v, %+v", a.confirmOpen, a.toast)
	}
}

func TestExplorerKeysFilterAndState(t *testing.T) {
	a, root := twoModules(t)
	ctx := context.Background()
	key := func(name string) {
		t.Helper()
		if err := a.onKeyDown(ctx, name); err != nil {
			t.Fatal(err)
		}
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	first := a.view.Tests.Rows[0].Key
	if err := a.Page().Form().Focus(ctx, testRowPrefix+first); err != nil {
		t.Fatal(err)
	}
	key("arrowdown") // package
	key("arrowright")
	key("arrowdown") // TestParse
	test := "t|" + filepath.Join(root, "a") + "|example.com/a/parser|TestParse"
	if a.tests.selected != test || a.Page().Form().FocusID() != testRowPrefix+test {
		t.Fatalf("selected %q focus %q", a.tests.selected, a.Page().Form().FocusID())
	}
	key("o")
	if a.activeDocPath() != "a/parser/parser_test.go" {
		t.Fatalf("jump opened %q", a.activeDocPath())
	}
	if err := a.Page().Form().Focus(ctx, testRowPrefix+test); err != nil {
		t.Fatal(err)
	}
	key("r")
	if !a.confirmOpen || a.tests.pending.targets[0].Run != "^TestParse$" {
		t.Fatalf("r: %v %+v", a.confirmOpen, a.tests.pending)
	}
	key("escape")
	if a.confirmOpen || a.tests.run != nil {
		t.Fatal("escape did not cancel")
	}
	if err := a.Page().Form().Focus(ctx, testRowPrefix+test); err != nil {
		t.Fatal(err)
	}
	key("arrowleft") // parent package
	key("arrowleft") // collapse it
	if strings.Contains(a.tests.selected, "TestParse") || len(a.view.Tests.Rows) != 4 {
		t.Fatalf("after collapse: %q, %d rows", a.tests.selected, len(a.view.Tests.Rows))
	}

	// Enter is a key press followed by a submit that activates the focused row.
	a.tests.expanded = nil
	a.refresh()
	row := testRowPrefix + "p|" + filepath.Join(root, "a") + "|example.com/a/parser"
	a.selectTest(strings.TrimPrefix(row, testRowPrefix))
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Form().Focus(ctx, row); err != nil {
		t.Fatal(err)
	}
	key("enter")
	if err := a.Page().Edit().Submit(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.view.Tests.Rows) != 5 {
		t.Fatalf("enter did not expand: %d rows", len(a.view.Tests.Rows))
	}
	if rows := testDynamicRows(">test tags integration"); len(rows) != 1 || rows[0].Cmd != testCmdPrefix+"tags:integration" {
		t.Fatalf("tag rows = %+v", rows)
	}

	// Run the test at the caret and the current package from the palette.
	for command, run := range map[string]string{"cursor": "^TestParse$", "package": ""} {
		a.scrollY = 0
		if command == "cursor" {
			if err := a.gotoLine(ctx, 7, 1); err != nil {
				t.Fatal(err)
			}
			a.scrollY = a.zx(rowH) * 6
		}
		if err := a.runPaletteCommand(ctx, testCmdPrefix+command); err != nil {
			t.Fatal(err)
		}
		if !a.confirmOpen || a.tests.pending.targets[0].Run != run {
			t.Fatalf("%s: %v %+v %+v", command, a.confirmOpen, a.tests.pending, a.toast)
		}
		a.closeConfirm()
	}

	// Filter and expansion survive a restart of the view.
	a.tests.filter = "bad"
	a.refresh()
	if len(a.view.Tests.Rows) != 0 {
		t.Fatalf("filter before any run: %+v", a.view.Tests.Rows)
	}
	a.tests.filter = "parse"
	a.tests.expanded = map[string]bool{first: false}
	saved := a.sessionState().Tests
	a.resetTests()
	a.restoreTestState(saved)
	if !a.tests.open || a.tests.filter != "parse" || a.tests.expanded[first] {
		t.Fatalf("restored %+v", saved)
	}
	waitTests(t, a, "rediscovery", func() bool { return len(a.tests.catalog.Modules) == 2 })
	a.setMode(ctx, "changes")
	a.setMode(ctx, "explorer")
	if a.view.Tests.Show {
		t.Fatal("tests view still shown")
	}
}

func TestExplorerDirtyBuffers(t *testing.T) {
	a, root := twoModules(t)
	ctx := context.Background()
	path := "b/parser/parser_test.go"
	a.openFileAt(0, path, true)
	a.toggleEdit()
	if a.edit == nil {
		t.Fatal("not editing")
	}
	if err := a.Page().Form().Focus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.onType(ctx, "// edited\n"); err != nil {
		t.Fatal(err)
	}
	if !a.isDirty(path) {
		t.Fatal("buffer not dirty")
	}
	onDisk := func() string {
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	sel := testexplorer.Selection{Dir: filepath.Join(root, "b")}
	for _, step := range []struct {
		action string
		saved  bool
		ran    bool
	}{{"confirm-cancel", false, false}, {"test-run-saved", false, true}, {"confirm-ok", true, true}} {
		a.runTestScope(testexplorer.ScopeModule, sel)
		a.refresh()
		if a.confirmKind != testDirtyKind || a.view.Confirm.OkLabel != "Save and Run" {
			t.Fatalf("confirm = %q %+v", a.confirmKind, a.view.Confirm)
		}
		clickAction(t, a, step.action)
		if saved := strings.Contains(onDisk(), "// edited"); saved != step.saved || (a.tests.run != nil) != step.ran {
			t.Fatalf("%s: saved %v ran %v", step.action, saved, a.tests.run != nil)
		}
		if step.ran {
			finishRun(t, a)
		}
	}
}

func TestExplorerRunOutcomes(t *testing.T) {
	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"go.mod":           "module example.com/o\n\ngo 1.22\n",
		"skip/a_test.go":   "package skip\nimport \"testing\"\nfunc TestSkip(t *testing.T) { t.Skip(\"later\") }\n",
		"broken/a_test.go": "package broken\nimport \"testing\"\nfunc TestBroken(t *testing.T) { missing() }\n",
		"panics/a_test.go": "package panics\nimport \"testing\"\nfunc TestPanic(t *testing.T) { panic(\"boom\") }\n",
		"empty/a_test.go":  "package empty\n",
		"slow/a_test.go":   "package slow\nimport (\"testing\"; \"time\")\nfunc TestSlow(t *testing.T) { t.Log(\"sleeping\"); time.Sleep(time.Minute) }\n",
	})
	a := openTestExplorer(t, root)
	run := func(dir string) {
		t.Helper()
		a.runTestScope(testexplorer.ScopeFolder, testexplorer.Selection{Dir: filepath.Join(root, dir)})
		if err := a.confirmTestRun(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"skip", "broken", "panics"} {
		run(dir)
		finishRun(t, a)
	}
	status := func(dir string) string { return rowFor(t, a, "|example.com/o/"+dir).Status }
	if status("skip") != "skipped" || status("broken") != "failed" || status("panics") != "failed" {
		t.Fatalf("skip %s broken %s panics %s", status("skip"), status("broken"), status("panics"))
	}
	clickAction(t, a, "tx:p|"+root+"|example.com/o/broken")
	detail := a.view.Tests.Detail
	if len(detail.Locations) == 0 || !strings.Contains(strings.Join(detail.Lines, "\n"), "undefined: missing") {
		t.Fatalf("build error detail = %+v", detail)
	}
	clickAction(t, a, "tx-loc:0")
	if a.activeDocPath() != "broken/a_test.go" {
		t.Fatalf("build error opened %q", a.activeDocPath())
	}

	// An empty package is not listed, and running its folder says so.
	for _, m := range a.tests.catalog.Modules {
		for _, p := range m.Packages {
			if strings.HasSuffix(p.ImportPath, "/empty") && len(p.Tests) != 0 {
				t.Fatalf("empty package = %+v", p)
			}
		}
	}

	run("slow")
	waitTests(t, a, "the slow test", func() bool {
		return a.tests.results[testKey{root, "example.com/o/slow", "TestSlow"}].Status == testexplorer.StatusRunning
	})
	started := a.tests.run
	clickAction(t, a, "test-stop")
	finishRun(t, a)
	<-started.Done()
	if got := status("slow"); got != "canceled" {
		t.Fatalf("slow = %s", got)
	}

	// Quitting waits for a live run.
	run("slow")
	live := a.tests.run
	a.closeTests()
	select {
	case <-live.Done():
	default:
		t.Fatal("run still alive after close")
	}
}

func TestExplorerFollowsWorkspaceChanges(t *testing.T) {
	a, root := twoModules(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := a.StartWatcher(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.StopWatcher()
	names := func() string {
		var out []string
		for _, m := range a.tests.catalog.Modules {
			for _, p := range m.Packages {
				for _, test := range p.Tests {
					out = append(out, filepath.Base(m.Dir)+"/"+filepath.Base(test.Pos.File)+":"+test.ID.Name)
				}
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	// A folder created outside the app arrives through the watcher.
	writeTestFiles(t, root, map[string]string{
		"c/go.mod":    "module example.com/c\n\ngo 1.22\n",
		"c/c_test.go": "package c\nimport \"testing\"\nfunc TestNew(t *testing.T) {}\n",
	})
	waitTests(t, a, "the new module", func() bool { return strings.Contains(names(), "c/c_test.go:TestNew") })

	// Rename and delete from the explorer.
	renamed, err := a.renameExplorerPath("a/parser/parser_test.go", "other_test.go")
	if err != nil {
		t.Fatal(err)
	}
	a.refreshExplorerAfterMutation(nil, nil, map[string]string{"a/parser/parser_test.go": renamed})
	waitTests(t, a, "the rename", func() bool { return strings.Contains(names(), "a/other_test.go:TestParse") })
	removed, err := a.deleteExplorerPaths([]string{renamed})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshExplorerAfterMutation(nil, removed, nil)
	waitTests(t, a, "the delete", func() bool { return !strings.Contains(names(), "a/other_test.go") })
}

func TestExplorerMultiRoot(t *testing.T) {
	_, one := twoModules(t)
	_, two := twoModules(t)
	manifest := filepath.Join(t.TempDir(), "w"+multiroot.Suffix)
	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: []multiroot.Folder{
		{ID: "one", Path: one, Name: "One"}, {ID: "two", Path: two, Name: "Two"},
	}}); err != nil {
		t.Fatal(err)
	}
	a := openTestExplorer(t, manifest)
	row := rowFor(t, a, "r|"+two)
	if row.Label != "Two" || row.Meta != "2" {
		t.Fatalf("root row = %+v", row)
	}
	clickAction(t, a, "tx:"+row.Key)
	a.runSelectedTest()
	targets := a.tests.pending.targets
	if len(targets) != 2 || targets[0].Root != two || targets[1].Root != two {
		t.Fatalf("root targets = %+v", targets)
	}
	if err := a.confirmTestRun(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	finishRun(t, a)
	clickAction(t, a, "tx:"+row.Key) // unfold again
	b := filepath.Join(two, "b")
	clickAction(t, a, "tx:p|"+b+"|example.com/b/parser")
	clickAction(t, a, "tx:t|"+b+"|example.com/b/parser|TestParse")
	clickAction(t, a, "tx:t|"+b+"|example.com/b/parser|TestParse/bad+input")
	clickAction(t, a, "tx-loc:0")
	if got := a.activeDocPath(); got != "two/b/parser/parser_test.go" {
		t.Fatalf("jumped to %q", got)
	}
}
