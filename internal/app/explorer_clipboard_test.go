package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/wsl"
	"github.com/chinmay-sawant/ownframe"
)

func wantExplorerRows(t *testing.T, app *App, id string, labels []string) []contextMenuRow {
	t.Helper()

	rows := app.ContextMenuFor(id)
	if len(rows) != len(labels) {
		t.Fatalf("%s rows = %+v, want %d rows", id, rows, len(labels))
	}

	for i, want := range labels {
		if rows[i].Label != want {
			t.Fatalf("%s row %d = %+v, want label %q", id, i, rows[i], want)
		}
	}

	return rows
}

func TestExplorerMenuFileRows(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	labels := []string{"New File", "New Folder", "-", "Cut", "Copy", "Copy Relative Path", "Copy Absolute Path", revealMenuLabel(), "Paste", "-", "Duplicate", "Rename", "Delete", "-", openInTerminalRowLabel}
	rows := wantExplorerRows(t, app, "tree-backend/probe.go", labels)

	wantIDs := []string{
		"code-view:new-file:backend",
		"code-view:new-folder:backend",
		"",
		"code-view:cut:backend/probe.go",
		"code-view:copy:backend/probe.go",
		"code-view:copy-path:backend/probe.go",
		"code-view:copy-abs:backend/probe.go",
		"code-view:reveal:backend/probe.go",
		"code-view:paste:backend/probe.go",
		"",
		"code-view:duplicate:backend/probe.go",
		"code-view:rename:backend/probe.go",
		"code-view:delete:backend/probe.go",
	}

	for i, want := range wantIDs {
		if rows[i].ID != want {
			t.Fatalf("row %d = %+v, want id %q", i, rows[i], want)
		}
	}

	for _, i := range []int{0, 1, 3, 4, 5, 6, 7, 10, 11, 12} {
		if !rows[i].Enabled {
			t.Fatalf("row %d = %+v, want enabled", i, rows[i])
		}
	}

	if rows[8].Enabled {
		t.Fatal("paste is enabled with nothing staged")
	}
}

func TestExplorerMenuDirRows(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	labels := []string{"New File", "New Folder", "-", "Cut", "Copy", "Copy Relative Path", "Copy Absolute Path", revealMenuLabel(), "Paste", "-", "Duplicate", "Rename", "Delete", "-", openInTerminalRowLabel}
	rows := wantExplorerRows(t, app, "tree-backend", append(labels, runTestsInFolderLabel))

	if rows[0].ID != "code-view:new-file:backend" || rows[1].ID != "code-view:new-folder:backend" {
		t.Fatalf("new rows = %q %q", rows[0].ID, rows[1].ID)
	}

	if rows[3].ID != "code-view:cut:backend" || rows[4].ID != "code-view:copy:backend" {
		t.Fatalf("cut/copy ids = %q %q", rows[3].ID, rows[4].ID)
	}

	if rows[5].ID != "code-view:copy-path:backend" || rows[6].ID != "code-view:copy-abs:backend" {
		t.Fatalf("path ids = %q %q", rows[5].ID, rows[6].ID)
	}

	if rows[7].ID != "code-view:reveal:backend" {
		t.Fatalf("reveal row = %+v", rows[7])
	}

	if rows[8].ID != "code-view:paste:backend" || rows[8].Enabled {
		t.Fatalf("paste row = %+v, want disabled", rows[8])
	}

	if rows[10].ID != "code-view:duplicate:backend" || rows[11].ID != "code-view:rename:backend" || rows[12].ID != "code-view:delete:backend" {
		t.Fatalf("op rows = %q %q %q", rows[10].ID, rows[11].ID, rows[12].ID)
	}
}

func TestExplorerMenuHints(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	rows := app.ContextMenuFor("tree-backend/probe.go")
	if len(rows) != 15 {
		t.Fatalf("rows = %d, want 15", len(rows))
	}

	if rows[3].Hint != shortcutHint("Ctrl+X") || rows[3].Hint == "" {
		t.Fatalf("cut hint = %q", rows[3].Hint)
	}

	if rows[4].Hint != shortcutHint("Ctrl+C") || rows[4].Hint == "" {
		t.Fatalf("copy hint = %q", rows[4].Hint)
	}

	if rows[5].Hint != "" || rows[6].Hint != "" {
		t.Fatalf("path rows carry hints: %+v", rows[5:7])
	}

	if rows[8].Hint != shortcutHint("Ctrl+V") || rows[8].Hint == "" {
		t.Fatalf("paste hint = %q", rows[8].Hint)
	}

	if rows[11].Hint != "F2" || rows[12].Hint != "Del" {
		t.Fatalf("op hints = %q %q", rows[11].Hint, rows[12].Hint)
	}

	// The hint survives the public bridge the page paints from.
	bridged := app.contextMenuForPage("tree-backend/probe.go")
	if len(bridged) != 15 || bridged[4].Hint != rows[4].Hint || bridged[8].Hint != rows[8].Hint {
		t.Fatalf("bridged hints = %+v", bridged)
	}
}

