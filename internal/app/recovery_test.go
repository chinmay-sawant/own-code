package app

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const recoveredText = "package main\n\t// café 世界\n"

func recoveryRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(key, home)
	}
	t.Setenv("OWN_CODE_DISABLE_RECOVERY", "")
	writeFile(t, dir, "a.go", "package main\n")
	writeFile(t, dir, "b.go", "package other\n")
	return dir
}

func recoveryApp(t *testing.T, dir string) *App {
	t.Helper()
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.EnableSession()
	t.Cleanup(a.Close)
	return a
}

func editDraft(t *testing.T, a *App, path, text string) {
	t.Helper()
	a.openFileIn(0, path)
	a.toggleEdit()
	if a.edit == nil || a.edit.Path != path {
		t.Fatal("could not start editing", path)
	}
	a.applyEditText(text)
}

func TestRecoveryKillHelper(t *testing.T) {
	if dir := os.Getenv("OWN_CODE_KILL_HELPER"); dir != "" {
		a := recoveryApp(t, dir)
		editDraft(t, a, "a.go", recoveredText)
		a.setSingleCursor(2, 7)
		editDraft(t, a, "b.go", "")
		if !a.flushDrafts() {
			t.Fatal(a.toast)
		}
		switch os.Getenv("OWN_CODE_INTERRUPT") {
		case "before":
			// The prior committed generation remains visible while the next is pending.
			a.applyEditText("never published")
		case "after":
			a.applyEditText("new generation")
			if !a.flushDrafts() {
				t.Fatal(a.toast)
			}
		case "saved":
			if err := a.ws.writeFile("b.go", a.edit.Save()); err != nil {
				t.Fatal(err)
			}
		}
		fmt.Println("snapshots-ready")
		time.Sleep(time.Minute)
		t.Fatal("helper survived")
	}
}

func killDraftWriter(t *testing.T, dir, stage string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecoveryKillHelper$")
	cmd.Env = append(os.Environ(), "OWN_CODE_KILL_HELPER="+dir, "OWN_CODE_INTERRUPT="+stage)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scan := bufio.NewScanner(out)
	ready := false
	for scan.Scan() {
		if scan.Text() == "snapshots-ready" {
			ready = true
			break
		}
		t.Log(scan.Text())
	}
	if !ready {
		_ = cmd.Wait()
		t.Fatal("child failed to commit snapshots")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
}

func TestRecoveryPublicationBoundaries(t *testing.T) {
	for _, stage := range []string{"before", "after", "saved"} {
		t.Run(stage, func(t *testing.T) {
			dir := recoveryRoot(t)
			killDraftWriter(t, dir, stage)
			a := recoveryApp(t, dir)
			if !a.recovered("a.go") || a.confirmOpen {
				t.Fatal("invalid recovery", a.toast)
			}
			want := ""
			if stage == "after" {
				want = "new generation\n"
			}
			if a.recovered("b.go") != (stage != "saved") || docRawEditText(a.docs["b.go"]) != want {
				t.Fatal("incorrect revision", a.toast)
			}
		})
	}
}

func TestRecoveryKill(t *testing.T) {
	dir := recoveryRoot(t)
	ctx := context.Background()
	killDraftWriter(t, dir, "ready")
	const outside = "package outside\n"
	writeFile(t, dir, "a.go", outside)
	a := recoveryApp(t, dir)
	if !a.confirmOpen || a.extPath != "a.go" || a.extSave || !a.confirmViewState().Recovery {
		t.Fatalf("expected recovery prompt: %+v", a.confirmViewState())
	}
	if !a.isDirty("b.go") || docRawEditText(a.docs["b.go"]) != "" || docRawEditText(a.docs["a.go"]) != recoveredText {
		t.Fatal("lost draft text")
	}
	shot := func(name string) {
		if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
			a.refresh()
			if err := a.page.Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			writeShot(t, a, name)
		}
	}
	shot("recovery")
	if err := a.onKeyDown(ctx, "c"); err != nil || !a.extCompare.open {
		t.Fatal("keyboard compare", err)
	}
	shot("recovery-compare")
	for range 2 {
		if err := a.onKeyDown(ctx, "escape"); err != nil {
			t.Fatal(err)
		}
	}
	if a.confirmOpen || !a.recovered("a.go") {
		t.Fatal("escape discarded draft or left modal open")
	}
	a.openFileIn(0, "a.go")
	a.toggleEdit()
	if a.editCaret != 7 || a.editAnchor != 2 {
		t.Fatalf("selection %d %d", a.editAnchor, a.editCaret)
	}
	a.autoSave = autoSaveAfterDelay
	a.fireAutoSave()
	a.autoSave = autoSaveOnFocusChange
	a.autosaveFocusSave()
	if diskText(t, dir, "a.go") != outside || diskText(t, dir, "b.go") != "package other\n" {
		t.Fatal("recovery overwrote disk")
	}
	if !a.savePath("b.go") || diskText(t, dir, "b.go") != "" {
		t.Fatal("empty save")
	}
	a.discardDirty("a.go")
	if !a.stopRecovery() {
		t.Fatal("stop failed")
	}
	if next := recoveryApp(t, dir); next.dirtyCount() != 0 || next.confirmOpen {
		t.Fatal("retired drafts returned")
	}
}

