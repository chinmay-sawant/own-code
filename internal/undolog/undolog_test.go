package undolog

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

func rec(start, end int, text string) Record {
	return Record{Apply: edit.Edit{Start: start, End: end, Text: text}}
}

func sample() History {
	multi := rec(0, 2, "é😀")
	multi.Caret, multi.Anchor = 2, 1
	multi.Cursors = edit.CursorSet{Selections: []edit.TextSelection{{Anchor: 0, Caret: 0}, {Anchor: 2, Caret: 1}}, Primary: 1}
	multi.Format = &Format{Encoding: "utf-8", EOL: "crlf"}
	return History{
		Path: "a/b.go", TextDigest: Digest("ab\n"), SavedDigest: Digest("x\n"), DraftGeneration: 7,
		Undo: []Record{rec(0, 1, ""), multi}, Redo: []Record{rec(2, 2, "c")},
	}
}

func TestRoundTripAndPrivacy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "undo")
	s, want := New(dir), sample()
	if err := want.Verify("ab\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Load(want.Path)
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %+v %v %v", got, ok, err)
	}
	for name, mode := range map[string]os.FileMode{dir: 0o700, s.name(want.Path): 0o600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: %v %v", name, info.Mode(), err)
		}
	}

	if err := s.Rename(want.Path, "c.go"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(want.Path); ok {
		t.Fatal("old entry remains")
	}
	if got, ok, _ := s.Load("c.go"); !ok || len(got.Undo) != 2 {
		t.Fatal("renamed entry missing")
	}
	// Renaming a file without history drops what the target held.
	if err := s.Rename("none", "c.go"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load("c.go"); ok {
		t.Fatal("stale target remains")
	}

	_ = s.Save(want)
	if err := s.Save(History{Path: want.Path}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(want.Path); ok {
		t.Fatal("empty stacks kept the entry")
	}
	_ = s.Save(want)
	if err := s.Purge(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("after purge: %v", left)
	}
}

func TestVerifyRejects(t *testing.T) {
	cursors := func(primary int, at ...int) Record {
		r := rec(0, 0, "")
		r.Cursors.Primary = primary
		for _, p := range at {
			r.Cursors.Selections = append(r.Cursors.Selections, edit.TextSelection{Anchor: p, Caret: p})
		}
		return r
	}
	caret := rec(0, 0, "")
	caret.Caret = 4
	for name, r := range map[string]Record{
		"past end": rec(0, 4, ""), "reversed": rec(2, 1, ""), "negative": rec(-1, 0, ""),
		"caret": caret, "utf8": rec(0, 0, "\xff"), "primary": cursors(2, 0, 1),
		"unsorted": cursors(0, 2, 1), "duplicate": cursors(0, 1, 1), "out of range": cursors(0, 0, 9),
	} {
		for _, h := range []History{{Undo: []Record{r}}, {Redo: []Record{r}}} {
			h.TextDigest = Digest("ab\n")
			if h.Verify("ab\n") == nil {
				t.Errorf("%s accepted", name)
			}
		}
	}
	// Ranges are checked against the text each earlier step produced.
	h := History{TextDigest: Digest("ab"), Undo: []Record{rec(0, 2, ""), rec(0, 2, "")}}
	if h.Verify("ab") == nil {
		t.Error("second step accepted")
	}
	if sample().Verify("other") == nil {
		t.Error("wrong text accepted")
	}
}

func TestTrim(t *testing.T) {
	s := New(t.TempDir())
	s.MaxFileBytes = 600
	text := func(c string) Record { return rec(0, 0, strings.Repeat(c, 100)) }
	h := History{Path: "f", Undo: []Record{text("a"), text("b"), text("c"), text("d")}, Redo: []Record{text("e")}}
	if err := s.Save(h); err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.Load("f")
	if want := h.Undo[1:]; !reflect.DeepEqual(got.Undo, want) || !reflect.DeepEqual(got.Redo, h.Redo) {
		t.Fatalf("kept %d undo, %d redo", len(got.Undo), len(got.Redo))
	}

	// A record over the whole budget cuts its stack there; the other survives.
	huge := rec(0, 0, strings.Repeat("x", 1000))
	h.Undo = []Record{text("a"), huge}
	if err := s.Save(h); err != nil {
		t.Fatal(err)
	}
	if got, _, _ = s.Load("f"); len(got.Undo) != 0 || len(got.Redo) != 1 {
		t.Fatalf("kept %d undo, %d redo", len(got.Undo), len(got.Redo))
	}
	h.Redo = nil
	if err := s.Save(h); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Load("f"); ok || err != nil {
		t.Fatal("oversized history kept", err)
	}
}

func TestTotalBudget(t *testing.T) {
	s := New(t.TempDir())
	s.MaxTotalBytes = 500
	for i, path := range []string{"one", "two", "three"} {
		if err := s.Save(History{Path: path, Undo: []Record{rec(0, 0, strings.Repeat("x", 100))}}); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		_ = os.Chtimes(s.name(path), at, at)
	}
	for path, want := range map[string]bool{"one": false, "two": true, "three": true} {
		if _, ok, _ := s.Load(path); ok != want {
			t.Errorf("%s present = %v", path, ok)
		}
	}
}

func TestDamagedAndUnknown(t *testing.T) {
	s, h := New(t.TempDir()), sample()
	if err := s.Save(h); err != nil {
		t.Fatal(err)
	}
	name := s.name(h.Path)
	data, _ := os.ReadFile(name)
	for i := range data {
		if _, err := decode(data[:i]); err == nil {
			t.Fatalf("truncation at %d accepted", i)
		}
	}
	flipped := append([]byte(nil), data...)
	flipped[len(data)/2] ^= 1
	if _, err := decode(flipped); err == nil {
		t.Fatal("bit flip accepted")
	}
	// Another file's entry under this name.
	_ = os.WriteFile(s.name("other"), data, 0o600)
	if _, ok, err := s.Load("other"); ok || err == nil {
		t.Fatal("wrong file accepted")
	}

	data[len(magic)] = version + 1
	_ = os.WriteFile(name, data, 0o600)
	s.MaxTotalBytes = 300
	if _, ok, err := s.Load(h.Path); ok || !errors.Is(err, ErrVersion) {
		t.Fatal(ok, err)
	}
	for _, err := range []error{s.Save(h), s.Save(History{Path: h.Path}), s.Rename(h.Path, "next")} {
		if !errors.Is(err, ErrVersion) {
			t.Fatal(err)
		}
	}
	if err := s.Save(History{Path: "new", Undo: h.Undo[:1]}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(name); string(after) != string(data) {
		t.Fatal("unknown version changed")
	}
}

// FuzzDecode drives the body parser and replay directly, so inputs are not all
// stopped by the checksum.
func FuzzDecode(f *testing.F) {
	data, err := encode(sample(), 1<<20)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data[headerSize:len(data)-sha256.Size], "ab\n")
	f.Fuzz(func(t *testing.T, body []byte, text string) {
		if len(body) > 1<<12 || len(text) > 1<<12 {
			return
		}
		_, _ = decode(body)
		h, err := decodeBody(body)
		if err != nil {
			return
		}
		h.TextDigest = Digest(text)
		_ = h.Verify(text)
		if _, err := encode(h, 1<<20); err != nil {
			t.Fatal(err)
		}
	})
}
