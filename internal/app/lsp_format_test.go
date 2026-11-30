package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

const fmtCaps = `{"textDocumentSync":1,"documentFormattingProvider":true,"documentRangeFormattingProvider":true}`

// fmtRig opens main.go with a formatting-capable fake server and enters edit
// mode with the caret on first.
func fmtRig(t *testing.T, text string, caps string) (*App, *featLSP, string) {
	t.Helper()

	app, fake, dir := featRig(t, map[string]string{"main.go": text}, func(f *featLSP) { f.caps = caps })
	placeCaretOn(t, app, "package")

	return app, fake, dir
}

// waitToast pumps the app loop until a toast with the substring shows.
func waitToast(t *testing.T, app *App, substr string) {
	t.Helper()

	pump(t, app, "toast "+substr, func() bool {
		return app.toast.Show && strings.Contains(app.toast.Title+" "+app.toast.Message, substr)
	})
}

const fmtMessy = "package a\nfunc  run( ) {\n}\n"

// fmtLineEdit replaces line n (0-based) whose current length is width with text.
func fmtLineEdit(n, width int, text string) string {
	b, _ := json.Marshal([]map[string]any{{
		"range": map[string]any{
			"start": map[string]any{"line": n, "character": 0},
			"end":   map[string]any{"line": n, "character": width},
		},
		"newText": text,
	}})

	return string(b)
}

func TestLSPFormatDocumentAppliesAsOneUndo(t *testing.T) {
	app, fake, dir := fmtRig(t, fmtMessy, fmtCaps)
	fake.mu.Lock()
	fake.results["textDocument/formatting"] = fmtLineEdit(1, len("func  run( ) {"), "func run() {")
	fake.mu.Unlock()

	undoBefore := len(app.editUndo)

	if err := app.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "Formatted")

	if got := lineTextAt(app.edit.Text(), 1); got != "func run() {" {
		t.Fatalf("line = %q", got)
	}

	if !app.isDirty("main.go") {
		t.Fatal("the formatted buffer is not marked unsaved")
	}

	if got := diskText(t, dir, "main.go"); got != fmtMessy {
		t.Fatalf("formatting wrote to disk: %q", got)
	}

	if len(app.editUndo) != undoBefore+1 {
		t.Fatalf("undo points grew by %d, want 1", len(app.editUndo)-undoBefore)
	}

	if err := app.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := lineTextAt(app.edit.Text(), 1); got != "func  run( ) {" {
		t.Fatalf("undo restored %q", got)
	}

	// The request carried the file's indentation.
	reqs := fake.requests("textDocument/formatting")
	if len(reqs) != 1 {
		t.Fatalf("formatting requests = %d, want 1", len(reqs))
	}

	var params struct {
		Options struct {
			TabSize      int  `json:"tabSize"`
			InsertSpaces bool `json:"insertSpaces"`
		} `json:"options"`
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}

	if err := json.Unmarshal(reqs[0], &params); err != nil {
		t.Fatal(err)
	}

	if params.Options.TabSize == 0 || !strings.HasSuffix(params.TextDocument.URI, "main.go") {
		t.Fatalf("request params = %s", reqs[0])
	}
}

