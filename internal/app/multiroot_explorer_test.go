package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

func openMultiRoot(t *testing.T) (*App, string, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a, manifest, base
}

// expandRootDirs loads folders through the background loader, as clicks would.
func expandRootDirs(t *testing.T, a *App, paths ...string) {
	t.Helper()
	for _, path := range paths {
		a.folders[path] = true
		a.requestDirLoad(path)
		waitFor(t, a, path, func() bool {
			node := findTreeNode(a.ws.Tree, path)
			return node != nil && node.Loaded && !node.Loading
		})
	}
}

func waitFor(t *testing.T, a *App, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		a.receiveDirLoads(context.Background())
		time.Sleep(5 * time.Millisecond)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestMultiRootExplorerLabels(t *testing.T) {
	a, _, _ := openMultiRoot(t)
	expandRootDirs(t, a, "ownframe/pkg")
	for len(a.tabs) > 0 {
		a.closeTab(0)
	}
	a.openFile("own-code/go.mod")
	if name := a.tabRowsFor(0)[0].Name; name != "go.mod" {
		t.Fatalf("a lone tab is qualified: %q", name)
	}
	a.openFile("ownframe/go.mod")
	a.openFile("blinkless/go.mod")
	a.openFile("ownframe/pkg/x_test.go")

	var names []string
	for _, row := range a.tabRowsFor(0) {
		names = append(names, row.Name)
	}
	want := "go.mod — own-code,go.mod — ownframe,go.mod — blinkless,x_test.go"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("tabs = %s", got)
	}

	// A renamed folder changes what is read, never the path that keys state.
	node := a.ws.Tree[1]
	folders := []multiroot.Folder{}
	for _, r := range a.ws.Roots() {
		name := r.Name
		if r.ID == "ownframe" {
			name = "Frame"
		}
		folders = append(folders, multiroot.Folder{ID: r.ID, Name: name, Path: r.Dir})
	}
	a.ws.multi.reg = multiroot.NewRegistry(folders)
	node.Name = "Frame"

	crumbs := a.breadcrumbSegments("ownframe/pkg/x_test.go")
	if crumbs[0].Name != "Frame" || crumbs[0].Path != "ownframe" || crumbs[2].Path != "ownframe/pkg/x_test.go" {
		t.Fatalf("crumbs = %+v", crumbs)
	}
	rows, _, _, _ := a.treeRows()
	labels := map[string]treeRow{}
	for _, row := range rows {
		labels[row.Path] = row
	}
	if row := labels["ownframe/pkg/x_test.go"]; row.Label != "Frame/pkg/x_test.go" {
		t.Fatalf("tree label = %+v", row)
	}
	if !labels["ownframe"].Root || labels["ownframe/pkg"].Root {
		t.Fatal("root rows are not marked")
	}
	for _, row := range a.recentRows() {
		if row.Path == "ownframe/pkg/x_test.go" && row.Dir != "Frame/pkg" {
			t.Fatalf("recent = %+v", row)
		}
	}

	a.showPalette(paletteModeFiles)
	a.paletteQuery = "frame/pkg"
	view := a.paletteView()
	if len(view.Rows) == 0 || view.Rows[0].Path != "ownframe/pkg/x_test.go" || view.Rows[0].Dir != "Frame/pkg" {
		t.Fatalf("quick open = %+v", view.Rows)
	}
	a.paletteOpen = false

	a.filter = "go.mod"
	filtered, _, _, _ := a.treeRows()
	a.filter = ""
	if len(filtered) < 3 || !strings.Contains(filtered[1].Name, " — ") {
		t.Fatalf("filter rows = %+v", filtered)
	}

	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.refresh()
	if v := a.buildView(); v.CmdTitle != "Frame/pkg/x_test.go" || v.ActiveTitle != "Frame/pkg/x_test.go" {
		t.Fatalf("title = %q %q", v.CmdTitle, v.ActiveTitle)
	}
}

