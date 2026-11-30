package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

const saveFmtMessy = "package a\nfunc  run( ) {\n}\n"

// saveFmtRig opens main.go against a fake server, with the opt-in set as asked.
func saveFmtRig(t *testing.T, caps string, optIn bool, setup ...func(*featLSP)) (*App, *featLSP, string) {
	t.Helper()

	setups := append([]func(*featLSP){func(f *featLSP) { f.caps = caps }}, setup...)

	app, fake, dir := featRig(t, map[string]string{"main.go": saveFmtMessy}, setups...)
	placeCaretOn(t, app, "package")

	app.settings.Format = &formatSettings{LSP: optIn}

	return app, fake, dir
}

func setResult(f *featLSP, method, raw string) {
	f.mu.Lock()
	f.results[method] = raw
	f.mu.Unlock()
}

func TestFormatOnSaveAsksTheLanguageServerFirst(t *testing.T) {
	app, fake, dir := saveFmtRig(t, fmtCaps, true)
	// A change gofmt would never make, so the saved text proves whose it is.
	setResult(fake, "textDocument/formatting", fmtLineEdit(1, len("func  run( ) {"), "func RUN() {"))

	app.saveEdit()

	if got := diskText(t, dir, "main.go"); !strings.Contains(got, "func RUN() {") || strings.Contains(got, "func  run") {
		t.Fatalf("saved text = %q, want the language server's formatting", got)
	}

	if n := len(fake.requests("textDocument/formatting")); n != 1 {
		t.Fatalf("formatting requests = %d, want 1", n)
	}

	if app.isDirty("main.go") {
		t.Fatal("the file is still dirty after saving")
	}
}

func TestFormatOnSaveLSPIsOptIn(t *testing.T) {
	app, fake, dir := saveFmtRig(t, fmtCaps, false)
	setResult(fake, "textDocument/formatting", fmtLineEdit(1, len("func  run( ) {"), "func RUN() {"))

	app.saveEdit()

	if n := len(fake.requests("textDocument/formatting")); n != 0 {
		t.Fatalf("the server was asked %d times without the opt-in", n)
	}

	// The external formatter (gofmt) did its usual job.
	if got := diskText(t, dir, "main.go"); strings.Contains(got, "RUN") || strings.Contains(got, "func  run") {
		t.Fatalf("saved text = %q, want gofmt's", got)
	}
}

func TestFormatOnSaveFallsBackWhenTheServerCannotFormat(t *testing.T) {
	t.Run("no capability", func(t *testing.T) {
		app, fake, dir := saveFmtRig(t, `{"textDocumentSync":1}`, true)

		app.saveEdit()

		if n := len(fake.requests("textDocument/formatting")); n != 0 {
			t.Fatalf("a request went to a server without formatting: %d", n)
		}

		if got := diskText(t, dir, "main.go"); strings.Contains(got, "func  run") {
			t.Fatalf("no fallback formatting: %q", got)
		}
	})

	t.Run("server error", func(t *testing.T) {
		app, fake, dir := saveFmtRig(t, fmtCaps, true, func(f *featLSP) {
			f.errs["textDocument/formatting"] = "formatter crashed"
		})

		app.saveEdit()

		if n := len(fake.requests("textDocument/formatting")); n != 1 {
			t.Fatalf("formatting requests = %d, want 1", n)
		}

		if got := diskText(t, dir, "main.go"); strings.Contains(got, "func  run") {
			t.Fatalf("no fallback formatting after an error: %q", got)
		}
	})

	t.Run("edits that cannot be applied", func(t *testing.T) {
		app, fake, dir := saveFmtRig(t, fmtCaps, true)
		setResult(fake, "textDocument/formatting", `[
			{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":8}},"newText":"x"},
			{"range":{"start":{"line":1,"character":4},"end":{"line":1,"character":9}},"newText":"y"}]`)

		app.saveEdit()

		got := diskText(t, dir, "main.go")
		if strings.Contains(got, "x") && strings.Contains(got, "y") && !strings.Contains(got, "func") {
			t.Fatalf("overlapping edits were applied: %q", got)
		}

		if strings.Contains(got, "func  run") {
			t.Fatalf("no fallback formatting after bad edits: %q", got)
		}
	})
}

