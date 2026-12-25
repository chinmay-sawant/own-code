package app

import (
	"context"
	"math"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// A decoration that splits a line must not move text off its column, even when
// the split leaves a segment that is only blanks.
func TestDecorationKeepsBlankSegments(t *testing.T) {
	const line = "- [Keys](docs/keys.md),\t[Limits](docs/limits.md)"

	for _, wrap := range []bool{false, true} {
		app, _, _ := lspTestApp(t, map[string]string{"a.md": line + "\n"})
		app.openFile("a.md")
		app.wrap = wrap
		shown := expandTabs(line)
		app.lspm.diags["a.md"] = []lspDiag{
			{Line: 0, From: 2, To: 8, Severity: lsp.SeverityWarning},
			{Line: 0, From: strings.Index(shown, "[Limits"), To: len(shown), Severity: lsp.SeverityWarning},
		}
		app.refresh()

		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}

		box, ok := boxByID(app.Page().Boxes(), "clinetext-0")
		if !ok {
			t.Fatal("missing code line")
		}

		display := app.Page().Probe().Display()
		scale := display.PixelPerPoint
		if scale == 0 {
			scale = 96.0 / 72.0
		}

		advance := app.cellW("editor")
		painted := 0

		for _, op := range display.Ops {
			if op.Text == "" || math.Abs(op.Y*scale-(box.Y+box.H/2)) > box.H/2 || op.X*scale < box.X-1 {
				continue
			}

			col := int(math.Round((op.X*scale - box.X) / advance))
			if col < 0 || col+len([]rune(op.Text)) > len(shown) || shown[col:col+len(op.Text)] != op.Text {
				t.Errorf("wrap=%v: %q painted at column %d, want column %d", wrap, op.Text, col, strings.Index(shown, op.Text))
			}

			painted++
		}

		if painted < 3 {
			t.Fatalf("wrap=%v: only %d text runs on the line", wrap, painted)
		}
	}
}

// A bracket match splits the indent off the brace; the indent must survive.
func TestDecorationKeepsIndentBeforeBracket(t *testing.T) {
	const text = "package a\n\nfunc f() {\n    {\n    }\n}\n"

	app, _, _ := lspTestApp(t, map[string]string{"a.go": text})
	app.openFile("a.go")
	// Line 4, column 5 is the inner "{".
	if err := app.gotoLine(context.Background(), 4, 5); err != nil {
		t.Fatal(err)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	display := app.Page().Probe().Display()
	scale := display.PixelPerPoint
	if scale == 0 {
		scale = 96.0 / 72.0
	}

	start := math.Inf(1)

	for _, op := range display.Ops {
		if strings.HasPrefix(op.Text, "func") {
			start = op.X
		}
	}

	var cols []int

	for _, op := range display.Ops {
		if at := strings.IndexRune(op.Text, '}'); at >= 0 {
			cols = append(cols, at+int(math.Round((op.X-start)*scale/app.cellW("editor"))))
		}
	}

	// The inner brace, then the function's.
	if !slices.Equal(cols, []int{4, 0}) {
		t.Fatalf("braces painted at columns %v, want [4 0]", cols)
	}
}

// Word emphasis splits diff lines too, on the visible rows of a change view.
func TestDiffRowsKeepBlankSegments(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}

	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Code View Test")
	runGit(t, dir, "config", "user.email", "code-view@example.com")
	writeFile(t, dir, "a.txt", "value = compute[index] + other\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "a.txt", "value = compute [index] + other\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)
	app.ReloadChanges(context.Background(), false)
	// Emphasize the added space alone, which puts it in a segment of its own.
	for _, hunk := range app.changes.Files[0].Hunks {
		for i := range hunk.Lines {
			if line := &hunk.Lines[i]; line.Kind == '+' {
				line.Emph, line.EmphAt, line.EmphTo = true, strings.Index(line.Text, " ["), strings.Index(line.Text, "[")
			}
		}
	}

	app.mode = "changes"
	app.selectDiff("a.txt")
	clear(app.diffRowsCache) // the reload already built the rows
	app.rebuildDiffRows()
	app.wrap = false
	app.refresh()

	// The new side paints "value = compute", a blank, then the bracket.
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	display := app.Page().Probe().Display()
	scale := display.PixelPerPoint
	if scale == 0 {
		scale = 96.0 / 72.0
	}

	// Both sides start in the same column; the old line's run marks it.
	start, col := math.Inf(1), -1.0

	for _, op := range display.Ops {
		if strings.HasPrefix(op.Text, "value") {
			start = math.Min(start, op.X)
		}
	}

	for _, op := range display.Ops {
		if at := strings.Index(op.Text, "[index]"); at >= 0 && strings.Contains(op.Text[:at], " ") {
			col = float64(at) + (op.X-start)*scale/app.cellW("editor")
		} else if at == 0 && !strings.Contains(op.Text, "compute") {
			col = (op.X - start) * scale / app.cellW("editor")
		}
	}

	if math.Abs(col-16) > 0.5 {
		t.Errorf("new line's bracket painted at column %.1f, want 16", col)
	}
}
