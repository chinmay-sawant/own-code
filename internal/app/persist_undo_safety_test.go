package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/merge"
)

const undoSafetyBase = "package main\n"

func undoSafetyRoot(t *testing.T) string {
	t.Helper()
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	return recoveryRoot(t)
}

// undoSafetyOpen enters edit mode on path, whether or not the session already did.
func undoSafetyOpen(t *testing.T, a *App, path string) {
	t.Helper()
	a.openFileIn(0, path)
	if a.edit == nil || a.edit.Path != path {
		a.toggleEdit()
	}
	if a.edit == nil || a.edit.Path != path {
		t.Fatal("could not start editing", path, a.toast)
	}
}

// undoSafetyPaste appends one separate undo step at the end of the buffer.
func undoSafetyPaste(t *testing.T, a *App, text string) {
	t.Helper()
	end := len([]rune(a.edit.Text()))
	a.setSingleCursor(end, end)
	if err := a.onPaste(context.Background(), text); err != nil {
		t.Fatal(err)
	}
}

func undoSafetyUndo(t *testing.T, a *App) string {
	t.Helper()
	if err := a.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a.edit.Text()
}

func undoSafetyRedo(t *testing.T, a *App) string {
	t.Helper()
	if err := a.onRedo(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a.edit.Text()
}

// undoSafetyFiles returns every non-empty file of the persistent undo store.
func undoSafetyFiles(t *testing.T, store string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(store, func(p string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err == nil && len(data) > 0 {
			out[p] = data
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// undoSafetyStored is the positive control: without it, "no history after X"
// would pass when nothing is ever persisted.
func undoSafetyStored(t *testing.T, a *App) {
	t.Helper()
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	if len(undoSafetyFiles(t, a.sessionPath+".undo")) == 0 {
		t.Fatal("control: nothing was persisted to the undo store")
	}
}

// undoSafetyHistory edits path twice, saves and leaves edit mode.
func undoSafetyHistory(t *testing.T, a *App, path string) {
	t.Helper()
	undoSafetyOpen(t, a, path)
	undoSafetyPaste(t, a, "// one\n")
	undoSafetyPaste(t, a, "// two\n")
	if len(a.editUndo) != 2 {
		t.Fatal("want two undo steps", len(a.editUndo))
	}
	a.saveEdit()
	if a.isDirty(path) {
		t.Fatal("save failed", a.toast)
	}
	undoSafetyStored(t, a)
}

// undoSafetyNoHistory asserts that path restarts with an empty stack and that
// trying both commands changes neither the buffer nor the disk.
func undoSafetyNoHistory(t *testing.T, a *App, dir, path string) {
	t.Helper()
	disk := diskText(t, dir, path)
	undoSafetyOpen(t, a, path)
	text, dirty := a.edit.Text(), a.isDirty(path)
	if len(a.editUndo) != 0 || len(a.editRedo) != 0 {
		t.Errorf("%s: stale history exposed: undo %d redo %d", path, len(a.editUndo), len(a.editRedo))
	}
	undoSafetyUndo(t, a)
	undoSafetyRedo(t, a)
	if a.edit.Text() != text || a.isDirty(path) != dirty || diskText(t, dir, path) != disk {
		t.Errorf("%s: history changed state: %q -> %q", path, text, a.edit.Text())
	}
}

func TestPersistentUndoSafetyCheckpoints(t *testing.T) {
	ctx := context.Background()
	for _, stage := range []string{"save", "tabclose", "switch", "close", "flush"} {
		t.Run(stage, func(t *testing.T) {
			dir := undoSafetyRoot(t)
			a := recoveryApp(t, dir)
			undoSafetyOpen(t, a, "a.go")
			undoSafetyPaste(t, a, "// one\n")
			a.saveEdit()
			saved := a.edit.Text()
			redo := stage == "tabclose" || stage == "switch"
			if redo {
				// Change the stack after the save, ending clean, so only this
				// trigger can persist the redo step.
				undoSafetyPaste(t, a, "// two\n")
				undoSafetyUndo(t, a)
				if a.isDirty("a.go") {
					t.Fatal("setup: want clean buffer")
				}
			}
			switch stage {
			case "tabclose":
				i := slices.Index(a.groupTabs(0), "a.go")
				a.closeTab(i)
				if i < 0 || a.pathOpenInTabs("a.go") {
					t.Fatal("tab did not close")
				}
			case "switch":
				if err := a.switchProject(ctx, t.TempDir()); err != nil || a.ws.Root == dir {
					t.Fatal("switch", err, a.toast)
				}
			case "close":
				a.Close()
			case "flush":
				if !a.flushDrafts() {
					t.Fatal(a.toast)
				}
			}
			b := recoveryApp(t, dir)
			undoSafetyOpen(t, b, "a.go")
			if b.edit.Text() != saved || b.isDirty("a.go") {
				t.Fatalf("restart state %q dirty %v", b.edit.Text(), b.isDirty("a.go"))
			}
			if redo {
				if got := undoSafetyRedo(t, b); got != saved+"// two\n" {
					t.Fatalf("redo lost: %q", got)
				}
				undoSafetyUndo(t, b)
			}
			if got := undoSafetyUndo(t, b); got != undoSafetyBase || !b.isDirty("a.go") {
				t.Fatalf("undo lost: %q", got)
			}
			if got := undoSafetyRedo(t, b); got != saved || b.isDirty("a.go") {
				t.Fatalf("redo to saved state: %q", got)
			}
			if diskText(t, dir, "a.go") != saved {
				t.Fatal("disk changed")
			}
		})
	}
}

func TestPersistentUndoSafetyKillHelper(t *testing.T) {
	dir := os.Getenv("OWN_CODE_UNDO_KILL_HELPER")
	if dir == "" {
		return
	}
	ctx := context.Background()
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "a.go")
	a.setSingleCursor(0, 0)
	for _, key := range []string{"a", "b", "c"} {
		if err := a.onType(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	fmt.Println("snapshots-ready")
	time.Sleep(time.Minute)
	t.Fatal("helper survived")
}

func TestPersistentUndoSafetyCrashDuringTypingRun(t *testing.T) {
	dir := undoSafetyRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPersistentUndoSafetyKillHelper$")
	cmd.Env = append(os.Environ(), "OWN_CODE_UNDO_KILL_HELPER="+dir)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := false
	for scan := bufio.NewScanner(out); scan.Scan(); {
		if scan.Text() == "snapshots-ready" {
			ready = true
			break
		}
		t.Log(scan.Text())
	}
	if ready {
		if err = cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
	}
	_ = cmd.Wait()
	if !ready {
		t.Fatal("child failed")
	}
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "a.go")
	if a.edit.Text() != "abc"+undoSafetyBase {
		t.Fatalf("draft %q", a.edit.Text())
	}
	if got := undoSafetyUndo(t, a); got != undoSafetyBase || a.editCaret != 0 {
		t.Fatalf("typing run not restored as one step: %q caret %d", got, a.editCaret)
	}
	if got := undoSafetyRedo(t, a); got != "abc"+undoSafetyBase || a.editCaret != 3 {
		t.Fatalf("redo: %q caret %d", got, a.editCaret)
	}
	if diskText(t, dir, "a.go") != undoSafetyBase {
		t.Fatal("disk changed")
	}
}

func TestPersistentUndoSafetyCheckpointKeepsLiveGrouping(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "a.go")
	a.setSingleCursor(0, 0)
	ctx := context.Background()
	for _, key := range []string{"a", "b", "c", "d"} {
		if err := a.onType(ctx, key); err != nil {
			t.Fatal(err)
		}
		if !a.flushDrafts() {
			t.Fatal(a.toast)
		}
	}
	undoSafetyStored(t, a)
	if got := undoSafetyUndo(t, a); got != undoSafetyBase {
		t.Fatalf("checkpoint split the live typing run: %q", got)
	}
}

func TestPersistentUndoSafetyOutsideChanges(t *testing.T) {
	const other = "package unrelated\n\nfunc x() {}\n"
	for _, mode := range []string{"closed-app", "reload"} {
		t.Run(mode, func(t *testing.T) {
			dir := undoSafetyRoot(t)
			a := recoveryApp(t, dir)
			undoSafetyHistory(t, a, "a.go")
			old := diskText(t, dir, "a.go")
			if mode == "reload" {
				a.finishEdit()
				writeFile(t, dir, "a.go", other)
				a.reloadActive(context.Background())
				a.Close()
				// The old bytes returning must not revive an invalidated stack.
				writeFile(t, dir, "a.go", old)
			} else {
				a.Close()
				writeFile(t, dir, "a.go", other)
			}
			undoSafetyNoHistory(t, recoveryApp(t, dir), dir, "a.go")
		})
	}
}

// Either policy is allowed for a line-ending-only change (3.05). Whatever is
// kept must be the right text and must not touch the new bytes.
func TestPersistentUndoSafetyLineEndingOnly(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	a.Close()
	crlf := strings.ReplaceAll(diskText(t, dir, "a.go"), "\n", "\r\n")
	writeFile(t, dir, "a.go", crlf)
	b := recoveryApp(t, dir)
	undoSafetyOpen(t, b, "a.go")
	before := b.edit.Text()
	if b.isDirty("a.go") {
		t.Fatal("opened dirty")
	}
	got := undoSafetyUndo(t, b)
	if diskText(t, dir, "a.go") != crlf {
		t.Fatal("disk changed")
	}
	if got == before {
		t.Log("policy: line-ending-only change invalidates the stack")
		return
	}
	t.Log("policy: line-ending-only change keeps the stack")
	if got != undoSafetyBase+"// one\n" {
		t.Fatalf("wrong undo text %q", got)
	}
	b.saveEdit()
	// Format-on-save may reshape Go text, so compare with the saved buffer.
	if want := strings.ReplaceAll(b.edit.Text(), "\n", "\r\n"); diskText(t, dir, "a.go") != want {
		t.Fatalf("lost CRLF: %q", diskText(t, dir, "a.go"))
	}
}

func TestPersistentUndoSafetyReplace(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	old := diskText(t, dir, "a.go")
	a.finishEdit()
	a.searchQuery, a.searchReplace = "package", "module"
	if err := a.applyWorkspaceReplace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if diskText(t, dir, "a.go") == old {
		t.Fatal("setup: replace did nothing", a.toast)
	}
	a.Close()
	writeFile(t, dir, "a.go", old)
	undoSafetyNoHistory(t, recoveryApp(t, dir), dir, "a.go")
}

func TestPersistentUndoSafetyRename(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	text := diskText(t, dir, "a.go")
	a.finishEdit()
	next, err := a.renameExplorerPath("a.go", "next.go")
	if err != nil {
		t.Fatal(err)
	}
	a.refreshExplorerAfterMutation([]string{next}, []string{"a.go"}, map[string]string{"a.go": next})
	a.Close()
	writeFile(t, dir, "a.go", text) // a new file reusing the old name
	b := recoveryApp(t, dir)
	undoSafetyNoHistory(t, b, dir, "a.go")
	// Rebased or dropped: the renamed file may only step through its own states.
	undoSafetyOpen(t, b, "next.go")
	if got := undoSafetyUndo(t, b); got != text && got != undoSafetyBase+"// one\n" {
		t.Fatalf("renamed file got foreign text %q", got)
	}
}

func TestPersistentUndoSafetyDelete(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	text := diskText(t, dir, "a.go")
	if err := a.deleteExplorerConfirmed(context.Background(), []string{"a.go"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.go")); !os.IsNotExist(err) {
		t.Fatal("setup: delete failed", a.toast)
	}
	a.Close()
	writeFile(t, dir, "a.go", text)
	undoSafetyNoHistory(t, recoveryApp(t, dir), dir, "a.go")
}

func TestPersistentUndoSafetyDiscard(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "a.go")
	undoSafetyPaste(t, a, "// one\n")
	text := a.edit.Text()
	undoSafetyStored(t, a)
	a.discardDirty("a.go")
	a.Close()
	// Even if the discarded text shows up on disk, its stack stays discarded.
	writeFile(t, dir, "a.go", text)
	undoSafetyNoHistory(t, recoveryApp(t, dir), dir, "a.go")
}

func TestPersistentUndoSafetyMerge(t *testing.T) {
	dir := textConflictRepo(t)
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	t.Setenv("OWN_CODE_DISABLE_RECOVERY", "")
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(key, home)
	}
	ctx := context.Background()
	a := recoveryApp(t, dir)
	a.ReloadChanges(ctx, false)
	undoSafetyOpen(t, a, mergeTestPath)
	undoSafetyPaste(t, a, "tail\n")
	a.saveEdit()
	old := diskText(t, dir, mergeTestPath)
	undoSafetyStored(t, a)
	a.openMergeConflict(ctx, mergeTestPath)
	if !a.mergeOpen {
		t.Fatal("setup: merge editor", a.toast)
	}
	for len(a.mergeConflicts) > 0 {
		a.mergeAccept(merge.Ours, 0)
	}
	if !a.saveMergeEditor(ctx) {
		t.Fatal("setup: merge save", a.toast)
	}
	a.Close()
	writeFile(t, dir, mergeTestPath, old)
	undoSafetyNoHistory(t, recoveryApp(t, dir), dir, mergeTestPath)
}

func TestPersistentUndoSafetyDisable(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	a.Close()

	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "1")
	b := recoveryApp(t, dir)
	undoSafetyNoHistory(t, b, dir, "a.go")
	before := undoSafetyFiles(t, b.sessionPath+".undo")
	undoSafetyOpen(t, b, "b.go")
	undoSafetyPaste(t, b, "// secret-disabled\n")
	b.saveEdit()
	b.finishEdit()
	b.Close()
	after := undoSafetyFiles(t, b.sessionPath+".undo")
	for name, data := range after {
		if !bytes.Equal(before[name], data) {
			t.Error("disabled app wrote to the undo store", name)
		}
	}
}

func TestPersistentUndoSafetyClearKeepsDrafts(t *testing.T) {
	ctx := context.Background()
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "a.go")
	undoSafetyPaste(t, a, "// draft\n")
	draft := a.edit.Text()
	undoSafetyStored(t, a)

	id := ""
	for _, row := range paletteExtraCatalog() {
		name := strings.ToLower(row.Name)
		if strings.Contains(name, "undo") && (strings.Contains(name, "clear") || strings.Contains(name, "purge")) {
			id = row.Cmd
		}
	}
	if id == "" {
		t.Fatal("no palette command clears persistent undo")
	}
	if err := a.runPaletteCommand(ctx, id); err != nil {
		t.Fatal(err)
	}
	if a.confirmOpen {
		if err := a.onKeyDown(ctx, "enter"); err != nil || a.confirmOpen {
			t.Fatal("could not confirm clear", err)
		}
	}
	if files := undoSafetyFiles(t, a.sessionPath+".undo"); len(files) != 0 {
		t.Error("history left after clear", len(files))
	}
	if !a.isDirty("a.go") || a.docText("a.go") != draft {
		t.Fatal("clear touched the unsaved buffer")
	}
	// Restart without Close: only the draft lock is released.
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if !b.recovered("a.go") || docRawEditText(b.docs["a.go"]) != draft {
		t.Fatal("clear erased the draft")
	}
	undoSafetyOpen(t, b, "a.go")
	if len(b.editUndo) != 0 || len(b.editRedo) != 0 {
		t.Fatal("cleared history came back")
	}
	if diskText(t, dir, "a.go") != undoSafetyBase {
		t.Fatal("disk changed")
	}
}

func TestPersistentUndoSafetyExcluded(t *testing.T) {
	const marker = "SECRET-MARKER-9137"
	for _, tc := range []struct{ name, path, body string }{
		{"dotenv", ".env", "KEY=1\n"},
		{"minified", "app.min.js", "var a=1\n"},
		{"generated", "gen.go", "// Code generated by x. DO NOT EDIT.\npackage main\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := undoSafetyRoot(t)
			writeFile(t, dir, tc.path, tc.body)
			a := recoveryApp(t, dir)
			undoSafetyOpen(t, a, tc.path)
			undoSafetyPaste(t, a, marker+"\n")
			if !a.flushDrafts() {
				t.Fatal(a.toast)
			}
			a.saveEdit()
			undoSafetyUndo(t, a)
			undoSafetyRedo(t, a)
			a.saveEdit()
			a.finishEdit()
			a.Close()
			if files := undoSafetyFiles(t, a.sessionPath+".undo"); len(files) != 0 {
				t.Error("excluded file left data in the undo store", len(files))
			}
			undoSafetyNoHistory(t, recoveryApp(t, dir), dir, tc.path)
		})
	}
}

