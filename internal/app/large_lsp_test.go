package app

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// largeGo returns a Go file of exactly size bytes (size >= 64), short lines,
// with a unique last token.
func largeGo(size int) string {
	const head, tail = "package big\n", "// last_token\n"

	var b strings.Builder

	b.WriteString(head)

	line := "// " + strings.Repeat("p", 96) + "\n"
	for b.Len()+len(line)+len(tail)+4 <= size {
		b.WriteString(line)
	}

	b.WriteString("//" + strings.Repeat("q", size-b.Len()-len(tail)-3) + "\n")
	b.WriteString(tail)

	return b.String()
}

func largeLines(n int) string { return "package big\n" + strings.Repeat("//\n", n-2) + "// z\n" }

func largeTicks(app *App, n int) {
	for range n {
		_ = app.tickWatch(context.Background())
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLargeLSPEligibilityEdges(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"512k+1.go", largeGo(maxFileBytes + 1), true},
		{"4m-1.go", largeGo(maxEditableBytes - 1), true},
		{"4m.go", largeGo(maxEditableBytes), true},
		{"4m+1.go", largeGo(maxEditableBytes + 1), false},
		{"lines-1.go", largeLines(maxEditableLines - 1), true},
		{"lines.go", largeLines(maxEditableLines), true},
		{"lines+1.go", largeLines(maxEditableLines + 1), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, fake, _ := lspTestApp(t, map[string]string{tc.name: tc.text})
			app.openFile(tc.name)

			if !tc.want {
				largeTicks(app, 20)

				if fake.count("textDocument/didOpen") != 0 {
					t.Fatal("over-limit file was synced")
				}

				return
			}

			pump(t, app, "didOpen", func() bool { return largeOpens(fake) == 1 })

			fake.mu.Lock()
			defer fake.mu.Unlock()

			if got := fake.opens[0].Text; got != tc.text {
				t.Fatalf("didOpen sent %d bytes, want %d", len(got), len(tc.text))
			}
		})
	}
}

func largeOpens(f *fakeLSP) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.opens)
}

func largeChanges(f *fakeLSP) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.changes)
}

// Growth past the limit closes the document and says so without stopping the
// edit; shrinking reopens it, with a newer version and no tab reopen.
func TestLargeLSPSizeTransitions(t *testing.T) {
	small := largeGo(maxEditableBytes - 4)
	app, fake, _ := lspTestApp(t, map[string]string{"a.go": "// bad\n" + small[:len(small)-7]})
	app.openFile("a.go")
	pump(t, app, "diagnostics", func() bool { return len(app.lspm.diags["a.go"]) == 1 })

	app.toggleEdit()
	base := app.edit.Text()
	app.edit.SetText(base + strings.Repeat("x", 200))
	app.commitEditBuffer()
	pump(t, app, "didClose", func() bool { return fake.count("textDocument/didClose") == 1 })

	if len(app.lspm.diags["a.go"]) != 0 {
		t.Fatal("stale diagnostics kept")
	}

	if !app.toast.Show || !strings.Contains(app.toast.Message, "Editing still works") || !app.editing {
		t.Fatalf("no explanation: %+v editing=%v", app.toast, app.editing)
	}

	// A late, unversioned batch for the closed document must not come back.
	ld := app.lspm.docs["a.go"]
	if ld == nil || !ld.oversize {
		t.Fatal("not marked oversize")
	}

	app.edit.SetText(base[:len(base)-100] + "// back\n")
	app.commitEditBuffer()
	pump(t, app, "reopen", func() bool { return largeOpens(fake) == 2 })

	fake.mu.Lock()
	defer fake.mu.Unlock()

	if first, second := fake.opens[0].Version, fake.opens[1].Version; second <= first {
		t.Fatalf("reopen version %d after %d", second, first)
	}

	if !strings.HasSuffix(fake.opens[1].Text, "// back\n") {
		t.Fatal("reopened with old text")
	}
}

// A request flushes a pending edit; the next incremental change must be
// computed against that flushed text, or the server copy is corrupted.
func TestLargeLSPFlushKeepsIncrementalBase(t *testing.T) {
	app, fake, _ := lspTestApp(t, map[string]string{"a.go": largeGo(maxFileBytes * 2)})
	fake.syncKind = lsp.SyncIncremental
	app.openFile("a.go")
	pump(t, app, "didOpen", func() bool { return largeOpens(fake) == 1 })
	app.toggleEdit()

	app.edit.SetText("// one\n" + app.edit.Text())
	app.commitEditBuffer()

	if m, _ := app.syncedDoc("a.go"); m == nil {
		t.Fatal("not synced")
	}

	app.edit.SetText(app.edit.Text() + "// two\n")
	app.commitEditBuffer()
	pump(t, app, "two changes", func() bool { return largeChanges(fake) == 2 })

	want := app.edit.Text()

	fake.mu.Lock()
	defer fake.mu.Unlock()

	if got := fake.docs[fake.opens[0].URI]; got != want || fake.ranges[1] == nil {
		t.Fatalf("server text differs: %d bytes, want %d", len(got), len(want))
	}
}