func TestExplorerMenuRejectsStaleAndControlIDs(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	for _, id := range []string{"tree-nope/missing.go", "tree-scroll", "tree-thumb", "tree-up", "tree-down", "tree-sticky"} {
		if rows := app.ContextMenuFor(id); len(rows) != 0 {
			t.Fatalf("%s rows = %+v, want none", id, rows)
		}
	}
}

func TestExplorerMenuRootPasteOnly(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	for _, id := range []string{"tree-pane", "sidebar", ""} {
		rows := app.ContextMenuFor(id)
		if len(rows) != 6 {
			t.Fatalf("%q rows = %+v, want new-file, new-folder, separator, paste", id, rows)
		}

		if rows[0].Label != "New File" || rows[0].ID != "code-view:new-file:" {
			t.Fatalf("%q new-file row = %+v", id, rows[0])
		}

		if rows[1].Label != "New Folder" || rows[1].ID != "code-view:new-folder:" {
			t.Fatalf("%q new-folder row = %+v", id, rows[1])
		}

		if rows[2].Label != "-" || rows[2].ID != "" || rows[2].Enabled {
			t.Fatalf("%q separator row = %+v", id, rows[2])
		}

		if rows[3].Label != "Paste" || rows[3].ID != "code-view:paste:" {
			t.Fatalf("%q rows = %+v, want paste last", id, rows)
		}

		if rows[3].Hint != shortcutHint("Ctrl+V") {
			t.Fatalf("%q paste hint = %q", id, rows[3].Hint)
		}

		if rows[3].Enabled {
			t.Fatalf("%q paste is enabled with nothing staged", id)
		}
	}

	app.stageTreeCopy([]string{"backend/probe.go"}, false)

	for _, id := range []string{"tree-pane", "sidebar", ""} {
		rows := app.ContextMenuFor(id)
		if len(rows) != 6 || !rows[3].Enabled {
			t.Fatalf("%q paste stays disabled after a copy: %+v", id, rows)
		}
	}
}

