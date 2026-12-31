package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

// multiRootFixture builds three repos with the same file names, a nested
// module inside the first and a folder that does not exist.
func multiRootFixture(t *testing.T) (manifest, base string) {
	t.Helper()
	base = t.TempDir()
	write := func(rel, text string) {
		path := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, repo := range []string{"own-code", "ownframe", "blinkless"} {
		write(repo+"/go.mod", "module "+repo+"\n")
		write(repo+"/pkg/x_test.go", "package "+strings.ReplaceAll(repo, "-", "")+"\n")
	}
	write("own-code/nested/go.mod", "module nested\n")

	m := multiroot.Manifest{}
	for _, f := range []struct{ id, dir string }{
		{"own-code", "own-code"}, {"ownframe", "ownframe"}, {"blinkless", "blinkless"},
		{"nested", "own-code/nested"}, {"gone", "gone"},
	} {
		m.Folders = append(m.Folders, multiroot.Folder{
			ID: multiroot.RootID(f.id), Name: f.id, Path: filepath.Join(base, filepath.FromSlash(f.dir)),
		})
	}
	manifest = filepath.Join(base, "all"+multiroot.Suffix)
	if err := multiroot.Save(manifest, m); err != nil {
		t.Fatal(err)
	}
	return manifest, base
}

func readText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMultiRootOpenEditSave(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)

	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w := a.ws

	var names []string
	for _, n := range w.Tree {
		names = append(names, n.Name)
	}
	if got := strings.Join(names, ","); got != "own-code,ownframe,blinkless,nested,gone (unavailable)" {
		t.Fatalf("roots = %s", got)
	}
	if roots := w.Roots(); roots[3].Parent != "own-code" || roots[4].Err == "" || roots[0].Err != "" {
		t.Fatalf("roots = %+v", roots)
	}
	if ref, ok := w.PathFor(filepath.Join(base, "own-code", "nested", "go.mod")); !ok || ref != "nested/go.mod" {
		t.Fatalf("PathFor = %q %v", ref, ok)
	}
	for _, bad := range []string{"go.mod", "own-code/../ownframe/go.mod", "unknown/go.mod"} {
		if got := w.Abs(bad); got != "" {
			t.Errorf("Abs(%q) = %q", bad, got)
		}
		if _, err := w.ensureFile(bad); err == nil {
			t.Errorf("ensureFile(%q) succeeded", bad)
		}
	}

	// Lazy loading stays inside its root.
	a.requestDirLoad("ownframe/pkg")
	deadline := time.Now().Add(5 * time.Second)
	for w.ByPath["ownframe/pkg/x_test.go"] == nil && time.Now().Before(deadline) {
		a.receiveDirLoads(context.Background())
		time.Sleep(5 * time.Millisecond)
	}
	if w.ByPath["ownframe/pkg/x_test.go"] == nil || w.ByPath["blinkless/pkg/x_test.go"] != nil {
		t.Fatal("lazy load did not stay in ownframe")
	}

	for _, path := range []string{"own-code/go.mod", "ownframe/go.mod", "blinkless/go.mod"} {
		a.openFileAt(0, path, true)
	}
	if a.docs["own-code/go.mod"].Lines[0] != "module own-code" || a.docs["ownframe/go.mod"].Lines[0] != "module ownframe" {
		t.Fatal("go.mod buffers are not distinct")
	}
	// A disk path inside a root opens the same buffer.
	a.openFileAt(0, filepath.Join(base, "ownframe", "go.mod"), true)
	if n := len(a.docs); a.docs[filepath.Join(base, "ownframe", "go.mod")] != nil {
		t.Fatalf("absolute path made a second buffer (%d docs)", n)
	}

	if err := a.saveEditorRevision("ownframe/go.mod", []byte("module edited\n"), "save"); err != nil {
		t.Fatal(err)
	}
	for repo, want := range map[string]string{"own-code": "own-code", "ownframe": "edited", "blinkless": "blinkless"} {
		if got := readText(t, filepath.Join(base, repo, "go.mod")); got != "module "+want+"\n" {
			t.Errorf("%s/go.mod = %q", repo, got)
		}
	}
	if err := w.createFile("blinkless/new.txt", []byte("n")); err != nil {
		t.Fatal(err)
	}
	if readText(t, filepath.Join(base, "blinkless", "new.txt")) != "n" {
		t.Fatal("createFile wrote elsewhere")
	}
	if err := w.createFile("gone/new.txt", []byte("n")); err == nil {
		t.Fatal("createFile recreated a missing root")
	}
	if _, err := os.Stat(filepath.Join(base, "gone")); !os.IsNotExist(err) {
		t.Fatal("missing root exists now")
	}
}

func TestMultiRootWatchAndRescan(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()
	a.openFileAt(0, "blinkless/go.mod", true)
	if err := a.StartWatcher(ctx); err != nil {
		t.Fatal(err)
	}
	defer a.StopWatcher()

	if err := os.WriteFile(filepath.Join(base, "blinkless", "go.mod"), []byte("module outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "ownframe", "added.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !done() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s", what)
			}
			if err := a.tickWatch(ctx); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait("reload", func() bool {
		return a.docs["blinkless/go.mod"].Lines[0] == "module outside" && a.ws.ByPath["ownframe/added.txt"] != nil
	})
	if a.ws.ByPath["own-code/added.txt"] != nil {
		t.Fatal("file appeared in the wrong root")
	}

	if err := os.RemoveAll(filepath.Join(base, "ownframe")); err != nil {
		t.Fatal(err)
	}
	wait("root removal", func() bool { return a.ws.Roots()[1].Err != "" })
	if len(a.ws.Tree) != 5 || a.ws.Tree[1].Path != "ownframe" {
		t.Fatal("removed root left the tree")
	}

	next, _, err := rescanDiskWorkspace(a.ws.Root, a.ws, a.scanLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !next.composite() || next.ByPath["blinkless/go.mod"] == nil || next.Tree[0].Path != "own-code" {
		t.Fatalf("rescan lost the composite: %+v", next.Tree)
	}
}

func TestMultiRootRecoveryTarget(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, _ := multiRootFixture(t)
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.EnableSession()
	if a.ws.history == nil || a.ws.undo == nil {
		t.Fatal("private stores are off for a composite")
	}
	if !a.safeRecoveryTarget("own-code/go.mod") || a.safeRecoveryTarget("gone/go.mod") || a.safeRecoveryTarget("go.mod") {
		t.Fatal("recovery target routing is wrong")
	}
}

func TestMultiRootSwitchAndExcludes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)
	a, err := New(filepath.Join(base, "blinkless"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.ws.composite() || a.ws.Abs("go.mod") != filepath.Join(base, "blinkless", "go.mod") {
		t.Fatal("single folder paths changed")
	}
	if err := a.switchProject(context.Background(), manifest); err != nil {
		t.Fatal(err)
	}
	if !a.ws.composite() || !a.folders["ownframe"] || a.ws.label() != "all" {
		t.Fatalf("switch did not open the composite: %q", a.ws.Root)
	}
	if got := ResolveStartupRoot(false, "."); got != manifest {
		t.Fatalf("startup root = %q", got)
	}
	a.setScanExcludes(excludeSettings{Scan: []string{"go.mod"}})
	if a.ws.ByPath["ownframe/go.mod"] != nil || len(a.ws.Tree) != 5 || a.ws.Tree[1].Path != "ownframe" {
		t.Fatalf("excludes broke the roots: %+v", a.ws.Tree)
	}
}
