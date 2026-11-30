package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDecodeEncodeRoundTrip(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE, 'h', 0, 'i', 0, '\r', 0, '\n', 0, 0xE9, 0, '\r', 0, '\n', 0}
	cases := []struct {
		name string
		raw  []byte
		text string
		enc  string
		eol  string
	}{
		{"utf8", []byte("a\nb\n"), "a\nb\n", encUTF8, eolLF},
		{"utf8 crlf", []byte("a\r\nb\r\n"), "a\nb\n", encUTF8, eolCRLF},
		{"utf8 bom", append([]byte{0xEF, 0xBB, 0xBF}, "a\r\n"...), "a\n", encUTF8BOM, eolCRLF},
		{"utf16 le bom", utf16le, "hi\né\n", encUTF16LEBOM, eolCRLF},
		{"utf16 be bom", []byte{0xFE, 0xFF, 0, 'o', 0, 'k', 0, '\n'}, "ok\n", encUTF16BEBOM, eolLF},
		{"utf16 le no bom", []byte{'o', 0, 'k', 0, '!', 0, '\n', 0}, "ok!\n", encUTF16LE, eolLF},
		{"latin1", []byte{'c', 'a', 'f', 0xE9, '\n'}, "café\n", encLatin1, eolLF},
		{"old mac", []byte("a\rb\r"), "a\nb\n", encUTF8, eolCR},
	}

	for _, c := range cases {
		text, enc, eol, ok := decodeText(c.raw)
		if !ok || text != c.text || enc != c.enc || eol != c.eol {
			t.Errorf("%s: decode = %q %s %s %v", c.name, text, enc, eol, ok)

			continue
		}

		back, err := encodeText(text, enc, eol)
		if err != nil || !bytes.Equal(back, c.raw) {
			t.Errorf("%s: round trip = %v %v, want %v", c.name, back, err, c.raw)
		}
	}

	if _, _, _, ok := decodeText([]byte{1, 0, 0, 0, 2, 0xFF, 0, 0, 7}); ok {
		t.Error("binary data must not decode as text")
	}

	if _, err := encodeText("中", encLatin1, eolLF); err == nil {
		t.Error("Latin-1 must refuse characters it cannot hold")
	}
}

func saveFormatApp(t *testing.T, name string, raw []byte) (string, *App) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.openFile(name)

	return dir, app
}

func editAndSave(t *testing.T, app *App, text string) {
	t.Helper()

	ctx := context.Background()
	app.toggleEdit()

	if err := app.onSelectAll(ctx); err != nil {
		t.Fatal(err)
	}

	if err := app.onPaste(ctx, text); err != nil {
		t.Fatal(err)
	}

	app.saveEdit()
}

func TestSavePreservesEncodingAndEOL(t *testing.T) {
	for _, c := range []struct {
		name string
		raw  []byte
		text string
		want []byte
	}{
		{"crlf.txt", []byte("one\r\ntwo\r\n"), "one\nTWO\n", []byte("one\r\nTWO\r\n")},
		{"bom.txt", append([]byte{0xEF, 0xBB, 0xBF}, "x\n"...), "y\n", append([]byte{0xEF, 0xBB, 0xBF}, "y\n"...)},
		{"u16.txt", []byte{0xFF, 0xFE, 'a', 0, '\n', 0}, "b\n", []byte{0xFF, 0xFE, 'b', 0, '\n', 0}},
		{"latin.txt", []byte{'c', 0xE9, '\n'}, "dé\n", []byte{'d', 0xE9, '\n'}},
	} {
		dir, app := saveFormatApp(t, c.name, c.raw)

		if doc := app.docs[c.name]; doc == nil || len(doc.Lines) == 0 {
			t.Fatalf("%s: not decoded as text: %+v", c.name, doc)
		}

		editAndSave(t, app, c.text)

		got, err := os.ReadFile(filepath.Join(dir, c.name)) //nolint:gosec // t.TempDir fixture
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("%s: saved %v (%v), want %v", c.name, got, err, c.want)
		}
	}
}

func TestStatusBarShowsEncodingAndEOL(t *testing.T) {
	_, app := saveFormatApp(t, "w.txt", []byte("a\r\nb\r\n"))

	if v := app.View(); v.Encoding != encUTF8 || v.EOL != eolCRLF {
		t.Fatalf("status = %q %q", v.Encoding, v.EOL)
	}
}

func TestConvertEncodingAndEOLOnSave(t *testing.T) {
	dir, app := saveFormatApp(t, "c.txt", []byte("café\n"))
	ctx := context.Background()

	app.setFileFormat(ctx, encLatin1, "")
	app.setFileFormat(ctx, "", eolCRLF)

	if !app.dirty["c.txt"] {
		t.Fatal("conversion must mark the file unsaved")
	}

	if !app.savePath("c.txt") {
		t.Fatal("save failed")
	}

	got, _ := os.ReadFile(filepath.Join(dir, "c.txt")) //nolint:gosec // t.TempDir fixture
	if !bytes.Equal(got, []byte{'c', 'a', 'f', 0xE9, '\r', '\n'}) {
		t.Fatalf("converted file = %v", got)
	}

	// A character Latin-1 cannot hold blocks the conversion.
	dir2, app2 := saveFormatApp(t, "z.txt", []byte("中\n"))
	app2.setFileFormat(ctx, encLatin1, "")

	if app2.dirty["z.txt"] || app2.toast.Kind != "error" {
		t.Fatalf("dirty=%v toast=%+v", app2.dirty["z.txt"], app2.toast)
	}

	if raw, _ := os.ReadFile(filepath.Join(dir2, "z.txt")); !bytes.Equal(raw, []byte("中\n")) { //nolint:gosec // t.TempDir fixture
		t.Fatalf("file changed: %v", raw)
	}
}