func TestExplorerCopyPathClipboard(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	if err := app.MenuAction(context.Background(), "code-view:copy-path:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	got, err := ownframe.Read()
	if err != nil || got != "backend/probe.go" {
		t.Fatalf("clipboard = %q (%v), want the slash-relative path", got, err)
	}
}

func TestExplorerCopyPathClipboardMultiSelect(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	app.explSel = map[string]bool{
		"backend/probe.go": true,
		"backend/store.go": true,
	}

	if err := app.MenuAction(context.Background(), "code-view:copy-path:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	got, err := ownframe.Read()
	if err != nil || got != "backend/probe.go\nbackend/store.go" {
		t.Fatalf("clipboard = %q (%v), want both selected paths", got, err)
	}
}

func TestExplorerCopyAbsPathClipboard(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	if err := app.MenuAction(context.Background(), "code-view:copy-abs:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	got, err := ownframe.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	if !filepath.IsAbs(got) {
		t.Fatalf("clipboard = %q, want an absolute path", got)
	}

	if !strings.HasSuffix(filepath.ToSlash(got), "backend/probe.go") {
		t.Fatalf("clipboard = %q, want it to end in backend/probe.go", got)
	}
}

func TestExplorerCopyAbsPathClipboardMultiSelect(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	app.explSel = map[string]bool{
		"backend/probe.go": true,
		"backend/store.go": true,
	}

	if err := app.MenuAction(context.Background(), "code-view:copy-abs:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	got, err := ownframe.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("clipboard = %q, want two absolute paths", got)
	}

	for i, want := range []string{"backend/probe.go", "backend/store.go"} {
		if !filepath.IsAbs(lines[i]) || !strings.HasSuffix(filepath.ToSlash(lines[i]), want) {
			t.Fatalf("line %d = %q, want an absolute path ending in %q", i, lines[i], want)
		}
	}
}

func TestExplorerCopyStagesSingleFile(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	if err := app.MenuAction(context.Background(), "code-view:copy:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	staged := stagedCopy()
	if staged == nil || len(staged.SrcPaths) != 1 || staged.SrcPath != "backend/probe.go" {
		t.Fatalf("staged = %+v, want backend/probe.go", staged)
	}

	if staged.IsCut {
		t.Fatal("copy staged a cut")
	}

	got, err := ownframe.Read()
	if err != nil || got != "backend/probe.go" {
		t.Fatalf("clipboard = %q (%v), want the staged path", got, err)
	}
}

func TestExplorerCutStagesMove(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)

	if err := app.MenuAction(context.Background(), "code-view:cut:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	staged := stagedCopy()
	if staged == nil || staged.SrcPath != "backend/probe.go" || !staged.IsCut {
		t.Fatalf("staged = %+v, want a cut of backend/probe.go", staged)
	}
}

func TestExplorerCopyStagesMultiSelect(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	app.explSel = map[string]bool{"backend/probe.go": true, "backend/store.go": true}

	if err := app.MenuAction(context.Background(), "code-view:copy:backend/probe.go"); err != nil {
		t.Fatalf("MenuAction: %v", err)
	}

	staged := stagedCopy()
	if staged == nil || len(staged.SrcPaths) != 2 {
		t.Fatalf("staged = %+v, want both selected files", staged)
	}

	got, err := ownframe.Read()
	if err != nil || !strings.Contains(got, "backend/probe.go") || !strings.Contains(got, "backend/store.go") {
		t.Fatalf("clipboard = %q (%v), want both paths", got, err)
	}
}

func TestExplorerRightClickReplacesOutsideSelection(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	app.explSel = map[string]bool{"backend/probe.go": true}
	app.explAnchor = "backend/probe.go"

	rows := app.ContextMenuFor("tree-backend/store.go")
	if len(rows) != 15 {
		t.Fatalf("rows = %d, want 15", len(rows))
	}

	if len(app.explSel) != 1 || !app.explSel["backend/store.go"] {
		t.Fatalf("selection = %+v, want only backend/store.go", app.explSel)
	}
}

func TestExplorerCutPasteMovesFile(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	dir := t.TempDir()
	writeFile(t, dir, "a.go", "package main\n")
	writeFile(t, dir, "sub/b.go", "package sub\n")

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	ctx := context.Background()

	if err := app.MenuAction(ctx, "code-view:cut:a.go"); err != nil {
		t.Fatalf("cut: %v", err)
	}

	if err := app.MenuAction(ctx, "code-view:paste:sub"); err != nil {
		t.Fatalf("paste: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "sub", "a.go")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil {
		t.Fatalf("pasted file: %v", err)
	}

	if string(got) != "package main\n" {
		t.Fatalf("pasted bytes = %q", got)
	}

	if _, err := os.Stat(filepath.Join(dir, "a.go")); !os.IsNotExist(err) {
		t.Fatalf("cut source still on disk: %v", err)
	}

	if stagedCopy() != nil {
		t.Fatal("cut staging survived the paste")
	}

	if len(app.explSel) != 0 {
		t.Fatalf("selection survived the move: %+v", app.explSel)
	}
}

func TestExplorerMultiPasteDiskCopies(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	dir := t.TempDir()
	writeFile(t, dir, "a.go", "package main\n")
	writeFile(t, dir, "b.go", "package b\n")

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	ctx := context.Background()
	app.explSel = map[string]bool{"a.go": true, "b.go": true}

	if err := app.MenuAction(ctx, "code-view:copy:a.go"); err != nil {
		t.Fatalf("copy: %v", err)
	}

	rels, err := app.PastePendingCopies("")
	if err != nil {
		t.Fatalf("paste: %v", err)
	}

	if len(rels) != 2 {
		t.Fatalf("pasted = %+v, want 2 files", rels)
	}

	for _, rel := range []string{"a (copy).go", "b (copy).go"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Fatalf("missing %s: %v", rel, err)
		}
	}
}

func TestExplorerDirCopyPaste(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	dir := t.TempDir()
	writeFile(t, dir, "pkg/x.go", "package pkg\n")

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	ctx := context.Background()

	if err := app.MenuAction(ctx, "code-view:copy:pkg"); err != nil {
		t.Fatalf("copy: %v", err)
	}

	rel, err := app.PastePendingCopy("")
	if err != nil {
		t.Fatalf("paste: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, rel, "x.go")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil || string(got) != "package pkg\n" {
		t.Fatalf("pasted dir file = %q (%v)", got, err)
	}
}

func TestExplorerSelectToggleAndRange(t *testing.T) {
	clearStagedCopy()
	defer clearStagedCopy()

	dir := t.TempDir()
	writeFile(t, dir, "a.go", "package main\n")
	writeFile(t, dir, "b.go", "package b\n")
	writeFile(t, dir, "c.go", "package c\n")

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx := context.Background()

	if err := app.clickTreeSelect(ctx, "a.go"); err != nil {
		t.Fatalf("toggle a: %v", err)
	}

	if err := app.clickTreeSelect(ctx, "c.go"); err != nil {
		t.Fatalf("toggle c: %v", err)
	}

	if len(app.explSel) != 2 || !app.explSel["a.go"] || !app.explSel["c.go"] {
		t.Fatalf("selection = %+v, want a.go and c.go", app.explSel)
	}

	app.clearExplorerSel()
	app.explAnchor = "a.go"

	app.shift = true
	if err := app.clickTreeSelect(ctx, "c.go"); err != nil {
		t.Fatalf("range: %v", err)
	}
	app.shift = false

	for _, want := range []string{"a.go", "b.go", "c.go"} {
		if !app.explSel[want] {
			t.Fatalf("selection = %+v, want the a..c range", app.explSel)
		}
	}
}

func TestExplorerPasteDiskCopy(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	dir := t.TempDir()
	writeFile(t, dir, "a.go", "package main\n")
	writeFile(t, dir, "sub/b.go", "package sub\n")

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	ctx := context.Background()

	if err := app.MenuAction(ctx, "code-view:copy:a.go"); err != nil {
		t.Fatalf("copy: %v", err)
	}

	if err := app.MenuAction(ctx, "code-view:paste:sub"); err != nil {
		t.Fatalf("paste: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "sub", "a.go")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil {
		t.Fatalf("pasted file: %v", err)
	}

	if string(got) != "package main\n" {
		t.Fatalf("pasted bytes = %q", got)
	}

	if app.ws.ByPath["sub/a.go"] == nil {
		t.Fatal("sub/a.go missing from the workspace")
	}

	if err := app.MenuAction(ctx, "code-view:paste:sub"); err != nil {
		t.Fatalf("second paste: %v", err)
	}

	dup, err := os.ReadFile(filepath.Join(dir, "sub", "a (copy).go")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil {
		t.Fatalf("duplicate paste: %v", err)
	}

	if string(dup) != "package main\n" {
		t.Fatalf("duplicate bytes = %q", dup)
	}

	if err := app.MenuAction(ctx, "code-view:paste:"); err != nil {
		t.Fatalf("root paste: %v", err)
	}

	root, err := os.ReadFile(filepath.Join(dir, "a (copy).go")) //nolint:gosec // path is a t.TempDir fixture
	if err != nil {
		t.Fatalf("root paste: %v", err)
	}

	if string(root) != "package main\n" {
		t.Fatalf("root bytes = %q", root)
	}
}

func TestExplorerPasteSampleGuard(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	before := len(app.ws.Files)

	if err := app.MenuAction(context.Background(), "code-view:copy:backend/probe.go"); err != nil {
		t.Fatalf("copy: %v", err)
	}

	if err := app.MenuAction(context.Background(), "code-view:paste:"); err != nil {
		t.Fatalf("paste: %v", err)
	}

	if toast := app.View().Toast; !toast.Show || toast.Kind != "error" {
		t.Fatalf("toast = %+v, want a visible error", toast)
	}

	if len(app.ws.Files) != before {
		t.Fatal("sample workspace changed after a guarded paste")
	}
}

func TestExplorerMenuPaintsInPage(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)
	clearStagedCopy()
	defer clearStagedCopy()

	app := newTestApp(t)
	ctx := context.Background()

	rows := app.contextMenuForPage("tree-backend/probe.go")
	if len(rows) != 15 {
		t.Fatalf("menu rows = %d, want 15", len(rows))
	}

	if !app.presentMenu(40, 50, rows) || !app.View().MenuOpen {
		t.Fatal("page menu did not open")
	}

	box, ok := boxByID(app.Page().Boxes(), "ctx-3")
	if !ok {
		t.Fatal("menu row was not painted")
	}

	if !strings.Contains(box.Action, "code-view:cut:backend/probe.go") {
		t.Fatalf("ctx-3 action = %q, want the cut id", box.Action)
	}

	if err := app.onClick(ctx, ownframe.Box{ID: box.ID, Action: box.Action}); err != nil {
		t.Fatalf("click: %v", err)
	}

	if app.menuOpen || app.View().MenuOpen {
		t.Fatal("menu stayed open after the row ran")
	}

	staged := stagedCopy()
	if staged == nil || !staged.IsCut || staged.SrcPath != "backend/probe.go" {
		t.Fatalf("staged = %+v, want a cut of backend/probe.go", staged)
	}
}

func TestWslMntToWindows(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"/mnt/c/Users/a/b.go", `C:\Users\a\b.go`, true},
		{"/mnt/d", `D:\`, true},
		{"/mnt/c/", `C:\`, true},
		{"/home/u/b.go", "", false},
		{"/mnt", "", false},
		{"/mnt/cd/x", "", false},
		{"/mnt/1/x", "", false},
		{"C:\\x", "", false},
		{"", "", false},
	} {
		got, ok := wsl.WSLMntToWindows(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("wsl.WSLMntToWindows(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