// 4 MB that JSON-escapes to many times its size stays inside the transport
// limit, and a column after surrogate pairs at the end converts to UTF-16.
func TestLargeLSPEscapedAndUTF16(t *testing.T) {
	const tail = "// 😀😀 name\n"

	line := "// " + strings.Repeat("<&>\x01", 24) + "\n"
	text := "package big\n" + strings.Repeat(line, (maxEditableBytes-64)/len(line)) + tail

	app, fake, _ := lspTestApp(t, map[string]string{"a.go": text})
	fake.hoverDelay = 100 * time.Millisecond
	app.openFile("a.go")
	pump(t, app, "didOpen", func() bool { return largeOpens(fake) == 1 })

	fake.mu.Lock()
	sent := fake.opens[0].Text
	fake.mu.Unlock()

	if sent != text {
		t.Fatalf("didOpen text differs: %d bytes, want %d", len(sent), len(text))
	}

	col := len([]rune("// 😀😀 "))
	lineNo := strings.Count(text, "\n") - 1

	if !app.requestLSPDefinition("a.go", "name", lineNo, col, "textDocument/definition", "Go to definition", false) {
		t.Fatal("request not sent")
	}

	pump(t, app, "definition", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()

		return len(fake.defs) == 1
	})

	fake.mu.Lock()
	defer fake.mu.Unlock()

	want := len(utf16.Encode([]rune("// 😀😀 ")))
	if got := fake.defs[0].Position; got.Line != lineNo || got.Character != want {
		t.Fatalf("position %+v, want line %d col %d", got, lineNo, want)
	}
}

func TestLargeLSPServerLimitExplained(t *testing.T) {
	app, _, _ := lspTestApp(t, map[string]string{"a.go": largeGo(maxFileBytes * 2)})
	app.openFile("a.go")
	pump(t, app, "open", func() bool { return app.lspm.docs["a.go"] != nil })

	srv := app.lspm.docs["a.go"].server
	pump(t, app, "sent", func() bool { return srv.sentDoc(app.lspm.docs["a.go"].uri) != nil })
	app.clearToast()

	// Unsupported capability is not a size limit.
	srv.explainFailure(srv.sentDoc(app.lspm.docs["a.go"].uri), &lsp.ResponseError{Code: -32601, Message: "no"})
	largeTicks(app, 3)

	if app.toast.Show {
		t.Fatalf("toast for unsupported: %+v", app.toast)
	}

	srv.onNotify("window/showMessage", []byte(`{"type":2,"message":"File is too large to analyze."}`))
	pump(t, app, "toast", func() bool { return app.toast.Show })

	msg := app.toast.Message
	if app.toggleEdit(); !app.editing || !strings.Contains(msg, "too large to analyze") {
		t.Fatalf("toast %+v editing %v", app.toast, app.editing)
	}
}

func TestLargeLSPBlame(t *testing.T) {
	dir, _ := historyRepo(t)
	writeFile(t, dir, "big.txt", largeGo(maxEditableBytes))
	writeFile(t, dir, "many.txt", strings.Repeat("y\n", maxEditableLines))
	writeFile(t, dir, "over.txt", strings.Repeat("y\n", maxEditableLines+1))

	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "big"}} {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}

	for _, name := range []string{"big.txt", "many.txt"} {
		app, _ := openBlameFile(t, dir, name)
		if note := app.blameSkipNote(app.docs[name]); note != "" {
			t.Fatalf("%s: %s", name, note)
		}

		start := time.Now()
		lines, err := loadBlame(context.Background(), dir, name)
		if err != nil {
			t.Fatal(err)
		}

		t.Logf("blame %s: %d lines in %v", name, len(lines), time.Since(start))
	}

	app, _ := openBlameFile(t, dir, "over.txt")
	if note := app.blameSkipNote(app.docs["over.txt"]); !strings.Contains(note, "100000 lines") {
		t.Fatalf("over note = %q", note)
	}
}

// Measurement only: outline and formatting costs at the top of the range.
func TestLargeLSPMeasureOutlineAndFormat(t *testing.T) {
	for name, text := range map[string]string{
		"4MB comments": largeGo(maxEditableBytes - 1024),
		"100k funcs":   "package big\n" + strings.Repeat("func f() {}\n", maxEditableLines-1),
	} {
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")

		start := time.Now()
		rows := outline(langGo, lines)
		t.Logf("outline %s: %d rows in %v", name, len(rows), time.Since(start))

		start = time.Now()
		full := outlineFull(langGo, lines)
		t.Logf("outlineFull %s: %d rows in %v", name, len(full), time.Since(start))

		if _, err := exec.LookPath("gofmt"); err != nil {
			continue
		}

		start = time.Now()
		_, ok := runFormatter(context.Background(), formatterSpec{Command: "gofmt"}, t.TempDir(), "a.go", text)
		t.Logf("gofmt %s: ok=%v in %v", name, ok, time.Since(start))

		if !ok {
			t.Fatalf("gofmt failed on %s", name)
		}
	}

	over := largeGo(maxEditableBytes + 1)
	if _, ok := runFormatter(context.Background(), formatterSpec{Command: "gofmt"}, t.TempDir(), "a.go", over); ok {
		t.Fatal("formatted past the limit")
	}
}
