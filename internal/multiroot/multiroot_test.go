package multiroot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMultiRootRef(t *testing.T) {
	for _, bad := range []string{"", "/a", "a/", "a/../b", "a/./b", "a//b", "A/b", "../a"} {
		if ref, ok := ParseRef(bad); ok {
			t.Errorf("ParseRef(%q) = %+v, want rejected", bad, ref)
		}
	}
	ref, ok := ParseRef("own-code/internal/x.go")
	if !ok || ref != (FileRef{"own-code", "internal/x.go"}) || ref.String() != "own-code/internal/x.go" {
		t.Fatalf("ref = %+v %v", ref, ok)
	}
	taken := map[RootID]bool{"own-code": true}
	if id := NewID("Own Code", taken); id != "own-code-2" {
		t.Fatalf("id = %q", id)
	}
}

func TestMultiRootManifest(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a", "ws")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "x"+Suffix)
	in := []Folder{
		{ID: "in", Name: "In", Path: filepath.Join(dir, "in")},
		{ID: "side", Name: "Side", Path: filepath.Join(base, "a", "side")},
		{ID: "far", Name: "Far", Path: filepath.Join(base, "far")},
		{ID: "host", Name: "Host", Path: "ssh://me@box/srv/x"},
	}
	if err := Save(file, Manifest{Folders: in}); err != nil {
		t.Fatal(err)
	}
	raw, err := readManifest(file)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"in", "../side", in[2].Path, in[3].Path} {
		if raw.Folders[i].Path != want {
			t.Errorf("stored[%d] = %q, want %q", i, raw.Folders[i].Path, want)
		}
	}
	got, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for i := range in {
		if got.Folders[i] != in[i] {
			t.Errorf("loaded[%d] = %+v, want %+v", i, got.Folders[i], in[i])
		}
	}

	newer := []byte(`{"version":2,"folders":{"shape":"changed"}}`)
	if err := os.WriteFile(file, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("load newer: %v", err)
	}
	if err := Save(file, got); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("save over newer: %v", err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(newer) {
		t.Fatalf("newer file changed: %s", after)
	}
}

func TestMultiRootRegistry(t *testing.T) {
	base := t.TempDir()
	outer := filepath.Join(base, "outer")
	inner := filepath.Join(outer, "mod")
	if err := os.MkdirAll(inner, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(outer, link); err != nil {
		t.Skip(err)
	}
	g := NewRegistry([]Folder{
		{ID: "outer", Path: outer},
		{ID: "inner", Path: inner},
		{ID: "alias", Path: link},
		{ID: "gone", Path: filepath.Join(base, "gone")},
		{ID: "h1", Path: "ssh://me@Box/srv"},
		{ID: "h2", Path: "ssh://me@box:22/srv/"},
		{ID: "h3", Path: "ssh://me@other/srv"},
	})
	roots := g.Roots()
	if roots[1].Parent != "outer" || roots[2].Duplicate != "outer" || roots[5].Duplicate != "h1" || roots[6].Duplicate != "" {
		t.Fatalf("roots = %+v", roots)
	}
	for path, want := range map[string]string{
		filepath.Join(outer, "a.go"):         "outer/a.go",
		filepath.Join(inner, "go.mod"):       "inner/go.mod",
		filepath.Join(link, "mod", "go.mod"): "inner/go.mod",
		filepath.Join(base, "gone", "n.go"):  "gone/n.go",
		"ssh://me@other/srv/f":               "h3/f",
	} {
		if ref, ok := g.Match(path); !ok || ref.String() != want {
			t.Errorf("Match(%s) = %q %v, want %q", path, ref, ok, want)
		}
	}
	if ref, ok := g.Match(filepath.Join(base, "outer-not", "a")); ok {
		t.Errorf("sibling prefix matched %v", ref)
	}
}