func TestRecoveryLiveWritersAndRedundantSave(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if b.isDirty("a.go") {
		t.Fatal("stole a live draft")
	}
	editDraft(t, b, "a.go", "different")
	if !b.flushDrafts() {
		t.Fatal(b.toast)
	}
	a.discardDirty("a.go")
	if !b.stopRecovery() {
		t.Fatal(b.toast)
	}
	writeFile(t, dir, "a.go", "different\n")
	if c := recoveryApp(t, dir); c.dirtyCount() != 0 {
		t.Fatal("saved bytes reappeared as draft")
	}
}

func TestRecoveryDamagedSiblingAndDeletedFile(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	editDraft(t, a, "b.go", "new")
	bad := a.recovery.files["b.go"].slot.name
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	if err := os.WriteFile(bad, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.sessionPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	b := recoveryApp(t, dir)
	if b.extPath != "a.go" || !b.recovered("a.go") || b.isDirty("b.go") {
		t.Fatal("missing healthy sibling")
	}
	if err := b.onKeyDown(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if b.isDirty("a.go") || !strings.Contains(b.activeDoc().Path, "recovered-") || docRawEditText(b.activeDoc()) != recoveredText {
		t.Fatalf("copy failed %s", b.activeDoc().Path)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.go")); !os.IsNotExist(err) {
		t.Fatal("original recreated")
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal("damaged record removed")
	}
}

func TestRecoveryRetireWhilePublishing(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	p := a.recovery.files["a.go"]
	a.pollDrafts(p.due)
	a.discardDirty("a.go")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	if _, err := os.Stat(p.slot.name); !os.IsNotExist(err) {
		t.Fatal("late write resurrected discarded file")
	}
}

func TestRecoverySourceReplaceAndFormat(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	ctx := context.Background()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	openReplaceBar(t, ctx, a, "a.go", "main", "changed")
	if err := a.replaceAllInFile(ctx); err != nil {
		t.Fatal(err)
	}
	a.setFileFormat(ctx, encUTF16LEBOM, eolCRLF)
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if !b.recovered("a.go") || b.confirmOpen || docRawEditText(b.docs["a.go"]) != "package changed\n" {
		t.Fatal("source replace lost")
	}
	if !b.savePath("a.go") {
		t.Fatal(b.toast)
	}
	want, _ := encodeText("package changed\n", encUTF16LEBOM, eolCRLF)
	if diskText(t, dir, "a.go") != string(want) {
		t.Fatal("did not preserve format")
	}
}

func TestRecoverySecondInterruptionAndRename(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "first")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	a.applyEditText("second")
	a.pollDrafts(time.Now().Add(draftMaxWait))
	a.applyEditText("third")
	if err := os.Rename(filepath.Join(dir, "a.go"), filepath.Join(dir, "next.go")); err != nil {
		t.Fatal(err)
	}
	a.forgetExplorerDocs([]string{"a.go"}, map[string]string{"a.go": "next.go"})
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if b.confirmOpen || b.dirtyCount() != 1 || docRawEditText(b.docs["next.go"]) != "third\n" {
		t.Fatal("stale rename", b.toast)
	}
	if !b.stopRecovery() {
		t.Fatal(b.toast)
	}
	c := recoveryApp(t, dir)
	if !c.recovered("next.go") || docRawEditText(c.docs["next.go"]) != "third\n" {
		t.Fatal("second restart lost draft")
	}
}

func TestRecoverySymlinkSubstitution(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	outside := t.TempDir()
	writeFile(t, outside, "target", "do not touch")
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(dir, "a.go")); err != nil {
		t.Skip(err)
	}
	b := recoveryApp(t, dir)
	if b.recovered("a.go") || b.isDirty("a.go") {
		t.Fatal("attached symlink")
	}
	if diskText(t, outside, "target") != "do not touch" || docRawEditText(b.activeDoc()) != recoveredText {
		t.Fatal("expected private copy only")
	}
}

