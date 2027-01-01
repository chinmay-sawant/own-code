package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/lsp"
	"github.com/chinmay-sawant/ownframe"
)

func gutterRow(t *testing.T, a *App, id, label string) contextMenuRow {
	t.Helper()
	rows := a.ContextMenuFor(id)
	for _, r := range rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("%s rows %+v have no %q", id, rows, label)
	return contextMenuRow{}
}

func hasGutterRow(a *App, id, label string) bool {
	return slices.ContainsFunc(a.ContextMenuFor(id), func(r contextMenuRow) bool { return r.Label == label })
}

func notesApp(t *testing.T) (string, *App) {
	t.Helper()
	dir := twoHunkRepo(t)
	app := newTwoHunkApp(t, dir)
	t.Cleanup(app.Close)
	app.mode, app.diffSource, app.diffPath = "explorer", "working", ""
	app.openFile("notes.txt")
	app.refresh()
	return dir, app
}

func TestGutterLineOf(t *testing.T) {
	for id, want := range map[string][2]int{
		"ln-4-0": {0, 5}, "bp-5": {0, 5}, "bp2-5": {1, 5}, "bp-3-5": {2, 5},
		"gln2-4-0": {1, 5}, "gutter-5": {0, 5}, "fold-4": {0, 5}, "gfix-4": {0, 5},
	} {
		g, l, ok := gutterLineOf(id)
		if !ok || g != want[0] || l != want[1] {
			t.Errorf("%s = %d %d %v, want %v", id, g, l, ok, want)
		}
	}
	for _, id := range []string{"code-body", "tree-a.go", "ln-x-0", "tab-0", "commit-1234"} {
		if _, _, ok := gutterLineOf(id); ok {
			t.Errorf("%s parsed as a gutter id", id)
		}
	}
}

func TestGutterMenuCopyBreakpointAndStageLine(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	dir, app := notesApp(t)
	ctx := context.Background()

	if hasGutterRow(app, "ln-0-0", "Stage Line") {
		t.Fatal("an unchanged line offers Stage Line")
	}
	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-1-0", "Copy Line").ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := ownframe.Read(); got != "TWO" {
		t.Fatalf("clipboard = %q", got)
	}
	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-1-0", "Toggle Breakpoint").ID); err != nil {
		t.Fatal(err)
	}
	if got := app.breakpointLinesForFile("notes.txt"); !slices.Equal(got, []int{2}) {
		t.Fatalf("breakpoints = %v", got)
	}

	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-1-0", "Stage Line").ID); err != nil {
		t.Fatal(err)
	}
	staged := stagedDiff(t, dir)
	if !strings.Contains(staged, "+TWO") || strings.Contains(staged, "ELEVEN") {
		t.Fatalf("staged:\n%s", staged)
	}
	if app.diffPath != "" {
		t.Fatalf("diff view moved to %q", app.diffPath)
	}
}

func TestGutterRevertAsksThenRevertsOneBlock(t *testing.T) {
	dir, app := notesApp(t)
	ctx := context.Background()

	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-10-0", "Revert Change").ID); err != nil {
		t.Fatal(err)
	}
	if !app.confirmOpen || app.confirmKind != confirmRevertHunk {
		t.Fatalf("no confirm: open=%v kind=%q", app.confirmOpen, app.confirmKind)
	}
	if got := readNotes(t, dir); !strings.Contains(got, "ELEVEN") {
		t.Fatal("reverted before the confirm")
	}
	if err := app.runRevertConfirmed(ctx); err != nil {
		t.Fatal(err)
	}
	got := readNotes(t, dir)
	if !strings.Contains(got, "eleven") || !strings.Contains(got, "TWO") {
		t.Fatalf("file:\n%s", got)
	}
}

func TestHeadLine(t *testing.T) {
	_, app := notesApp(t)
	file := findFile(app.changes.Files, "notes.txt")
	for line, want := range map[int]int{1: 1, 2: 2, 5: 5, 11: 11, 12: 12} {
		if got, ok := headLine(file, line); !ok || got != want {
			t.Errorf("headLine(%d) = %d %v, want %d", line, got, ok, want)
		}
	}
	added := &changedFile{Hunks: []hunk{{NewStart: 1, NewCount: 2, Lines: []diffLine{
		{Kind: '+', NewNo: 1}, {Kind: ' ', OldNo: 1, NewNo: 2}}}}}
	if _, ok := headLine(added, 1); ok {
		t.Error("an added line has a HEAD number")
	}
	if got, _ := headLine(added, 7); got != 6 {
		t.Errorf("line after an addition = %d, want 6", got)
	}
}

func TestLineHistoryListsCommitsThatChangedTheLine(t *testing.T) {
	dir, app := notesApp(t)
	ctx := context.Background()
	runGit(t, dir, "commit", "-q", "-am", "shout")

	entries, err := loadLineHistory(ctx, dir, "notes.txt", 2)
	if err != nil || len(entries) != 2 || entries[0].Subject != "shout" || entries[1].Subject != "base" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if one, _ := loadLineHistory(ctx, dir, "notes.txt", 1); len(one) != 1 {
		t.Fatalf("untouched line entries = %+v", one)
	}

	app.ReloadChanges(ctx, false)
	app.openFile("notes.txt")
	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-1-0", "Line History…").ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !app.popup.open && time.Now().Before(deadline) {
		app.pollLineHistory(ctx)
		time.Sleep(20 * time.Millisecond)
	}
	if !app.popup.open || len(app.popup.spec.Items) != 2 {
		t.Fatalf("popup = %+v", app.popup.spec.Items)
	}
	writeShot(t, app, "gutter-line-history")
}

