package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const menuTestFile = `package auth

import (
	"testing"

	"example.com/m/store"
)

type Session struct{}

func TestLogin(t *testing.T) {
	store.Open()
}

// TestLogout closes the session.
func TestLogout(t *testing.T) {
	helper()
}

func helper() {}
`

func menuLabels(rows []contextMenuRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Label)
	}

	return out
}

func menuRowByLabel(t *testing.T, rows []contextMenuRow, label string) contextMenuRow {
	t.Helper()

	for _, r := range rows {
		if r.Label == label {
			return r
		}
	}

	t.Fatalf("no %q row in %q", label, menuLabels(rows))

	return contextMenuRow{}
}

// clickOn points the fake pointer at the first rune of substr and asks for
// the menu of the code body.
func clickOn(t *testing.T, a *App, substr string) []contextMenuRow {
	t.Helper()

	text := strings.Join(a.activeDoc().Lines, "\n")

	i := strings.Index(text, substr)
	if i < 0 {
		t.Fatalf("%q not in the document", substr)
	}

	line := strings.Count(text[:i], "\n")
	col := utf8.RuneCountInString(text[strings.LastIndex(text[:i], "\n")+1 : i])
	a.viewPointerHook = func() (int, int, bool) { return line, col, true }

	return a.ContextMenuFor("code-body")
}

func menuApp(t *testing.T) *App {
	t.Helper()

	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"go.mod":            "module example.com/m\n\ngo 1.22\n",
		"auth/auth_test.go": menuTestFile,
		"store/store.go":    "package store\n\nfunc Open() {}\n",
	})

	a := openTestExplorer(t, root)
	a.openFile("auth/auth_test.go")

	return a
}