// The whole point of the bounded wait: a server that never answers must not
// stop the save.
func TestFormatOnSaveDoesNotWaitForeverOnAHungServer(t *testing.T) {
	old := lspSaveFormatTimeout
	lspSaveFormatTimeout = 150 * time.Millisecond

	t.Cleanup(func() { lspSaveFormatTimeout = old })

	app, fake, dir := saveFmtRig(t, fmtCaps, true, func(f *featLSP) {
		f.hang["textDocument/formatting"] = true
	})

	start := time.Now()
	app.saveEdit()
	took := time.Since(start)

	if took > 3*time.Second {
		t.Fatalf("the save took %v with a hung server", took)
	}

	if n := len(fake.requests("textDocument/formatting")); n != 1 {
		t.Fatalf("formatting requests = %d, want 1", n)
	}

	// Saved, and the external formatter covered for the server.
	got := diskText(t, dir, "main.go")
	if strings.Contains(got, "func  run") {
		t.Fatalf("the file was saved unformatted: %q", got)
	}

	if app.isDirty("main.go") {
		t.Fatal("the save did not complete")
	}
}

// "Already formatted" is an answer: the external formatter must not then
// overrule the server.
func TestFormatOnSaveTrustsAnAlreadyFormattedAnswer(t *testing.T) {
	app, fake, dir := saveFmtRig(t, fmtCaps, true)
	setResult(fake, "textDocument/formatting", `[]`)

	app.saveEdit()

	if got := diskText(t, dir, "main.go"); got != saveFmtMessy {
		t.Fatalf("saved text = %q, want it untouched (gofmt must not run after the server said it is formatted)", got)
	}
}

func TestFormatOnSaveOffSkipsTheServerToo(t *testing.T) {
	app, fake, dir := saveFmtRig(t, fmtCaps, true)
	off := false
	app.settings.Format.OnSave = &off

	setResult(fake, "textDocument/formatting", fmtLineEdit(1, len("func  run( ) {"), "func RUN() {"))

	app.saveEdit()

	if n := len(fake.requests("textDocument/formatting")); n != 0 {
		t.Fatalf("the server was asked %d times with format on save off", n)
	}

	if got := diskText(t, dir, "main.go"); got != saveFmtMessy {
		t.Fatalf("saved text = %q, want it untouched", got)
	}
}

func TestFormatOnSaveKeepsTheCaretOnItsLine(t *testing.T) {
	app, fake, _ := saveFmtRig(t, fmtCaps, true)
	setResult(fake, "textDocument/formatting", fmtLineEdit(1, len("func  run( ) {"), "func RUN() {"))

	placeCaretOn(t, app, "}")

	line, _ := offsetLineCol(app.edit.Text(), app.editCaret)

	app.saveEdit()

	if after, _ := offsetLineCol(app.edit.Text(), app.editCaret); after != line {
		t.Fatalf("the caret moved from line %d to %d", line, after)
	}
}

func TestToggleFormatOnSaveViaLSP(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()

	if app.settings.Format != nil && app.settings.Format.LSP {
		t.Fatal("the opt-in starts on")
	}

	handled, err := app.runLSPPaletteCommand(ctx, paletteCmdLSPFormatSave)
	if !handled || err != nil {
		t.Fatalf("handled %v err %v", handled, err)
	}

	if app.settings.Format == nil || !app.settings.Format.LSP {
		t.Fatal("the command did not turn the opt-in on")
	}

	if _, err := app.runLSPPaletteCommand(ctx, paletteCmdLSPFormatSave); err != nil {
		t.Fatal(err)
	}

	if app.settings.Format.LSP {
		t.Fatal("the command did not turn it off again")
	}

	found := false

	for _, row := range lspCommandCatalog() {
		found = found || row.Name == "LSP: Toggle Format on Save via Language Server"
	}

	if !found {
		t.Fatal("the palette lacks the command")
	}
}

func TestFormatSettingsKeepTheLSPOptIn(t *testing.T) {
	got := (&formatSettings{LSP: true}).sanitize()
	if got == nil || !got.LSP {
		t.Fatalf("sanitize dropped the opt-in: %+v", got)
	}
}
