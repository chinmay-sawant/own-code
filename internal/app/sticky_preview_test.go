package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// longMarkdownApp opens a Markdown file with nested headings and plenty of
// body, so the preview can scroll deep into a section.
func longMarkdownApp(t *testing.T) *App {
	t.Helper()

	dir := t.TempDir()

	var b strings.Builder

	b.WriteString("# Guide\n\n")

	for s := 1; s <= 4; s++ {
		fmt.Fprintf(&b, "## Section %d\n\n", s)

		for sub := 1; sub <= 2; sub++ {
			fmt.Fprintf(&b, "### Part %d.%d\n\n", s, sub)

			for p := 0; p < 12; p++ {
				fmt.Fprintf(&b, "Paragraph %d of part %d.%d.\n\n", p, s, sub)
			}
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "guide.md"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.Page().SetSize(1100, 700)

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	app.openFile("guide.md")
	app.togglePreview()

	if !app.View().Preview {
		t.Fatal("preview did not open")
	}

	return app
}

func stickyNames(rows []stickyRow) []string {
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}

	return names
}

func TestStickyShowsMarkdownHeadingsInPreview(t *testing.T) {
	app := longMarkdownApp(t)
	ctx := context.Background()

	if got := app.View().Sticky; len(got) != 0 {
		t.Fatalf("top of file pins %v, want nothing", stickyNames(got))
	}

	doc := app.activeDoc()
	line := outlineLineOf(t, app, "guide.md", "Part 2.2")
	row := previewRowOfLine(doc, line)

	if row < 0 {
		t.Fatalf("no preview row for line %d", line)
	}

	// Four rows past the heading: its parents pin above the body.
	app.scrollTo((row + 4) * app.zx(rowH))

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	view := app.View()
	names := stickyNames(view.Sticky)

	if len(names) != 3 || !strings.Contains(names[0], "Guide") || !strings.Contains(names[1], "Section 2") || !strings.Contains(names[2], "Part 2.2") {
		t.Fatalf("pinned = %v, want Guide > Section 2 > Part 2.2", names)
	}

	// The rows shift down by the pinned block, so the pane stays full.
	if want := len(view.Sticky) * app.zx(rowH); view.TrackTop != want {
		t.Fatalf("TrackTop = %d, want %d", view.TrackTop, want)
	}

	if _, ok := boxByID(app.Page().Boxes(), "code-sticky"); !ok {
		t.Fatal("pinned block not painted in preview")
	}

	// Clicking a pinned heading scrolls the preview to it.
	clickID(t, app, fmt.Sprintf("sticky-%d", view.Sticky[1].Line))

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	target := previewRowOfLine(doc, view.Sticky[1].Line)
	if got := app.scrollY / app.zx(rowH); got != target {
		t.Fatalf("click scrolled to row %d, want %d", got, target)
	}

	// Switching the toggle off hides them in the preview too.
	app.toggleStickyScroll()

	if len(app.View().Sticky) != 0 {
		t.Fatal("pinned headings stayed after the toggle")
	}
}

func TestStickyPreviewSplitPane(t *testing.T) {
	app := longMarkdownApp(t)
	app.togglePreview()
	app.toggleSplit()
	app.openFileIn(1, "guide.md")
	app.setFocusGroup(1)
	app.togglePreview()

	doc := app.groupDoc(1)
	line := outlineLineOf(t, app, "guide.md", "Part 3.1")
	app.scrollGroupTo(1, (previewRowOfLine(doc, line)+3)*app.zx(rowH))

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if names := stickyNames(app.View().Second.Sticky); len(names) != 3 || !strings.Contains(names[2], "Part 3.1") {
		t.Fatalf("second pane pins %v", names)
	}
}