func TestMultiRootIdentityTabsAndHistory(t *testing.T) {
	a, _, base := openMultiRoot(t)
	// Through the parent, by disk path and by its own root: one buffer.
	for len(a.tabs) > 0 {
		a.closeTab(0)
	}
	a.docs = map[string]*fileDoc{}
	a.openFile("own-code/nested/go.mod")
	a.openFilePreview("nested/go.mod")
	a.openFile(filepath.Join(base, "own-code", "nested", "go.mod"))
	if got := strings.Join(a.tabs, ","); got != "nested/go.mod" || len(a.docs) != 1 {
		t.Fatalf("tabs = %s, docs = %d", got, len(a.docs))
	}
	if row, ok := a.absolutePaletteRow(filepath.Join(base, "blinkless", "go.mod")); !ok || row.Path != "blinkless/go.mod" {
		t.Fatalf("absolute row = %+v %v", row, ok)
	}

	a.openFile("own-code/go.mod")
	a.openFile("ownframe/go.mod")
	if !a.goNavBack() || a.activeDocPath() != "own-code/go.mod" {
		t.Fatalf("back = %q", a.activeDocPath())
	}
	if !a.goNavForward() || a.activeDocPath() != "ownframe/go.mod" {
		t.Fatalf("forward = %q", a.activeDocPath())
	}
	n := len(a.tabs)
	a.closeTab(a.active)
	a.reopenClosedTab()
	if len(a.tabs) != n || a.activeDocPath() != "ownframe/go.mod" || a.docs["ownframe/go.mod"].Lines[0] != "module ownframe" {
		t.Fatalf("reopen = %v %q", a.tabs, a.activeDocPath())
	}
	if a.activeRoot() != "ownframe" {
		t.Fatalf("active root = %q", a.activeRoot())
	}
}

func TestMultiRootExplorerOps(t *testing.T) {
	a, _, base := openMultiRoot(t)
	expandRootDirs(t, a, "own-code/nested", "ownframe/pkg")
	a.openFile("ownframe/go.mod")

	// A rootless command lands in the active root.
	rel, err := a.createExplorerFile("", "new.txt")
	if err != nil || rel != "ownframe/new.txt" || !exists(filepath.Join(base, "ownframe", "new.txt")) {
		t.Fatalf("create = %q %v", rel, err)
	}
	a.refreshExplorerAfterMutation([]string{rel}, nil, nil)
	dir, err := a.createExplorerDir("blinkless", "d")
	if err != nil || !exists(filepath.Join(base, "blinkless", "d")) {
		t.Fatalf("mkdir = %q %v", dir, err)
	}
	next, err := a.renameExplorerPath("ownframe/new.txt", "renamed.txt")
	if err != nil || next != "ownframe/renamed.txt" || !exists(filepath.Join(base, "ownframe", "renamed.txt")) {
		t.Fatalf("rename = %q %v", next, err)
	}
	a.refreshExplorerAfterMutation([]string{next}, nil, map[string]string{rel: next})
	if findTreeNode(a.ws.Tree, rel) != nil || findTreeNode(a.ws.Tree, next) == nil {
		t.Fatal("tree did not follow the rename")
	}
	copied, err := a.duplicateExplorerPath("blinkless/go.mod")
	if err != nil || copied != "blinkless/go (copy).mod" {
		t.Fatalf("duplicate = %q %v", copied, err)
	}
	deleted, err := a.deleteExplorerPaths([]string{next})
	if err != nil || len(deleted) != 1 || exists(filepath.Join(base, "ownframe", "renamed.txt")) {
		t.Fatalf("delete = %v %v", deleted, err)
	}

	// Roots, and folders holding a root, survive every destructive route.
	for _, path := range []string{"ownframe", "own-code/nested"} {
		if _, err := a.renameExplorerPath(path, "x"); err == nil {
			t.Errorf("renamed %s", path)
		}
		if _, err := a.deleteExplorerPaths([]string{path}); err == nil {
			t.Errorf("deleted %s", path)
		}
		if err := a.ws.removePath(path); err == nil {
			t.Errorf("removePath %s", path)
		}
		a.openExplorerDeleteConfirm([]string{path})
		if a.confirmOpen {
			t.Errorf("delete dialog opened for %s", path)
		}
		stageCopies([]string{path}, true)
		if _, err := a.PastePendingCopy("blinkless"); err == nil {
			t.Errorf("moved %s", path)
		}
		ClearPendingCopy()
	}
	if _, err := a.duplicateExplorerPath("ownframe"); err == nil {
		t.Error("duplicated a root")
	}
	if err := a.ws.renamePath("ownframe/go.mod", "blinkless/other.mod"); err == nil {
		t.Error("rename crossed roots")
	}
	for _, repo := range []string{"own-code/go.mod", "own-code/nested/go.mod", "ownframe/go.mod", "blinkless/go.mod"} {
		if !exists(filepath.Join(base, filepath.FromSlash(repo))) {
			t.Fatalf("%s is gone", repo)
		}
	}

	rows, ok := a.explorerMenuRowsForTest("tree-ownframe")
	if !ok || slices.ContainsFunc(rows, func(r string) bool {
		return r == "Cut" || r == "Rename" || r == "Delete" || r == "Duplicate"
	}) || !slices.Contains(rows, "New File") {
		t.Fatalf("root menu = %v", rows)
	}
	if a.treeDropAllowed("") {
		t.Fatal("dropped onto the folder list")
	}
	if got := a.ResolvePasteDir(""); got != "ownframe" {
		t.Fatalf("paste dir = %q", got)
	}
	a.copyTreeAbsPath("ownframe/go.mod")
	if got := a.explorerAbsPath("ownframe/go.mod"); got != filepath.Join(base, "ownframe", "go.mod") {
		t.Fatalf("abs = %q", got)
	}
}