func TestLSPFormatSelectionSendsTheSelectedRange(t *testing.T) {
	app, fake, _ := fmtRig(t, "package a\nvar é = \"😀\"\nfunc  run( ) {\n}\n", fmtCaps)

	text := app.edit.Text()
	from := strings.Index(text, "func")
	to := strings.Index(text, "{\n}")

	app.editAnchor = len([]rune(text[:from]))
	app.editCaret = len([]rune(text[:to]))

	fake.mu.Lock()
	fake.results["textDocument/rangeFormatting"] = fmtLineEdit(2, len("func  run( ) "), "func run() ")
	fake.mu.Unlock()

	if err := app.formatWithLSP(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "Formatted")

	if got := lineTextAt(app.edit.Text(), 2); got != "func run() {" {
		t.Fatalf("line = %q", got)
	}

	if len(fake.requests("textDocument/formatting")) != 0 {
		t.Fatal("selection formatting asked for the whole document")
	}

	var params struct {
		Range struct {
			Start, End struct{ Line, Character int }
		} `json:"range"`
	}

	reqs := fake.requests("textDocument/rangeFormatting")
	if len(reqs) != 1 {
		t.Fatalf("rangeFormatting requests = %d", len(reqs))
	}

	if err := json.Unmarshal(reqs[0], &params); err != nil {
		t.Fatal(err)
	}

	if params.Range.Start.Line != 2 || params.Range.Start.Character != 0 ||
		params.Range.End.Line != 2 || params.Range.End.Character != len("func  run( ) ") {
		t.Fatalf("range = %+v, want line 2, columns 0 to %d", params.Range, len("func  run( ) "))
	}
}

func TestLSPFormatSelectionWithoutASelectionFormatsTheCaretLine(t *testing.T) {
	app, fake, _ := fmtRig(t, fmtMessy, fmtCaps)
	placeCaretOn(t, app, "run")

	if err := app.formatWithLSP(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "Already formatted")

	var params struct {
		Range struct {
			Start, End struct{ Line, Character int }
		} `json:"range"`
	}

	reqs := fake.requests("textDocument/rangeFormatting")
	if len(reqs) != 1 {
		t.Fatalf("rangeFormatting requests = %d", len(reqs))
	}

	if err := json.Unmarshal(reqs[0], &params); err != nil {
		t.Fatal(err)
	}

	if params.Range.Start.Line != 1 || params.Range.End.Line != 1 ||
		params.Range.Start.Character != 0 || params.Range.End.Character != len("func  run( ) {") {
		t.Fatalf("caret-line range = %+v", params.Range)
	}
}

func TestLSPFormatUnsupportedServer(t *testing.T) {
	// Document formatting only: a selection cannot be formatted.
	app, fake, _ := fmtRig(t, fmtMessy, `{"textDocumentSync":1,"documentFormattingProvider":true}`)

	if err := app.formatWithLSP(context.Background(), true); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "cannot format a selection")

	if len(fake.requests("textDocument/rangeFormatting")) != 0 {
		t.Fatal("a request was sent to a server that does not offer range formatting")
	}

	// No formatting at all.
	app2, fake2, _ := fmtRig(t, fmtMessy, `{"textDocumentSync":1}`)

	if err := app2.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app2, "does not support formatting")

	if len(fake2.requests("textDocument/formatting")) != 0 {
		t.Fatal("a request was sent to a server without formatting")
	}

	if app2.edit.Text() != fmtMessy {
		t.Fatal("the buffer changed")
	}
}

func TestLSPFormatAlreadyFormattedLeavesTheBufferAlone(t *testing.T) {
	app, fake, _ := fmtRig(t, fmtMessy, fmtCaps)
	fake.mu.Lock()
	fake.results["textDocument/formatting"] = `[]`
	fake.mu.Unlock()

	undoBefore := len(app.editUndo)

	if err := app.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "Already formatted")

	if app.edit.Text() != fmtMessy || len(app.editUndo) != undoBefore || app.isDirty("main.go") {
		t.Fatal("an empty answer changed the buffer, the undo stack, or the dirty flag")
	}
}

