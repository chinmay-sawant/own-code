package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestIgnoredFolderListsBinariesAndDotfiles(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	for name, body := range map[string]string{
		".gitignore":       "dist/\n",
		"dist/app.exe":     "MZ\x00",
		"dist/.stamp":      "needle",
		"dist/sub/lib.dll": "MZ\x00",
		"tool.exe":         "MZ\x00",
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	eager, err := loadDiskWorkspaceWithLimit(dir, MaxWorkspaceFiles)
	if err != nil {
		t.Fatal(err)
	}
	lazy, err := loadDiskWorkspaceLazy(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lazy.LoadDir("dist"); err != nil {
		t.Fatal(err)
	}
	for label, w := range map[string]*workspace{"eager": eager, "lazy": lazy} {
		for _, path := range []string{"dist/app.exe", "dist/.stamp"} {
			if meta := w.ByPath[path]; meta == nil || !meta.Ignored {
				t.Fatalf("%s: %s = %+v, want listed and ignored", label, path, meta)
			}
		}
		if w.ByPath["tool.exe"] != nil {
			t.Fatalf("%s: a binary outside an ignored folder was listed", label)
		}
		if doc := w.openDoc("dist/app.exe"); !doc.Binary {
			t.Fatalf("%s: doc = %+v, want a binary notice", label, doc)
		}
		filter := &scanExcludes{searchIgnored: true}
		if res := searchWorkspaceOptsFiltered(context.Background(), w, "needle", searchOpts{}, 10, 10, filter); res.Total != 0 {
			t.Fatalf("%s: search reached an ignored dotfile: %+v", label, res.Hits)
		}
	}

	nodes, _, _, err := scanDirEntriesContext(context.Background(), filepath.Join(dir, "dist"), "dist", 0, nil, true, nil)
	if err != nil || len(nodes) != 3 {
		t.Fatalf("async listing = %d nodes, err %v; want 3", len(nodes), err)
	}
}