func TestTestFuncName(t *testing.T) {
	for line, want := range map[string]string{
		"func TestA(t *testing.T) {":      "TestA",
		"func Test(t *testing.T) {":       "Test",
		"func Test_b(t *testing.T) {":     "Test_b",
		"func BenchmarkC(b *testing.B) {": "BenchmarkC",
		"func FuzzD(f *testing.F) {":      "FuzzD",
		"func ExampleE() {":               "ExampleE",
		"func Testimony() {":              "",
		"func TestMain(m *testing.M) {":   "",
		"func (s *S) TestF() {":           "",
	} {
		if got := testFuncName("a_test.go", line); got != want {
			t.Errorf("%q = %q, want %q", line, got, want)
		}
	}
	if testFuncName("a.go", "func TestA(t *testing.T) {") != "" {
		t.Error("a non-test file has a test")
	}
}

func gutterTestProject(t *testing.T) (*App, *fakeDAPAdapter) {
	t.Helper()
	app, fake := newDAPTestApp(t)
	writeFile(t, app.ws.Root, "go.mod", "module example.com/m\n\ngo 1.22\n")
	writeFile(t, app.ws.Root, "main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestRun(t *testing.T) {\n\trun()\n}\n")
	app.ReloadChanges(context.Background(), false)
	reopened, err := New(app.ws.Root)
	if err != nil {
		t.Fatal(err)
	}
	reopened.ensureDebug().debugAdapterDial = fake.dial
	t.Cleanup(func() { _ = reopened.debugStop(context.Background()); reopened.Close() })
	reopened.openFile("main_test.go")
	reopened.refresh()
	if err := reopened.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	return reopened, fake
}

func TestGutterTestButtonDebugsOneTest(t *testing.T) {
	app, fake := gutterTestProject(t)
	ctx := context.Background()

	if app.view.Rows[4].Act != gutterActTest || app.view.Rows[5].Act != "" {
		t.Fatalf("acts = %q %q", app.view.Rows[4].Act, app.view.Rows[5].Act)
	}
	box := mustBox(t, app, "grun-4")
	writeShot(t, app, "gutter-test-button")
	if err := app.onClick(ctx, box); err != nil {
		t.Fatal(err)
	}
	if !app.menuOpen || len(app.menuItems) != 2 {
		t.Fatalf("menu = %+v", app.menuItems)
	}
	writeShot(t, app, "gutter-test-menu")

	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-4-0", "Debug Test").ID); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	args, _ := fake.launch["args"].([]any)
	if fake.launch["mode"] != "test" || len(args) != 2 || args[1] != "^TestRun$" {
		t.Fatalf("launch = %v", fake.launch)
	}
}

func TestGutterTestButtonAsksToRunOneTest(t *testing.T) {
	app, _ := gutterTestProject(t)
	ctx := context.Background()

	if err := app.MenuAction(ctx, gutterRow(t, app, "ln-4-0", "Run Test").ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for !app.confirmOpen && time.Now().Before(deadline) {
		app.pollTests(ctx)
		time.Sleep(20 * time.Millisecond)
	}
	plan := app.tests.pending
	if !app.confirmOpen || len(plan.targets) != 1 || !strings.Contains(plan.targets[0].Run, "TestRun") {
		t.Fatalf("confirm=%v plan=%+v", app.confirmOpen, plan)
	}
}

func TestGutterQuickFixBulb(t *testing.T) {
	_, app := notesApp(t)
	ctx := context.Background()
	m := app.lspManager()
	m.diags = map[string][]lspDiag{"notes.txt": {{Line: 3, From: 1, To: 3, Severity: lsp.SeverityError, Message: "broken"}}}
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	mustBox(t, app, "gfix-3")
	writeShot(t, app, "gutter-quick-fix")
	gutterRow(t, app, "ln-3-0", "Quick Fix…")
	if err := app.onClick(ctx, mustBox(t, app, "gfix-3")); err != nil {
		t.Fatal(err)
	}
	line, col := app.editCaretLineCol()
	if !app.editing || line != 3 || col != 1 {
		t.Fatalf("editing=%v caret=%d:%d", app.editing, line, col)
	}
}

func TestExplorerToolRows(t *testing.T) {
	app, _ := gutterTestProject(t)
	ctx := context.Background()

	if !hasGutterRow(app, "tree-main_test.go", runTestsInFileLabel) || hasGutterRow(app, "tree-main.go", runTestsInFileLabel) {
		t.Fatal("Run Tests in File belongs to test files only")
	}
	if dir, ok := app.terminalDirFor("main.go"); !ok || dir != app.ws.Root {
		t.Fatalf("terminal dir = %q %v, want the root", dir, ok)
	}
	row := gutterRow(t, app, "tree-main_test.go", runTestsInFileLabel)
	if err := app.MenuAction(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for !app.confirmOpen && time.Now().Before(deadline) {
		app.pollTests(ctx)
		time.Sleep(20 * time.Millisecond)
	}
	if !app.confirmOpen {
		t.Fatal("no run confirm")
	}
}

func readNotes(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "notes.txt")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