func TestMultiRootCrossRootMove(t *testing.T) {
	a, _, base := openMultiRoot(t)
	expandRootDirs(t, a, "ownframe/pkg", "blinkless/pkg")
	disk := func(rel string) string { return filepath.Join(base, filepath.FromSlash(rel)) }
	defer ClearPendingCopy()

	// Success: the file moves and its unsaved buffer moves with it.
	a.openFile("ownframe/pkg/x_test.go")
	doc := a.docs["ownframe/pkg/x_test.go"]
	doc.Lines = []string{"package unsaved"}
	a.setDirty("ownframe/pkg/x_test.go", true)
	stageCopies([]string{"ownframe/pkg/x_test.go"}, true)
	rel, err := a.PastePendingCopy("blinkless")
	if err != nil || rel != "blinkless/x_test.go" {
		t.Fatalf("move = %q %v", rel, err)
	}
	if exists(disk("ownframe/pkg/x_test.go")) || readText(t, disk("blinkless/x_test.go")) != "package ownframe\n" {
		t.Fatal("the file did not move")
	}
	if a.docs[rel] != doc || !a.isDirty(rel) || a.isDirty("ownframe/pkg/x_test.go") || !slices.Contains(a.tabs, rel) || slices.Contains(a.tabs, "ownframe/pkg/x_test.go") {
		t.Fatalf("buffer did not follow: tabs=%v dirty=%v", a.tabs, a.dirty)
	}

	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("permission failures need a non-root Unix user")
	}
	lock := func(rel string, mode fs.FileMode) {
		if err := os.Chmod(disk(rel), mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(disk(rel), 0o700) })
	}

	// The destination refuses the write: the source stays.
	lock("own-code", 0o500)
	stageCopies([]string{"blinkless/go.mod"}, true)
	if _, err := a.PastePendingCopy("own-code"); err == nil {
		t.Fatal("moved into a read-only folder")
	}
	stageCopies([]string{"blinkless/pkg"}, true)
	if _, err := a.PastePendingCopy("own-code"); err == nil || !exists(disk("blinkless/pkg/x_test.go")) {
		t.Fatalf("folder move into a read-only folder: %v", err)
	}
	if !exists(disk("blinkless/go.mod")) {
		t.Fatal("source deleted after a failed copy")
	}
	lock("own-code", 0o700)

	// A folder copy that fails halfway leaves no partial copy and no loss.
	if err := os.WriteFile(disk("blinkless/pkg/zz.txt"), []byte("secret"), 0o000); err != nil {
		t.Fatal(err)
	}
	stageCopies([]string{"blinkless/pkg"}, true)
	if _, err := a.PastePendingCopy("ownframe/pkg"); err == nil {
		t.Fatal("copied an unreadable file")
	}
	if exists(disk("ownframe/pkg/pkg")) || !exists(disk("blinkless/pkg/x_test.go")) {
		t.Fatal("partial copy kept or source lost")
	}

	// The source cannot be removed: both copies exist and the user is told.
	lock("ownframe", 0o500)
	stageCopies([]string{"ownframe/go.mod"}, true)
	rels, err := a.PastePendingCopies("blinkless")
	if err == nil || len(rels) != 1 || !strings.Contains(err.Error(), "not removed") {
		t.Fatalf("removal failure = %v %v", rels, err)
	}
	if !exists(disk("ownframe/go.mod")) || !exists(disk(rels[0])) {
		t.Fatal("a copy is missing")
	}
}

