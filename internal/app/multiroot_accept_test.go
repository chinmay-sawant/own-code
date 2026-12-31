package app

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

// TestMultiRootAcceptHelper is the process TestMultiRootAcceptCrash kills.
func TestMultiRootAcceptHelper(t *testing.T) {
	manifest := os.Getenv("OWN_CODE_MULTI_KILL")
	if manifest == "" {
		t.Skip("helper process only")
	}
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	a.EnableSession()
	for _, id := range []string{"own-code", "ownframe", "blinkless"} {
		undoSafetyOpen(t, a, id+"/go.mod")
		undoSafetyPaste(t, a, "// "+id+"\n")
	}
	if !a.savePath("ownframe/go.mod") || !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	a.folders["blinkless"] = false
	a.persistSession()
	_, _ = os.Stdout.WriteString("ready\n")
	time.Sleep(time.Minute)
}

// 5.15: three dirty go.mod files, one saved, then a killed process; then the
// folders are relabelled and reordered.
func TestMultiRootAcceptCrash(t *testing.T) {
	base := lifecycleDirs(t)
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	var folders []multiroot.Folder
	for _, id := range []string{"own-code", "ownframe", "blinkless"} {
		folders = append(folders, multiroot.Folder{ID: multiroot.RootID(id), Name: id, Path: filepath.Join(base, id)})
	}
	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: folders}); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestMultiRootAcceptHelper$")
	cmd.Env = append(os.Environ(), "OWN_CODE_MULTI_KILL="+manifest)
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

	slices.Reverse(folders)
	folders[0].Name = "Renamed label"
	if err := multiroot.Save(manifest, multiroot.Manifest{Folders: folders}); err != nil {
		t.Fatal(err)
	}

	path, err := defaultSessionPath(manifest)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := loadSession(path)
	if err != nil || len(saved.Tabs) != 3 {
		t.Fatal("session", saved.Tabs, err)
	}

	a := lifecycleApp(t, manifest)
	if !slices.Equal(a.tabs, saved.Tabs) || a.tabs[a.active] != "blinkless/go.mod" {
		t.Fatalf("tabs %v active %d want %v", a.tabs, a.active, saved.Tabs)
	}
	if a.folders["blinkless"] || !a.folders["own-code"] {
		t.Fatalf("expansion %v", a.folders)
	}
	for _, id := range []string{"own-code", "blinkless"} {
		if text, ok := a.unsavedText(id + "/go.mod"); !a.isDirty(id+"/go.mod") || !ok || !strings.Contains(text, "// "+id) {
			t.Fatalf("%s not recovered: %q %v", id, text, a.toast)
		}
		if strings.Contains(readText(t, filepath.Join(base, id, "go.mod")), "//") {
			t.Fatalf("%s was written", id)
		}
	}
	if a.isDirty("ownframe/go.mod") || !strings.Contains(readText(t, filepath.Join(base, "ownframe", "go.mod")), "// ownframe") {
		t.Fatal("saved file came back dirty or lost its text")
	}
	undoSafetyOpen(t, a, "ownframe/go.mod")
	if got := undoSafetyUndo(t, a); strings.Contains(got, "//") {
		t.Fatalf("undo stack did not follow the file: %q", got)
	}
}

// Panes survive a restart, a rename reaches pane three, and an unreachable
// SSH folder leaves the local ones usable.
func TestMultiRootAcceptPanesAndRemote(t *testing.T) {
	base := lifecycleDirs(t)
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	m := multiroot.Manifest{Folders: []multiroot.Folder{
		{ID: "own-code", Name: "own-code", Path: filepath.Join(base, "own-code")},
		{ID: "ownframe", Name: "ownframe", Path: filepath.Join(base, "ownframe")},
		{ID: "far", Name: "far", Path: "ssh://nobody@unreachable.invalid/srv"},
	}}
	if err := multiroot.Save(manifest, m); err != nil {
		t.Fatal(err)
	}
	a := lifecycleApp(t, manifest)
	if r := a.ws.Roots(); r[2].Err == "" || r[0].Err != "" || a.ws.ByPath["own-code/go.mod"] == nil {
		t.Fatalf("roots %+v", r)
	}
	a.setPaneCount(3)
	a.openFileIn(0, "own-code/go.mod")
	a.openFileIn(1, "ownframe/go.mod")
	a.openFileIn(2, "ownframe/go.mod")
	third := slices.Clone(a.groupTabs(2))
	a.persistSession()
	a.Close()

	b := lifecycleApp(t, manifest)
	if !b.split || b.groupCount() != 3 || !slices.Equal(b.groupTabs(2), third) || !slices.Contains(third, "ownframe/go.mod") {
		t.Fatalf("panes: %v %d %v", b.split, b.groupCount(), b.groupTabs(2))
	}
	b.explorerInput = explorerInputState{Open: true, Mode: explorerInputRename, Target: "ownframe/go.mod", Value: "go.new"}
	if err := b.commitExplorerInput(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.groupTabs(2), "ownframe/go.new") || slices.Contains(b.groupTabs(2), "ownframe/go.mod") {
		t.Fatalf("pane three kept %v", b.groupTabs(2))
	}
}
