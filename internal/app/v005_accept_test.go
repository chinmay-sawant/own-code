package app

// Cross-phase acceptance for plans/v0.0.5: V.01, V.02, V.03, V.05 and V.10.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

var v005IDs = []string{"own-code", "ownframe", "blinkless"}

func v005Manifest(t *testing.T) (base, manifest string) {
	t.Helper()
	base = lifecycleDirs(t)
	manifest = filepath.Join(base, "all"+multiroot.Suffix)
	var folders []multiroot.Folder
	for _, id := range v005IDs {
		folders = append(folders, multiroot.Folder{ID: multiroot.RootID(id), Name: id, Path: filepath.Join(base, id)})
	}
	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: folders}); err != nil {
		t.Fatal(err)
	}
	return base, manifest
}

func v005Hashes(t *testing.T, base string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	for _, id := range v005IDs {
		out[id] = sha256.Sum256([]byte(readText(t, filepath.Join(base, id, "go.mod"))))
	}
	return out
}

// v005KillAfterReady runs a helper test in its own process and kills it once it
// prints "ready".
func v005KillAfterReady(t *testing.T, helper, env string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+helper+"$")
	cmd.Env = append(os.Environ(), env)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := false
	for sc := bufio.NewScanner(out); !ready && sc.Scan(); {
		ready = sc.Text() == "ready"
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if !ready {
		t.Fatal("helper did not get ready")
	}
}

func TestV005TwoPaneHelper(t *testing.T) {
	manifest := os.Getenv("OWN_CODE_V01")
	if manifest == "" {
		t.Skip("helper process only")
	}
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	a.EnableSession()
	a.setPaneCount(2)
	for i, id := range v005IDs {
		a.openFileIn(i%2, id+"/go.mod")
		undoSafetyOpen(t, a, id+"/go.mod")
		undoSafetyPaste(t, a, "// "+id+"\n")
	}
	if !a.savePath("ownframe/go.mod") || !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	a.persistSession()
	_, _ = os.Stdout.WriteString("ready\n")
	time.Sleep(time.Minute)
}

// V.01: kill with two panes and one saved file, recover only the unsaved ones,
// then undo and redo across another restart.
func TestV005KillRecoverUndoAcrossRestarts(t *testing.T) {
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	base, manifest := v005Manifest(t)
	original := v005Hashes(t, base)
	v005KillAfterReady(t, "TestV005TwoPaneHelper", "OWN_CODE_V01="+manifest)
	killed := v005Hashes(t, base)
	for _, id := range v005IDs {
		if (killed[id] != original[id]) != (id == "ownframe") {
			t.Fatalf("after the kill, %s on disk changed=%v", id, killed[id] != original[id])
		}
	}

	a := lifecycleApp(t, manifest)
	if !a.split {
		t.Fatal("panes lost")
	}
	if got := v005Hashes(t, base); got["own-code"] != killed["own-code"] || got["blinkless"] != killed["blinkless"] || got["ownframe"] != killed["ownframe"] {
		t.Fatal("opening the workspace wrote to disk")
	}
	if a.isDirty("ownframe/go.mod") || !a.recovered("own-code/go.mod") || !a.recovered("blinkless/go.mod") {
		t.Fatal("recovered the wrong set", a.toast)
	}
	undoSafetyOpen(t, a, "blinkless/go.mod")
	undone := undoSafetyUndo(t, a)
	if strings.Contains(undone, "//") {
		t.Fatalf("undo after recovery: %q", undone)
	}
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	a.persistSession()
	a.Close()

	b := lifecycleApp(t, manifest)
	undoSafetyOpen(t, b, "blinkless/go.mod")
	if got := undoSafetyRedo(t, b); !strings.Contains(got, "// blinkless") {
		t.Fatalf("redo after a second restart: %q", got)
	}
	if got := v005Hashes(t, base); got["own-code"] != killed["own-code"] || got["blinkless"] != killed["blinkless"] {
		t.Fatal("undo or redo wrote to disk")
	}
}