func TestEditorMenuRunsTheClickedTest(t *testing.T) {
	a := menuApp(t)
	ctx := context.Background()

	placeCaretOn(t, a, "store.Open") // caret in TestLogin
	caret := a.editCaret

	rows := clickOn(t, a, "helper()\n}") // right-click in TestLogout
	run := menuRowByLabel(t, rows, "Run TestLogout")

	if slices.Contains(menuLabels(rows), "Run TestLogin") {
		t.Fatalf("menu offers the caret's test: %q", menuLabels(rows))
	}

	if a.editCaret != caret {
		t.Fatal("opening the menu moved the caret")
	}

	if err := a.runMenuItem(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	// A rediscovery in flight queues the run until it finishes.
	waitTests(t, a, "the confirmation", func() bool { return a.confirmOpen })

	// The run waits in the "Run tests?" confirmation.
	targets := a.tests.pending.targets
	if !a.confirmOpen || len(targets) != 1 || !strings.Contains(targets[0].Run, "TestLogout") ||
		strings.Contains(targets[0].Run, "TestLogin") {
		t.Fatalf("confirm = %v, targets = %+v, want TestLogout only", a.confirmOpen, targets)
	}
}

func TestEditorMenuAdaptsToTheClick(t *testing.T) {
	a := menuApp(t)

	for _, tc := range []struct {
		click     string
		want, not []string
	}{
		{"TestLogin(t", []string{"Run TestLogin", "Debug Test", "Run Test with Coverage", "Run Package Tests", "Go to Definition"}, []string{"Cut", "Format Document"}},
		// The doc comment belongs to the function below it.
		{"// TestLogout", []string{"Run TestLogout"}, []string{"Go to Definition"}},
		{"\"example.com/m/store\"", []string{"Go to Import"}, []string{"Run Package Tests", "Go to Definition"}},
		{"Session struct", []string{"Go to Definition", "Git ▸", "More ▸"}, []string{"Run Package Tests", "Go to Import"}},
		{"func helper", []string{"Command Palette…"}, []string{"Go to Definition", "Run Test with Coverage"}},
		{"\nfunc helper", []string{"Run Package Tests", "OpenCode ▸"}, []string{"Go to Definition", "Debug Test"}},
	} {
		got := menuLabels(clickOn(t, a, tc.click))
		for _, label := range tc.want {
			if !slices.Contains(got, label) {
				t.Errorf("%q: missing %q in %q", tc.click, label, got)
			}
		}

		for _, label := range tc.not {
			if slices.Contains(got, label) {
				t.Errorf("%q: unexpected %q in %q", tc.click, label, got)
			}
		}

		// 26 px rows must fit a 1048 px window.
		if len(got) > 24 {
			t.Errorf("%q: %d rows", tc.click, len(got))
		}
	}

	placeCaretOn(t, a, "helper()")
	a.editAnchor = a.editCaret + len("helper")

	got := menuLabels(clickOn(t, a, "helper()\n}"))
	for _, label := range []string{"Cut", "Copy", "Paste", "Search Workspace"} {
		if !slices.Contains(got, label) {
			t.Errorf("selection: missing %q in %q", label, got)
		}
	}

	if slices.Contains(got, "Run TestLogout") || slices.Contains(got, "Go to Definition") {
		t.Errorf("selection: symbol rows in %q", got)
	}

	a.viewPointerHook = func() (int, int, bool) { return 0, 0, false }
	if got := menuLabels(a.ContextMenuFor("code-body")); !slices.Contains(got, "Paste") {
		t.Errorf("below the last line: %q", got)
	}
}

func TestEditorMenuActsOnTheClickedSymbol(t *testing.T) {
	a := menuApp(t)
	ctx := context.Background()

	rows := clickOn(t, a, "helper()\n}") // not editing yet
	if a.editing {
		t.Fatal("opening the menu entered edit mode")
	}

	if err := a.runMenuItem(ctx, menuRowByLabel(t, rows, "Go to Definition").ID); err != nil {
		t.Fatal(err)
	}

	if line, _ := a.editCaretLineCol(); !strings.HasPrefix(lineTextAt(a.edit.Text(), line), "func helper") {
		t.Fatalf("caret line = %q, want func helper", lineTextAt(a.edit.Text(), line))
	}

	rows = clickOn(t, a, "\"example.com/m/store\"")
	if err := a.runMenuItem(ctx, menuRowByLabel(t, rows, "Go to Import").ID); err != nil {
		t.Fatal(err)
	}

	if got := a.activeDocPath(); got != "store/store.go" {
		t.Fatalf("Go to Package opened %q", got)
	}
}

func TestEditorMenuSubmenus(t *testing.T) {
	a := menuApp(t)
	ctx := context.Background()
	rows := clickOn(t, a, "helper()")

	if err := a.runMenuItem(ctx, menuRowByLabel(t, rows, "More ▸").ID); err != nil {
		t.Fatal(err)
	}

	var labels []string
	for _, r := range a.menuItems {
		labels = append(labels, r.Label)
	}

	for _, label := range []string{"Copy Relative Path", revealMenuLabel(), "Open in Integrated Terminal", "Search Workspace"} {
		if !a.menuOpen || !slices.Contains(labels, label) {
			t.Fatalf("More submenu = %q, want %q", labels, label)
		}
	}
}

func TestEditorMenuIgnoresUnclosedFunctions(t *testing.T) {
	lines := strings.Split("package a\n\nfunc TestA(t *testing.T) {\n\tif true {\n\nfunc TestB(t *testing.T) {\n\tx()\n}\n", "\n")
	target := editorMenu{line: 6, col: -1, hasPos: true}
	analyzeGoClick("a_test.go", lines, &target)

	if target.test == "TestA" {
		t.Fatal("a click in TestB resolved to the unclosed TestA")
	}
}

func TestEditorMenuAsksTheServerAtTheClick(t *testing.T) {
	app, fake, _ := featRig(t, map[string]string{"main.go": "package a\n\nfunc one() {}\n\nfunc two() { one() }\n"})
	placeCaretOn(t, app, "two")

	rows := clickOn(t, app, "one() }")
	if slices.Contains(menuLabels(rows), "Rename Symbol") != true {
		t.Fatalf("rows = %q", menuLabels(rows))
	}

	if err := app.runMenuItem(context.Background(), menuRowByLabel(t, rows, "Find All References").ID); err != nil {
		t.Fatal(err)
	}

	pump(t, app, "references", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()

		return len(fake.reqs["textDocument/references"]) > 0
	})

	fake.mu.Lock()
	defer fake.mu.Unlock()

	if got := string(fake.reqs["textDocument/references"][0]); !strings.Contains(got, `"line":4`) {
		t.Fatalf("references params = %s, want the clicked line 4", got)
	}
}

func TestContextMenuSplitEditor(t *testing.T) {
	a := newTestApp(t)
	a.openFile("backend/probe.go")

	row := menuRowByLabel(t, a.ContextMenuFor("tab-1"), "Split Editor")
	if err := a.MenuAction(context.Background(), row.ID); err != nil {
		t.Fatal(err)
	}

	if !a.split || a.groupDoc(1) == nil || a.groupDoc(1).Path != "backend/probe.go" {
		t.Fatalf("split = %v, tabs2 = %q", a.split, a.tabs2)
	}
}