func TestMultiRootCopyTreeThroughRemoteWalker(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(filepath.Join(from, "a"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "a", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(to, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := copyRemoteTree(from, to, 0); err != nil || readText(t, filepath.Join(to, "a", "f")) != "x" {
		t.Fatalf("copy = %v", err)
	}
	if err := os.Symlink("f", filepath.Join(from, "a", "link")); err == nil {
		if err := copyRemoteTree(from, to, 0); err == nil {
			t.Fatal("a link was silently skipped")
		}
	}
	if err := copyTree(from, filepath.Join(from, "a", "inside")); err == nil {
		t.Fatal("copied a folder into itself")
	}
}

func TestMultiRootUnavailableRetry(t *testing.T) {
	a, _, base := openMultiRoot(t)
	ctx := context.Background()
	a.openFile("blinkless/go.mod")
	if err := a.StartWatcher(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.StopWatcher()
	before := len(a.watch.WatchList())

	// The missing folder is closed, marked and does not block the others.
	if a.folders["gone"] || a.ws.Tree[4].LoadErr == "" {
		t.Fatalf("gone = %+v", a.ws.Tree[4])
	}
	a.onToggleDir("gone")
	waitFor(t, a, "failed retry", func() bool { return !a.ws.Tree[4].Loading })
	if a.ws.Roots()[4].Err == "" {
		t.Fatal("a failed retry cleared the mark")
	}

	if err := os.MkdirAll(filepath.Join(base, "gone"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "gone", "go.mod"), []byte("module gone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		a.onToggleDir("gone/…retry")
		waitFor(t, a, "retry", func() bool { return a.ws.ByPath["gone/go.mod"] != nil })
	}
	a.openFile("gone/go.mod")
	a.openFile("gone/go.mod")
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %v", a.tabs)
	}
	waitFor(t, a, "watch", func() bool { return len(a.watch.WatchList()) == before+1 })
	for _, meta := range a.ws.Files {
		if meta != a.ws.ByPath[meta.Path] {
			t.Fatalf("two records for %s", meta.Path)
		}
	}

	// A rescan while a folder is away keeps its tabs.
	if err := os.RemoveAll(filepath.Join(base, "gone")); err != nil {
		t.Fatal(err)
	}
	next, delta, err := rescanDiskWorkspace(a.ws.Root, a.ws, a.scanLimit)
	if err != nil {
		t.Fatal(err)
	}
	a.installRescan(next, delta)
	if got := strings.Join(a.tabs, ","); got != "blinkless/go.mod,gone/go.mod" {
		t.Fatalf("tabs after rescan = %s", got)
	}
}

func TestMultiRootQuickOpenDisk(t *testing.T) {
	a, _, base := openMultiRoot(t)
	old := diskFileSearcher
	defer func() { diskFileSearcher = old }()
	diskFileSearcher = func(_ context.Context, root string) ([]string, error) {
		if strings.HasSuffix(root, "blinkless") {
			return nil, os.ErrPermission
		}
		var out []string
		err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				out = append(out, p)
			}
			return err
		})
		return out, err
	}

	paths, skipped, err := a.searchDisk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(skipped, ",") != "blinkless,gone" {
		t.Fatalf("skipped = %v", skipped)
	}
	if !slices.Contains(paths, "nested/go.mod") || slices.Contains(paths, "own-code/nested/go.mod") {
		t.Fatalf("nested root = %v", paths)
	}
	// One answer per root before any root's second.
	if rootOf(paths[0]) == rootOf(paths[1]) || rootOf(paths[1]) == rootOf(paths[2]) {
		t.Fatalf("unfair order: %v", paths)
	}

	a.showPalette(paletteModeFiles)
	a.paletteQuery = "x_test"
	view := a.paletteView()
	if len(view.Rows) != 2 || view.Note != "Not searched: blinkless, gone" {
		t.Fatalf("rows = %+v note = %q (%s)", view.Rows, view.Note, base)
	}
}

func TestMultiRootEditorConfig(t *testing.T) {
	a, _, base := openMultiRoot(t)
	write := func(rel, text string) {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(rel)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Above every root: must not leak into any of them.
	write(".editorconfig", "[*]\nindent_size = 8\n")
	write("own-code/.editorconfig", "[*]\nindent_size = 2\n")
	write("ownframe/.editorconfig", "[pkg/*]\nindent_size = 8\n")

	for path, want := range map[string]int{
		"own-code/go.mod": 2, "ownframe/pkg/x_test.go": 8, "ownframe/go.mod": 0,
		"blinkless/go.mod": 0, "nested/go.mod": 0,
	} {
		if got := a.editorConfigFor(path).size; got != want {
			t.Errorf("%s: size = %d, want %d", path, got, want)
		}
	}
}

// TestMultiRootReloadCycles measures 5.17: startup time and watcher counts
// around ten removals and re-adds of one folder.
func TestMultiRootReloadCycles(t *testing.T) {
	a, manifest, _ := openMultiRoot(t)
	ctx := context.Background()
	full, err := multiroot.Load(manifest)
	if err != nil {
		t.Fatal(err)
	}
	less := full
	less.Folders = slices.Delete(slices.Clone(full.Folders), 2, 3)

	startup := func() time.Duration {
		start := time.Now()
		b, err := New(manifest)
		if err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		b.Close()
		return took
	}
	// The Add Folder and Remove Folder commands both end in applyFolders.
	load := func(m multiroot.Manifest, removed multiroot.RootID) {
		if err := a.applyFolders(ctx, a.ws.Root, m.Folders, removed); err != nil {
			t.Fatal(err)
		}
	}
	before := startup()
	load(full, "")
	watches, routines := len(a.watch.WatchList()), runtime.NumGoroutine()
	for range 10 {
		load(less, "blinkless")
		load(full, "")
	}
	after := startup()
	defer a.StopWatcher()

	got := len(a.watch.WatchList())
	t.Logf("startup before=%s after=%s; watches before=%d after=%d; goroutines before=%d after=%d",
		before, after, watches, got, routines, runtime.NumGoroutine())
	if got != watches {
		t.Errorf("watches grew from %d to %d", watches, got)
	}
	waitFor(t, a, "goroutines settle", func() bool { return runtime.NumGoroutine() <= routines+3 })
}

func TestMultiRootScreenshot(t *testing.T) {
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") != "1" {
		t.Skip("set OWNFRAME_CODE_VIEW_SCREENSHOT=1 to capture screenshots")
	}
	a, _, _ := openMultiRoot(t)
	ctx := context.Background()
	a.Page().SetSize(1440, 900)
	// Three repositories and the missing folder.
	expandRootDirs(t, a, "own-code/pkg", "ownframe/pkg", "blinkless/pkg")
	for _, path := range []string{"own-code/go.mod", "ownframe/go.mod", "blinkless/go.mod", "ownframe/pkg/x_test.go"} {
		a.openFile(path)
	}
	shot := func(name string) {
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		writeShot(t, a, name)
	}
	shot("multiroot-explorer")
	a.onToggleDir("gone")
	waitFor(t, a, "retry", func() bool { return !a.ws.Tree[4].Loading })
	a.treeOffset = 100
	shot("multiroot-unavailable")
	a.showPalette(paletteModeFiles)
	a.paletteQuery = "go.mod"
	shot("multiroot-quickopen")
}

// explorerMenuRowsForTest lists the context-menu labels of one tree row.
func (a *App) explorerMenuRowsForTest(id string) ([]string, bool) {
	rows, ok := a.contextMenuForExplorer(id)
	var labels []string
	for _, row := range rows {
		labels = append(labels, row.Label)
	}
	return labels, ok
}