// V.02: an outside program changes disk while an old revision is restored.
// Neither autosave mode may write, comparison keeps both, and one explicit save
// adds one history entry.
func TestV005RestoreDuringExternalChange(t *testing.T) {
	ctx := context.Background()
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "package first\n")
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	a.applyEditText("package second\n")
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	historyAction(t, a, "browse")
	rows := a.revisions.versions
	if len(rows) < 2 {
		t.Fatal(rows)
	}
	historyAction(t, a, strconv.FormatInt(rows[1].ID, 10))
	// A change under an open preview refuses the restore.
	historyAction(t, a, "editor")
	writeFile(t, dir, "a.go", "package during\n")
	if err := a.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}
	if a.isDirty("a.go") || diskText(t, dir, "a.go") != "package during\n" {
		t.Fatal("restored over a change made during the preview")
	}

	historyAction(t, a, "browse")
	historyAction(t, a, strconv.FormatInt(rows[1].ID, 10))
	historyAction(t, a, "editor")
	if err := a.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}
	if a.edit.Text() != "package first\n" || !a.isDirty("a.go") {
		t.Fatalf("restore: %q dirty=%v", a.edit.Text(), a.isDirty("a.go"))
	}
	// A change after the restore blocks both autosave modes.
	const outside = "package outside\n"
	writeFile(t, dir, "a.go", outside)
	a.autoSave = autoSaveAfterDelay
	a.fireAutoSave()
	if a.confirmOpen {
		if err := a.cancelConfirm(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a.autoSave = autoSaveOnFocusChange
	a.autosaveFocusSave()
	if a.confirmOpen {
		if err := a.cancelConfirm(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a.autoSave = autoSaveOff
	if got := diskText(t, dir, "a.go"); got != outside || a.edit.Text() != "package first\n" {
		t.Fatalf("autosave: disk %q editor %q", got, a.edit.Text())
	}
	before, _, err := a.ws.history.store.List("a.go")
	if err != nil {
		t.Fatal(err)
	}
	// An explicit save asks first; both versions are still there.
	if a.savePath("a.go") || !a.confirmOpen || a.confirmKind != confirmKindExternal {
		t.Fatalf("save did not ask: %q", a.confirmKind)
	}
	if err := a.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}
	if got := diskText(t, dir, "a.go"); got != "package first\n" {
		t.Fatalf("keep mine: %q %+v", got, a.toast)
	}
	after, _, err := a.ws.history.store.List("a.go")
	if err != nil {
		t.Fatal(err)
	}
	saves, kept := 0, false
	for i, v := range after {
		if i < len(after)-len(before) && v.Source == "save" {
			saves++
		}
		data, err := a.ws.history.store.Read(v)
		if err != nil {
			t.Fatal(err)
		}
		kept = kept || string(data) == outside
	}
	if saves != 1 || !kept {
		t.Fatalf("saves=%d outside kept=%v: %+v", saves, kept, after)
	}
}

func TestV005LargeHelper(t *testing.T) {
	dir := os.Getenv("OWN_CODE_V03")
	if dir == "" {
		t.Skip("helper process only")
	}
	a := recoveryApp(t, dir)
	undoSafetyOpen(t, a, "big.go")
	at := strings.Index(a.edit.Text(), lbToken)
	a.setSingleCursor(at, at+len(lbToken))
	if err := a.onType(context.Background(), strings.ToUpper(lbToken[:1])); err != nil {
		t.Fatal(err)
	}
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	_, _ = os.Stdout.WriteString("ready\n")
	time.Sleep(time.Minute)
}

// V.03: a 4 MiB file through search, edit, definition, diff, interruption and
// undo, then the same file over the limit.
func TestV005LargeFileJourney(t *testing.T) {
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	ctx := context.Background()
	dir := recoveryRoot(t)
	const head = "package big\n\nfunc Target() {}\n\nfunc use() { Target() }\n"
	content := head + lbContent(4*lbMiB-len(head), 80)
	lbWrite(t, dir, "big.go", content)
	initRepo(t, dir, "example.com/big")

	a := recoveryApp(t, dir)
	a.Page().SetSize(1280, 800)
	lbSearch(t, a, lbToken)
	if len(a.searchHits) != 1 || a.searchHits[0].Path != "big.go" {
		t.Fatalf("search near EOF: %+v", a.searchHits)
	}
	a.Close()

	v005KillAfterReady(t, "TestV005LargeHelper", "OWN_CODE_V03="+dir)
	if diskText(t, dir, "big.go") != content {
		t.Fatal("disk changed by an unsaved edit")
	}
	b := recoveryApp(t, dir)
	b.Page().SetSize(1280, 800)
	edited := strings.Replace(content, lbToken, strings.ToUpper(lbToken[:1]), 1)
	if !b.recovered("big.go") || docRawEditText(b.docs["big.go"]) != edited {
		t.Fatal("large draft not recovered", b.toast)
	}
	undoSafetyOpen(t, b, "big.go")
	b.setSingleCursor(strings.Index(edited, "{ Target")+3, strings.Index(edited, "{ Target")+3)
	if err := b.gotoDefinitionAtCaret(ctx); err != nil {
		t.Fatal(err)
	}
	if line, _ := offsetLineCol(b.edit.Text(), b.editCaret); line != 2 {
		t.Fatalf("definition: line %d, toast %+v", line+1, b.toast)
	}
	if got := undoSafetyUndo(t, b); got != content {
		t.Fatalf("undo after recovery: %d bytes, want %d; toast %+v", len(got), len(content), b.toast)
	}
	if got := undoSafetyRedo(t, b); got != edited || !b.savePath("big.go") {
		t.Fatal("redo or save", b.toast)
	}
	openWorkingDiff(t, b, ctx, "big.go")
	if b.diffPath != "big.go" {
		t.Fatalf("diff = %q", b.diffPath)
	}
	b.Close()

	lbWrite(t, dir, "big.go", content+"// over\n")
	c := recoveryApp(t, dir)
	c.openFileIn(0, "big.go")
	c.toggleEdit()
	doc := c.docs["big.go"]
	if c.edit != nil && c.edit.Path == "big.go" {
		t.Fatal("a file over the limit became editable")
	}
	if doc == nil || (c.toast.Message == "" && c.toast.Title == "") {
		t.Fatalf("no visible fallback: doc %v toast %+v", doc != nil, c.toast)
	}
	t.Logf("over the limit: %s: %s", c.toast.Title, c.toast.Message)
}

// V.05: stores that cannot be written and records that are damaged must not
// lose pending text or write into another root.
func TestV005FaultInjection(t *testing.T) {
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	base, manifest := v005Manifest(t)
	original := v005Hashes(t, base)
	a := lifecycleApp(t, manifest)
	undoSafetyOpen(t, a, "own-code/go.mod")
	undoSafetyPaste(t, a, "// pending\n")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	config := filepath.Dir(a.sessionPath)
	var dirs []string
	_ = filepath.WalkDir(config, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	chmod := func(mode os.FileMode) {
		for _, p := range dirs {
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	chmod(0o500)
	t.Cleanup(func() { chmod(0o700) })
	undoSafetyPaste(t, a, "// after read-only\n")
	flushed := a.flushDrafts()
	a.persistSession()
	t.Logf("read-only config: flushed=%v toast=%q %q", flushed, a.toast.Title, a.toast.Message)
	if flushed || a.toast.Message == "" {
		t.Fatal("a failed draft write was not reported")
	}
	if !strings.Contains(a.edit.Text(), "// after read-only") || !a.isDirty("own-code/go.mod") {
		t.Fatal("pending text lost")
	}
	chmod(0o700)
	if !a.flushDrafts() {
		t.Fatal("retry after the store recovered failed", a.toast)
	}
	a.Close()

	// Damage every persisted record that is not the live draft's text.
	damaged := 0
	_ = filepath.WalkDir(config, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(p, ".undo") {
			damaged++
			return os.WriteFile(p, []byte("{damaged"), 0o600)
		}
		return nil
	})
	if damaged == 0 {
		t.Fatal("no undo record to damage")
	}
	b := lifecycleApp(t, manifest)
	if text, ok := b.unsavedText("own-code/go.mod"); !ok || !strings.Contains(text, "// after read-only") {
		t.Fatalf("draft lost next to damaged records: %q %+v", text, b.toast)
	}
	if got := v005Hashes(t, base); got["own-code"] != original["own-code"] || got["ownframe"] != original["ownframe"] || got["blinkless"] != original["blinkless"] {
		t.Fatal("a fault caused a write into a root")
	}
}

// V.10: a session from before these features loads, and data written by a newer
// build is left byte for byte.
func TestV005UpgradeAndNewerData(t *testing.T) {
	dir := recoveryRoot(t)
	path, err := defaultSessionPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	root := strconv.Quote(dir)
	old := `{"root":` + root + `,"tabs":["a.go","b.go"],"active":1}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	a := recoveryApp(t, dir)
	if len(a.tabs) != 2 || a.tabs[a.active] != "b.go" || a.dirtyCount() != 0 {
		t.Fatalf("old single-root session: %v %d", a.tabs, a.active)
	}
	a.Close()

	newer := `{"version":99,"root":` + root + `,"future":{"keep":true}}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	b := recoveryApp(t, dir)
	b.openFileIn(0, "a.go")
	b.persistSession()
	b.Close()
	if got, err := os.ReadFile(path); err != nil || string(got) != newer {
		t.Fatalf("newer session rewritten: %q %v", got, err)
	}
}