// undoSafetyNoop asserts a damaged store neither changes the document nor disk.
func undoSafetyNoop(t *testing.T, dir string, paths ...string) {
	t.Helper()
	disk := map[string]string{}
	for _, path := range paths {
		disk[path] = diskText(t, dir, path)
	}
	a := recoveryApp(t, dir)
	for _, path := range paths {
		undoSafetyNoHistory(t, a, dir, path)
		if a.edit.Text() != disk[path] || a.isDirty(path) {
			t.Errorf("%s: damaged store altered the document", path)
		}
	}
	a.Close()
	for _, path := range paths {
		if diskText(t, dir, path) != disk[path] {
			t.Errorf("%s: damaged store altered the disk", path)
		}
	}
}

func TestPersistentUndoSafetyCorrupted(t *testing.T) {
	for name, damage := range map[string]func([]byte) []byte{
		"truncated":  func(b []byte) []byte { return b[:len(b)/2] },
		"short-tail": func(b []byte) []byte { return b[:max(0, len(b)-7)] },
		"empty":      func([]byte) []byte { return nil },
		"garbage":    func(b []byte) []byte { return bytes.Repeat([]byte{0xff}, len(b)) },
		"brace":      func([]byte) []byte { return []byte("{") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := undoSafetyRoot(t)
			a := recoveryApp(t, dir)
			undoSafetyHistory(t, a, "a.go")
			a.Close()
			for file, data := range undoSafetyFiles(t, a.sessionPath+".undo") {
				if err := os.WriteFile(file, damage(data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			undoSafetyNoop(t, dir, "a.go")
		})
	}
}

// Two files end with identical text but different pasts; each file's record is
// put under the other's name.
func TestPersistentUndoSafetyWrongFile(t *testing.T) {
	dir := undoSafetyRoot(t)
	ctx := context.Background()
	writeFile(t, dir, "a.go", "x\n")
	writeFile(t, dir, "b.go", "y\n")
	a := recoveryApp(t, dir)
	for _, path := range []string{"a.go", "b.go"} {
		undoSafetyOpen(t, a, path)
		if err := a.onSelectAll(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.onPaste(ctx, "same\n"); err != nil {
			t.Fatal(err)
		}
		a.saveEdit()
		a.finishEdit()
	}
	undoSafetyStored(t, a)
	a.Close()
	files := undoSafetyFiles(t, a.sessionPath+".undo")
	var names []string
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	if len(names) < 2 {
		t.Skip("store is not one file per document", names)
	}
	for i, name := range names {
		if err := os.WriteFile(name, files[names[(i+1)%len(names)]], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b := recoveryApp(t, dir)
	for path, own := range map[string]string{"a.go": "x\n", "b.go": "y\n"} {
		undoSafetyOpen(t, b, path)
		if got := undoSafetyUndo(t, b); got != "same\n" && got != own {
			t.Errorf("%s restored another file's text %q", path, got)
		}
		if diskText(t, dir, path) != "same\n" {
			t.Error("disk changed", path)
		}
	}
}

// Identical relative path and text in another workspace.
func TestPersistentUndoSafetyWrongWorkspace(t *testing.T) {
	dir := undoSafetyRoot(t)
	a := recoveryApp(t, dir)
	undoSafetyHistory(t, a, "a.go")
	text := diskText(t, dir, "a.go")
	a.Close()

	other := t.TempDir()
	writeFile(t, other, "a.go", text)
	session, err := defaultSessionPath(other)
	if err != nil {
		t.Fatal(err)
	}
	source := a.sessionPath + ".undo"
	for file, data := range undoSafetyFiles(t, source) {
		rel, err := filepath.Rel(source, file)
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(session+".undo", rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	undoSafetyNoop(t, other, "a.go")
}

// The open buffer keeps its history through a rename, before and after restart.
func TestPersistentUndoSafetyRenameWhileEditing(t *testing.T) {
	for _, restart := range []bool{false, true} {
		dir := recoveryRoot(t)
		a := recoveryApp(t, dir)
		a.openFileIn(0, "a.go")
		a.toggleEdit()
		if err := a.onSelectAll(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.onPaste(t.Context(), "package changed\n"); err != nil {
			t.Fatal(err)
		}
		if !a.savePath("a.go") {
			t.Fatal(a.toast)
		}
		a.explorerInput = explorerInputState{Open: true, Mode: explorerInputRename, Target: "a.go", Value: "c.go"}
		if err := a.commitExplorerInput(t.Context()); err != nil {
			t.Fatal(err)
		}
		if restart {
			a.Close()
			a = recoveryApp(t, dir)
			a.openFileIn(0, "c.go")
			a.toggleEdit()
		}
		if err := a.onUndo(t.Context()); err != nil {
			t.Fatal(err)
		}
		if a.edit == nil || a.edit.Text() != "package main\n" {
			t.Fatalf("restart=%v: undo lost after rename", restart)
		}
	}
}