func TestLSPFormatServerErrorAndBadEdits(t *testing.T) {
	t.Run("server error", func(t *testing.T) {
		app, fake, _ := fmtRig(t, fmtMessy, fmtCaps)
		fake.mu.Lock()
		fake.errs["textDocument/formatting"] = "gofmt: syntax error"
		fake.mu.Unlock()

		if err := app.formatWithLSP(context.Background(), false); err != nil {
			t.Fatal(err)
		}

		waitToast(t, app, "syntax error")

		if app.toast.Kind != "error" || app.edit.Text() != fmtMessy {
			t.Fatalf("toast %+v, buffer changed %v", app.toast, app.edit.Text() != fmtMessy)
		}
	})

	t.Run("overlapping edits", func(t *testing.T) {
		app, fake, _ := fmtRig(t, fmtMessy, fmtCaps)
		fake.mu.Lock()
		fake.results["textDocument/formatting"] = `[
			{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":8}},"newText":"x"},
			{"range":{"start":{"line":1,"character":4},"end":{"line":1,"character":9}},"newText":"y"}]`
		fake.mu.Unlock()

		if err := app.formatWithLSP(context.Background(), false); err != nil {
			t.Fatal(err)
		}

		waitToast(t, app, "could not be applied")

		if app.edit.Text() != fmtMessy {
			t.Fatal("overlapping edits changed the buffer")
		}
	})
}

// A reply for text the user has since changed must not be applied: its
// positions would point at the wrong characters.
func TestLSPFormatDropsAReplyForStaleText(t *testing.T) {
	app, fake, _ := fmtRig(t, fmtMessy, fmtCaps)
	fake.mu.Lock()
	fake.results["textDocument/formatting"] = fmtLineEdit(1, len("func  run( ) {"), "func run() {")
	fake.mu.Unlock()

	if err := app.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	// Typing before the reply is handled makes the sent text stale.
	if err := app.onType(context.Background(), "Z"); err != nil {
		t.Fatal(err)
	}

	waitToast(t, app, "changed while formatting")

	if got := lineTextAt(app.edit.Text(), 1); got != "func  run( ) {" {
		t.Fatalf("a stale reply was applied: %q", got)
	}

	if !strings.Contains(app.edit.Text(), "Z") {
		t.Fatal("the user's typing was lost")
	}
}

func TestLSPFormatNeedsEditModeAndAServer(t *testing.T) {
	// Not editing.
	app, _, _ := featRig(t, map[string]string{"main.go": fmtMessy}, func(f *featLSP) { f.caps = fmtCaps })

	if err := app.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	if !app.toast.Show || !strings.Contains(app.toast.Message, "Ctrl+E") {
		t.Fatalf("toast = %+v", app.toast)
	}

	// No server for a plain-text file.
	dir := t.TempDir()
	writeFile(t, dir, "notes.txt", "hello\n")

	plain, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(plain.Close)

	if err := plain.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	plain.openFile("notes.txt")
	enterEditAtFirstLine(t, plain)

	if err := plain.formatWithLSP(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(plain.toast.Message, "No language server") {
		t.Fatalf("toast = %+v", plain.toast)
	}
}

func TestMapThroughChange(t *testing.T) {
	// Replace runes [4, 8) with 2 runes: delta -2.
	change := edit.Edit{Start: 4, End: 8, Text: "ab"}

	cases := []struct{ in, want int }{
		{0, 0}, {4, 4}, // before and at the start stay
		{5, 5}, {6, 6}, // inside: same distance, clamped to the new text
		{7, 6},           // clamped to the end of the 2-rune replacement
		{8, 6}, {20, 18}, // after: shifted by the length change
	}

	for _, c := range cases {
		if got := mapThroughChange(c.in, change, 2); got != c.want {
			t.Errorf("mapThroughChange(%d) = %d, want %d", c.in, got, c.want)
		}
	}

	// Growing replacement: offsets after the range move right.
	if got := mapThroughChange(10, edit.Edit{Start: 2, End: 4, Text: "xxxxx"}, 5); got != 13 {
		t.Errorf("after a growing change: %d, want 13", got)
	}
}

func TestLSPFormatCommandsAreInThePalette(t *testing.T) {
	names := map[string]bool{}
	for _, row := range lspCommandCatalog() {
		names[row.Name] = true
	}

	for _, want := range []string{"LSP: Format Document", "LSP: Format Selection"} {
		if !names[want] {
			t.Fatalf("palette is missing %q", want)
		}
	}
}
