package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

// lifecycleDirs makes three folders with the same file names, each a go module.
func lifecycleDirs(t *testing.T) (base string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	t.Setenv("OWN_CODE_DISABLE_LOCAL_HISTORY", "")
	t.Setenv("OWN_CODE_DISABLE_RECOVERY", "")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"own-code", "ownframe", "blinkless"} {
		if err := os.MkdirAll(filepath.Join(base, repo), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, repo, "go.mod"), []byte("module "+repo+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func lifecycleApp(t *testing.T, root string) *App {
	t.Helper()
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	a.EnableSession()
	t.Cleanup(a.Close)
	return a
}

// paletteDo runs "Workspace: <verb>" and answers it like a user would.
func paletteDo(t *testing.T, a *App, verb, answer string) {
	t.Helper()
	ctx := context.Background()
	if err := a.runPaletteCommand(ctx, workspacePrefix+verb); err != nil {
		t.Fatal(err)
	}
	a.paletteQuery = answer
	rows := a.paletteRows()
	if len(rows) == 0 {
		t.Fatalf("%s %q: no choices", verb, answer)
	}
	if err := a.runPaletteCommand(ctx, rows[0].Cmd); err != nil {
		t.Fatal(err)
	}
}

func projectFiles(t *testing.T, base string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(base, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestMultiRootAddReorderSaveAsKeepsTabs(t *testing.T) {
	base := lifecycleDirs(t)
	before := projectFiles(t, base)
	a := lifecycleApp(t, filepath.Join(base, "own-code"))

	undoSafetyOpen(t, a, "go.mod")
	undoSafetyPaste(t, a, "// draft\n")

	paletteDo(t, a, "add", filepath.Join(base, "ownframe"))
	if !a.ws.composite() {
		t.Fatal("not a workspace", a.toast)
	}
	first := a.ws.Roots()[0].ID
	one := string(first) + "/go.mod"
	if !slices.Contains(a.tabs, one) || !a.isDirty(one) {
		t.Fatalf("tabs %v dirty %v", a.tabs, a.dirty)
	}
	if text, _ := a.unsavedText(one); !strings.Contains(text, "// draft") {
		t.Fatalf("draft lost: %q", text)
	}
	undoSafetyOpen(t, a, one)
	if got := undoSafetyUndo(t, a); strings.Contains(got, "// draft") {
		t.Fatalf("undo did not follow the file: %q", got)
	}
	undoSafetyRedo(t, a)

	a.openFileIn(0, "ownframe/go.mod")
	tabs := slices.Clone(a.tabs)
	manifest := a.ws.Root
	paletteDo(t, a, "add", "../../../../nope")
	paletteDo(t, a, "add", filepath.Join(base, "ownframe"))
	if len(a.ws.Roots()) != 2 {
		t.Fatal("missing or duplicate folder was added")
	}
	paletteDo(t, a, "add", filepath.Join(base, "blinkless"))
	if !slices.Equal(a.tabs, tabs) || !a.isDirty(one) || a.ws.Root != manifest {
		t.Fatalf("add changed tabs %v want %v", a.tabs, tabs)
	}
	paletteDo(t, a, "up", "blinkless")
	if got := a.ws.Roots()[1].ID; got != "blinkless" || !slices.Equal(a.tabs, tabs) || !a.isDirty(one) {
		t.Fatalf("reorder: second root %s tabs %v", got, a.tabs)
	}
	if a.ws.history == nil || a.ws.undo == nil {
		t.Fatal("private stores are off", a.toast)
	}

	saved := filepath.Join(t.TempDir(), "mine"+multiroot.Suffix)
	paletteDo(t, a, "saveas", saved)
	if a.ws.Root != saved || !slices.Equal(a.tabs, tabs) || !a.isDirty(one) {
		t.Fatalf("save as: %s %v %v", a.ws.Root, a.tabs, a.toast)
	}
	if a.recentRoots[0] != saved {
		t.Fatal("recent", a.recentRoots)
	}
	if got := projectFiles(t, base); !slices.Equal(got, before) {
		t.Fatalf("something was written into the folders: %v", got)
	}
	if !a.savePath(one) || !strings.Contains(readText(t, filepath.Join(base, "own-code", "go.mod")), "// draft") {
		t.Fatal("save", a.toast)
	}

	// Restart: the saved layout comes back.
	a.persistSession()
	a.Close()
	b := lifecycleApp(t, saved)
	if !slices.Equal(b.tabs, tabs) {
		t.Fatalf("restart tabs %v want %v", b.tabs, tabs)
	}
}

func TestMultiRootRemoveGuard(t *testing.T) {
	base := lifecycleDirs(t)
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	var m multiroot.Manifest
	for _, n := range []string{"own-code", "ownframe", "blinkless"} {
		m.Folders = append(m.Folders, multiroot.Folder{ID: multiroot.RootID(n), Name: n, Path: filepath.Join(base, n)})
	}
	if err := multiroot.Save(manifest, m); err != nil {
		t.Fatal(err)
	}
	a := lifecycleApp(t, manifest)
	ctx := context.Background()
	a.openFileIn(0, "own-code/go.mod")
	undoSafetyOpen(t, a, "ownframe/go.mod")
	undoSafetyPaste(t, a, "// keep\n")
	disk := filepath.Join(base, "ownframe", "go.mod")
	manifestText := readText(t, manifest)
	attached := func() {
		t.Helper()
		if len(a.ws.Roots()) != 3 || !a.isDirty("ownframe/go.mod") || readText(t, manifest) != manifestText {
			t.Fatal("root was detached", a.toast)
		}
	}

	paletteDo(t, a, "remove", "ownframe")
	if !a.confirmOpen || a.confirmKind != unsavedCloseOne {
		t.Fatal("no Save/Discard/Cancel dialog")
	}
	if err := a.cancelConfirm(ctx); err != nil {
		t.Fatal(err)
	}
	attached()

	// A save that fails keeps the folder.
	if err := os.Rename(filepath.Join(base, "ownframe"), filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	paletteDo(t, a, "remove", "ownframe")
	if err := a.confirmUnsavedSave(ctx); err != nil {
		t.Fatal(err)
	}
	attached()
	a.closeConfirm()
	if _, err := os.Stat(filepath.Join(base, "ownframe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("save recreated the missing folder")
	}
	if err := os.Rename(filepath.Join(base, "moved"), filepath.Join(base, "ownframe")); err != nil {
		t.Fatal(err)
	}

	paletteDo(t, a, "remove", "ownframe")
	if err := a.confirmUnsavedSave(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.ws.Roots()) != 2 || !strings.Contains(readText(t, disk), "// keep") {
		t.Fatal("save then remove", a.toast)
	}
	if !slices.Contains(a.tabs, "own-code/go.mod") || slices.Contains(a.tabs, "ownframe/go.mod") || len(a.dirty) != 0 || a.docs["ownframe/go.mod"] != nil {
		t.Fatalf("leftovers: tabs %v dirty %v", a.tabs, a.dirty)
	}
	if a.watch == nil {
		t.Fatal("watcher not restarted")
	}

	// Reconnect: adding it back opens the saved file under the same ID.
	paletteDo(t, a, "add", filepath.Join(base, "ownframe"))
	undoSafetyOpen(t, a, "ownframe/go.mod")
	if text := docRawEditText(a.docs["ownframe/go.mod"]); !strings.Contains(text, "// keep") || a.isDirty("ownframe/go.mod") {
		t.Fatalf("reconnect: %q %v", text, a.toast)
	}
	if err := a.removeFolder(ctx, "ownframe"); err != nil {
		t.Fatal(err)
	}

	// Discard path.
	undoSafetyOpen(t, a, "blinkless/go.mod")
	undoSafetyPaste(t, a, "// gone\n")
	paletteDo(t, a, "remove", "blinkless")
	if err := a.confirmUnsavedDontSave(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.ws.Roots()) != 1 || strings.Contains(readText(t, filepath.Join(base, "blinkless", "go.mod")), "gone") {
		t.Fatal("discard then remove", a.toast)
	}
	if err := a.removeFolder(ctx, "own-code"); err == nil {
		t.Fatal("removed the last folder")
	}
	// The removed folder's draft was discarded with it.
	if b := lifecycleApp(t, filepath.Join(base, "blinkless")); len(b.dirty) != 0 {
		t.Fatal("discarded draft came back", b.dirty)
	}
}

func TestMultiRootPrivateStoresFollowFolder(t *testing.T) {
	base := lifecycleDirs(t)
	repo := filepath.Join(base, "ownframe")

	a := lifecycleApp(t, repo)
	undoSafetyOpen(t, a, "go.mod")
	undoSafetyPaste(t, a, "// saved\n")
	a.saveEdit()
	undoSafetyPaste(t, a, "// unsaved\n")
	a.Close()

	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	err := multiroot.Save(manifest, multiroot.Manifest{Folders: []multiroot.Folder{
		{ID: "a", Name: "A", Path: filepath.Join(base, "own-code")},
		{ID: "b", Name: "B", Path: repo},
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := lifecycleApp(t, manifest)
	if !w.isDirty("b/go.mod") || w.isDirty("a/go.mod") {
		t.Fatalf("draft not restored: %v %v", w.dirty, w.toast)
	}
	rows, _, err := w.ws.history.lifetime("b/go.mod", 1<<62)
	if err != nil || len(rows) < 2 || rows[0].Path != "b/go.mod" {
		t.Fatalf("history %v %v", rows, err)
	}
	if data, err := w.ws.history.readRevision(rows[0]); err != nil || !strings.Contains(string(data), "// saved") {
		t.Fatal("revision", string(data), err)
	}
	undoSafetyOpen(t, w, "b/go.mod")
	if got := undoSafetyUndo(t, w); strings.Contains(got, "// unsaved") || !strings.Contains(got, "// saved") {
		t.Fatalf("undo from the single-folder session: %q", got)
	}

	// And back: an edit made in the workspace is there when opened alone.
	undoSafetyOpen(t, w, "a/go.mod")
	undoSafetyPaste(t, w, "// from workspace\n")
	w.Close()
	single := lifecycleApp(t, filepath.Join(base, "own-code"))
	if text, _ := single.unsavedText("go.mod"); !single.isDirty("go.mod") || !strings.Contains(text, "// from workspace") {
		t.Fatal("draft not restored alone", single.toast)
	}
}

func TestMultiRootMissingAndNewerPreserved(t *testing.T) {
	base := lifecycleDirs(t)
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	err := multiroot.Save(manifest, multiroot.Manifest{Folders: []multiroot.Folder{
		{ID: "a", Name: "A", Path: filepath.Join(base, "own-code")},
		{ID: "b", Name: "B", Path: filepath.Join(base, "ownframe")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := lifecycleApp(t, manifest)
	a.openFileIn(0, "a/go.mod")
	a.openFileIn(0, "b/go.mod")
	a.persistSession()
	a.Close()

	// One folder goes away, then returns: its tab survives both restarts.
	if err := os.Rename(filepath.Join(base, "ownframe"), filepath.Join(base, "away")); err != nil {
		t.Fatal(err)
	}
	b := lifecycleApp(t, manifest)
	if slices.Contains(b.tabs, "b/go.mod") || !slices.Contains(b.tabs, "a/go.mod") {
		t.Fatal("tabs", b.tabs)
	}
	b.persistSession()
	b.Close()
	if err := os.Rename(filepath.Join(base, "away"), filepath.Join(base, "ownframe")); err != nil {
		t.Fatal(err)
	}
	c := lifecycleApp(t, manifest)
	if !slices.Contains(c.tabs, "b/go.mod") {
		t.Fatal("tab of the returned folder was forgotten", c.tabs)
	}
	c.Close()

	// A newer session file is left byte for byte.
	session, err := defaultSessionPath(manifest)
	if err != nil {
		t.Fatal(err)
	}
	newer, _ := json.Marshal(map[string]any{"version": sessionVersion + 1, "root": manifest, "extra": true})
	if err := os.WriteFile(session, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	d := lifecycleApp(t, filepath.Join(base, "blinkless"))
	paletteDo(t, d, "open", manifest)
	d.openFileIn(0, "a/go.mod")
	d.persistSession()
	d.Close()
	if readText(t, session) != string(newer) {
		t.Fatal("newer session was replaced")
	}

	// A newer manifest is refused, preserved and skipped at launch.
	future := filepath.Join(base, "future"+multiroot.Suffix)
	text := `{"version": 99, "folders": "later"}`
	if err := os.WriteFile(future, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	e := lifecycleApp(t, filepath.Join(base, "blinkless"))
	paletteDo(t, e, "open", future)
	if e.ws.composite() {
		t.Fatal("opened a newer workspace")
	}
	paletteDo(t, e, "saveas", future)
	if readText(t, future) != text {
		t.Fatal("newer workspace was replaced")
	}
	saveRecentProjects([]string{future, manifest})
	if got := ResolveStartupRoot(false, "fallback"); got != manifest {
		t.Fatal("startup root", got)
	}

	// Reopen Recent goes back to the workspace.
	e.recentRoots = loadRecentProjects()
	paletteDo(t, e, "recent", "all")
	if e.ws.Root != manifest {
		t.Fatal("recent", e.ws.Root, e.toast)
	}
}

func TestMultiRootLocalHistoryDeletedAcrossRoots(t *testing.T) {
	base := lifecycleDirs(t)
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	err := multiroot.Save(manifest, multiroot.Manifest{Folders: []multiroot.Folder{
		{ID: "a", Name: "A", Path: filepath.Join(base, "own-code")},
		{ID: "b", Name: "B", Path: filepath.Join(base, "ownframe")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := lifecycleApp(t, manifest)
	for _, p := range []string{"a/go.mod", "b/go.mod"} {
		if err := a.ws.removePath(p); err != nil {
			t.Fatal(err)
		}
	}
	// Both stores number their revisions alike; each row must open its own file.
	for i := range 2 {
		historyAction(t, a, "deleted")
		if len(a.revisions.versions) != 2 {
			t.Fatal(a.toast, a.revisions.versions)
		}
		row := a.paletteRows()[i]
		want := a.revisions.versions[i].Path
		historyAction(t, a, strings.TrimPrefix(row.Cmd, historyPrefix))
		if a.revisions.path != want {
			t.Fatalf("row %d opened %q want %q", i, a.revisions.path, want)
		}
	}
}