func TestRecoverySwitchAndStorageRetry(t *testing.T) {
	root := recoveryRoot(t)
	other := t.TempDir()
	writeFile(t, other, "a.go", "separate\n")
	a := recoveryApp(t, root)
	defer a.StopWatcher()
	editDraft(t, a, "a.go", recoveredText)
	dir := a.recovery.dir
	if err := os.WriteFile(dir, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := a.switchProject(ctx, other); err != nil || a.ws.Root != root || !a.isDirty("a.go") || !a.recovery.warned {
		t.Fatal("dropped edits on failed flush", err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := a.switchProject(ctx, other); err != nil || a.ws.Root != other || a.edit != nil || a.isDirty("a.go") {
		t.Fatal("leaked across roots", err)
	}
	if err := a.switchProject(ctx, root); err != nil || !a.recovered("a.go") || docRawEditText(a.docs["a.go"]) != recoveredText {
		t.Fatal("lost draft on switch", err)
	}
}

func TestRecoveryDebounceAndDurability(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	p := a.recovery.files["a.go"]
	start := p.first
	a.pollDrafts(p.due.Add(-1))
	if a.recovery.done != nil {
		t.Fatal("early snapshot")
	}
	for i := 0; i < 4; i++ {
		a.applyEditText(fmt.Sprintf("revision %d", i))
		if p.due.Sub(start) > draftMaxWait {
			t.Fatal("unbounded debounce")
		}
	}
	// A slow worker must not hold the app loop or overwrite a later revision.
	p.slot.mu.Lock()
	a.pollDrafts(p.due)
	a.applyEditText("latest")
	p.slot.mu.Unlock()
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	saved, err := readDraft(p.slot.name, a.recovery.root)
	if err != nil || saved.Generation != p.generation || saved.text != "latest\n" {
		t.Fatal("wrong revision", err)
	}
	if err := p.slot.publish(draftSnapshot{draftHeader: saved.draftHeader, text: strings.Repeat("x", maxDraftBytes+1)}); err == nil {
		t.Fatal("oversized replacement accepted")
	}
	again, err := readDraft(p.slot.name, a.recovery.root)
	if err != nil || again.text != saved.text {
		t.Fatal("failed write destroyed good snapshot")
	}
}

func TestRecoveryLongPathAndFailedSave(t *testing.T) {
	dir := recoveryRoot(t)
	path := strings.Repeat("long-name-", 13) + ".go"
	writeFile(t, dir, path, "package before\n")
	a := recoveryApp(t, dir)
	editDraft(t, a, path, "package after\n")
	a.setFileFormat(context.Background(), encLatin1, eolCRLF)
	a.applyEditText(recoveredText)
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if b.savePath(path) || !b.recovered(path) {
		t.Fatal("failed save retired draft")
	}
	if !b.stopRecovery() {
		t.Fatal(b.toast)
	}
	writeFile(t, dir, path, "package outside\n")
	c := recoveryApp(t, dir)
	if !c.confirmOpen || !c.recovered(path) {
		t.Fatal("missing conflict")
	}
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		if err := c.page.Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}
		writeShot(t, c, "recovery-long")
	}
}

func TestRecoveryDisabled(t *testing.T) {
	dir := recoveryRoot(t)
	t.Setenv("OWN_CODE_DISABLE_RECOVERY", "1")
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	if a.recovery.files != nil {
		t.Fatal("recovery enabled")
	}
}

func TestRecoveryScheduledWrite(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	ctx := context.Background()
	a.openFileIn(0, "a.go")
	a.toggleEdit()
	if err := a.onSelectAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.onPaste(ctx, recoveredText); err != nil {
		t.Fatal(err)
	}
	p := a.recovery.files["a.go"]
	if p == nil {
		t.Fatal("paste did not schedule a snapshot")
	}
	start := p.first
	<-time.After(time.Until(p.due))
	p.slot.mu.Lock()
	a.pollDrafts(time.Now())
	// Inject a 100 ms storage delay. The actual completion barrier is r.done.
	<-time.After(100 * time.Millisecond)
	p.slot.mu.Unlock()
	select {
	case done := <-a.recovery.done:
		if !a.finishDraft(done) {
			t.Fatal(done.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not complete")
	}
	t.Logf("paste to synced snapshot with 100ms injected latency: %v", time.Since(start))
	d, err := readDraft(p.slot.name, a.recovery.root)
	if err != nil || d.text != a.edit.Text() {
		t.Fatal("stale paste", err)
	}
	if err = a.onUndo(ctx); err != nil || a.isDirty("a.go") {
		t.Fatal("undo did not return to clean state", err)
	}
	if _, err = os.Stat(p.slot.name); !os.IsNotExist(err) {
		t.Fatal("undo left stale recovery")
	}
}

func TestRecoveryRescanAndReload(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	if err := os.Remove(filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	next, err := loadDiskWorkspaceLazy(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.installRescan(next, workspaceDelta{})
	if !a.isDirty("a.go") || !a.pathOpenInTabs("a.go") || !a.stopRecovery() {
		t.Fatal("rescan discarded edits")
	}
	b := recoveryApp(t, dir)
	if !b.confirmOpen {
		t.Fatal("missing deletion conflict")
	}
	if err = b.externalReload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !b.stopRecovery() || recoveryApp(t, dir).isDirty("a.go") {
		t.Fatal("discarded recovery reappeared")
	}
}

type failingDraftFile struct {
	*os.File
	fail   string
	writes int
}

func (f *failingDraftFile) Write(b []byte) (int, error) {
	f.writes++
	if f.fail == "header" && f.writes == 1 || f.fail == "body" && f.writes == 2 {
		return 0, os.ErrPermission
	}
	return f.File.Write(b)
}
func (f *failingDraftFile) Sync() error {
	if f.fail == "sync" {
		return os.ErrPermission
	}
	return f.File.Sync()
}
func (f *failingDraftFile) Close() error {
	err := f.File.Close()
	if f.fail == "close" {
		return os.ErrPermission
	}
	return err
}

func TestRecoveryInterruptedPublication(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	name := a.recovery.files["a.go"].slot.name
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	for _, boundary := range []string{"header", "body", "sync", "close"} {
		f, err := os.CreateTemp(a.recovery.dir, filepath.Base(name)+".writing-*")
		if err != nil {
			t.Fatal(err)
		}
		if err = syncDraft(&failingDraftFile{File: f, fail: boundary}, []byte("new revision")); err == nil {
			t.Fatalf("lost %s failure", boundary)
		}
		got, err := readDraft(name, a.recovery.root)
		if err != nil || got.text != recoveredText {
			t.Fatalf("%s replaced prior revision", boundary)
		}
	}
	if !a.stopRecovery() {
		t.Fatal(a.toast)
	}
	b := recoveryApp(t, dir)
	if !b.recovered("a.go") {
		t.Fatal("recovery failed")
	}
	entries, err := os.ReadDir(b.recovery.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".writing-") {
			t.Fatal("orphan temp file", entry.Name())
		}
	}
}

func TestRecoveryRenameAndDirectorySyncFailures(t *testing.T) {
	rename, sync := renameDraft, syncDraftDir
	t.Cleanup(func() { renameDraft, syncDraftDir = rename, sync })
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", recoveredText)
	p := a.recovery.files["a.go"]
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	good, err := readDraft(p.slot.name, a.recovery.root)
	if err != nil {
		t.Fatal(err)
	}
	next := draftSnapshot{draftHeader: good.draftHeader, text: "newer"}

	renameDraft = func(string, string) error { return os.ErrPermission }
	if err := p.slot.publish(next); err == nil {
		t.Fatal("lost rename failure")
	}
	if got, err := readDraft(p.slot.name, a.recovery.root); err != nil || got.text != good.text {
		t.Fatal("rename failure replaced the good revision", err)
	}
	renameDraft = rename

	syncDraftDir = func(string) error { return os.ErrPermission }
	if err := p.slot.publish(next); err == nil {
		t.Fatal("lost directory sync failure")
	}
	// The rename already happened, so the newer revision is complete.
	if got, err := readDraft(p.slot.name, a.recovery.root); err != nil || got.text != "newer" {
		t.Fatal("incomplete revision", err)
	}
	if left, _ := filepath.Glob(p.slot.name + ".writing-*"); len(left) != 0 {
		t.Fatal("orphan temp files", left)
	}
}

// Type without pause while another writer keeps the disk busy, and record the
// oldest edit that was not yet durable.
func TestRecoveryLostIntervalUnderContention(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "start")

	stop, idle := make(chan struct{}), make(chan struct{})
	noise := filepath.Join(t.TempDir(), "noise")
	go func() {
		defer close(idle)
		block := make([]byte, 8<<20)
		for {
			select {
			case <-stop:
				return
			default:
			}
			f, err := os.Create(noise)
			if err != nil {
				return
			}
			_, _ = f.Write(block)
			_ = f.Sync()
			_ = f.Close()
		}
	}()
	defer func() { close(stop); <-idle }()

	typed := map[string]time.Time{}
	var order []string
	var worst time.Duration
	durable := 0
	for start, i := time.Now(), 0; time.Since(start) < 6*time.Second; i++ {
		text := "revision " + strconv.Itoa(i)
		a.applyEditText(text)
		typed[text+"\n"] = time.Now()
		order = append(order, text+"\n")
		a.pollDrafts(time.Now())
		time.Sleep(20 * time.Millisecond)
		if p := a.recovery.files["a.go"]; p != nil {
			if d, err := readDraft(p.slot.name, a.recovery.root); err == nil {
				for n := len(order) - 1; n >= durable; n-- {
					if order[n] == d.text {
						durable = n + 1
						break
					}
				}
			}
		}
		if durable < len(order) {
			worst = max(worst, time.Since(typed[order[durable]]))
		}
	}
	t.Logf("oldest unsaved edit under disk contention: %v (%d edits)", worst, len(order))
	if durable == 0 || worst > draftMaxWait+2*time.Second {
		t.Fatal("unbounded loss window", worst)
	}
}
