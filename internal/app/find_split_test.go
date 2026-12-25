package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// splitFindApp opens a split with a.txt in the first pane and b.txt, which has
// tabs and CRLF endings, in the focused second pane.
func splitFindApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "a.txt", splitFindText("left", "\n"))
	writeFile(t, dir, "b.txt", splitFindText("right", "\r\n"))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	app.openFile("a.txt")
	app.toggleSplit()
	app.openFile("b.txt")
	app.wrap = false
	app.refresh()

	return app, dir
}

// splitFindText has "mark" on lines 0, 100, 200 (far to the right) and 300,
// behind tabs.
func splitFindText(side, eol string) string {
	var b strings.Builder
	for i := range 400 {
		switch {
		case i == 200:
			fmt.Fprintf(&b, "\t%smark %s%s", strings.Repeat("-", 300), side, eol)
		case i%100 == 0:
			fmt.Fprintf(&b, "\t\tmark\t%d mark %s%s", i, side, eol)
		default:
			fmt.Fprintf(&b, "\tline %d%s", i, eol)
		}
	}

	return b.String()
}

// hitText is the text of the match segments in rows, "[x]" for the current one.
func hitText(rows []codeRow) string {
	var out []string
	for _, row := range rows {
		for _, seg := range row.Segments {
			switch {
			case strings.Contains(seg.Class, "find-cur"):
				out = append(out, "["+seg.Text+"]")
			case strings.Contains(seg.Class, "find-hit"):
				out = append(out, seg.Text)
			}
		}
	}

	return strings.Join(out, " ")
}

func startFind(t *testing.T, app *App, query string) {
	t.Helper()
	if err := app.openFind(context.Background()); err != nil {
		t.Fatal(err)
	}
	app.findQuery = query
	app.research()
	app.refresh()
}

func TestFindSplitMarksAndScrollsFocusedPane(t *testing.T) {
	app, _ := splitFindApp(t)
	startFind(t, app, "mark")

	v := app.View()
	if got := hitText(v.Rows); got != "" {
		t.Fatalf("first pane is marked: %q", got)
	}
	if got := hitText(v.Second.Rows); got != "[mark] mark" {
		t.Fatalf("second pane marks = %q", got)
	}
	if v.FindFirst || !v.Second.Find || len(app.findHits) != 7 {
		t.Fatalf("bar: first=%v second=%v total=%d", v.FindFirst, v.Second.Find, len(app.findHits))
	}
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	bar, ok := findBoxID(app.Page().Boxes(), "findbar")
	pane, ok2 := findBoxID(app.Page().Boxes(), "editor-window-2")
	if !ok || !ok2 || bar.X < pane.X || bar.X+bar.W > pane.X+pane.W {
		t.Fatalf("find bar %v is not inside the second pane %v", bar, pane)
	}

	// Step to the far-right match: only the second pane moves, both ways.
	for range 4 {
		app.findStep(1)
	}
	if app.findHits[app.findIndex].Line != 200 {
		t.Fatalf("current match on line %d", app.findHits[app.findIndex].Line)
	}
	if app.scrollGroup[1] == 0 || app.scrollXGrp[1] == 0 {
		t.Fatalf("second pane did not scroll: %d,%d", app.scrollGroup[1], app.scrollXGrp[1])
	}
	if app.scrollGroup[0] != 0 || app.scrollXGrp[0] != 0 {
		t.Fatalf("first pane scrolled: %d,%d", app.scrollGroup[0], app.scrollXGrp[0])
	}
	requireShown(t, app, "step")
	if got := hitText(app.View().Second.Rows); got != "[mark]" {
		t.Fatalf("second pane after step = %q", got)
	}
	app.findStep(-1)
	requireShown(t, app, "step back")

	// Focus moves: the bar re-indexes the first pane's file and takes its marks.
	y1, x1 := app.scrollGroup[1], app.scrollXGrp[1]
	app.setFocusGroup(0)
	v = app.View()
	if !app.findOpen || app.findPath != "a.txt" || !v.FindFirst || v.Second.Find {
		t.Fatalf("after focus switch: open=%v path=%q first=%v second=%v", app.findOpen, app.findPath, v.FindFirst, v.Second.Find)
	}
	if got := hitText(v.Second.Rows); got != "" {
		t.Fatalf("stale marks in the second pane: %q", got)
	}
	if got := hitText(v.Rows); got != "[mark] mark" {
		t.Fatalf("first pane marks = %q", got)
	}
	for range 4 {
		app.findStep(1)
	}
	requireShown(t, app, "first pane")
	if app.scrollGroup[1] != y1 || app.scrollXGrp[1] != x1 {
		t.Fatalf("second pane moved: %d,%d, was %d,%d", app.scrollGroup[1], app.scrollXGrp[1], y1, x1)
	}

	// The same file in both panes marks the focused one only.
	// The sideways offset stays with the pane across a tab switch.
	app.scrollXGrp[0] = 0
	app.openFile("b.txt")
	app.refresh()
	v = app.View()
	if hitText(v.Rows) == "" || hitText(v.Second.Rows) != "" {
		t.Fatalf("same file: first %q, second %q", hitText(v.Rows), hitText(v.Second.Rows))
	}

	// Moving between two views of one file takes the match on screen there.
	app.scrollXGrp[1] = 0
	app.scrollGroupTo(1, 295*app.zx(rowH))
	app.setFocusGroup(1)
	if hit := app.findHits[app.findIndex]; hit.Line != 300 {
		t.Fatalf("same file, second pane: current match on line %d", hit.Line)
	}
	v = app.View()
	if hitText(v.Rows) != "" || hitText(v.Second.Rows) != "[mark] mark" {
		t.Fatalf("same file, second pane: first %q, second %q", hitText(v.Rows), hitText(v.Second.Rows))
	}
}

func TestFindSplitReplaceSecondPane(t *testing.T) {
	ctx := context.Background()
	for _, all := range []bool{false, true} {
		app, dir := splitFindApp(t)
		if err := app.openReplace(ctx); err != nil {
			t.Fatal(err)
		}
		startFind(t, app, "mark")
		app.replaceQuery = "DONE"

		want := splitFindText("right", "\r\n")
		if all {
			if err := app.replaceAllInFile(ctx); err != nil {
				t.Fatal(err)
			}
			want = strings.ReplaceAll(want, "mark", "DONE")
		} else {
			// The second match, the later one on the first line.
			app.findStep(1)
			if err := app.replaceOne(ctx); err != nil {
				t.Fatal(err)
			}
			want = strings.Replace(want, "0 mark right", "0 DONE right", 1)
		}
		app.saveDirtyActive()

		for name, expect := range map[string]string{"a.txt": splitFindText("left", "\n"), "b.txt": want} {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != expect {
				t.Fatalf("all=%v: %s differs: got %q", all, name, got[:min(len(got), 200)])
			}
		}
	}
}

func TestFindGridThirdPane(t *testing.T) {
	app, _ := splitFindApp(t)
	app.setPaneCount(4)
	app.setFocusGroup(2)
	app.openFileIn(2, "b.txt")
	app.wrap = false
	app.refresh()
	startFind(t, app, "mark")
	for range 4 {
		app.findStep(1)
	}

	v := app.View()
	pane := v.ExtraPanes[0]
	if app.findPath != "b.txt" || !pane.Find || v.FindFirst || v.Second.Find {
		t.Fatalf("path=%q bar third=%v first=%v second=%v", app.findPath, pane.Find, v.FindFirst, v.Second.Find)
	}
	if got := hitText(pane.Rows); got != "[mark]" || hitText(v.Rows)+hitText(v.Second.Rows)+hitText(v.ExtraPanes[1].Rows) != "" {
		t.Fatalf("third pane marks = %q", got)
	}
	g := app.group(2)
	if g.ScrollY == 0 || g.ScrollX == 0 || app.scrollGroup != [2]int{} || app.scrollXGrp != [2]int{} || app.group(3).ScrollX != 0 {
		t.Fatalf("scroll: third %d,%d others %v %v", g.ScrollY, g.ScrollX, app.scrollGroup, app.scrollXGrp)
	}

	// A pane with nothing open has no header for the bar.
	app.group(3).Tabs = nil
	app.setFocusGroup(3)
	if app.findOpen {
		t.Fatal("find bar stayed open on an empty pane")
	}
}

func TestFileBarNarrowFind(t *testing.T) {
	for _, c := range []struct {
		width         int
		replace, path bool
	}{{300, false, true}, {300, true, true}, {500, false, false}, {500, true, true}, {600, true, true}, {700, true, false}} {
		in := fileBarInput{Name: "main.go", Lang: "Go", Find: true, Replace: c.replace}
		hide := fileBar(c.width, 1, in).Hide
		if hide.Path != c.path || hide.Toggles != (c.replace && c.width < findPathW) {
			t.Errorf("width %d replace %v: path hidden = %v, toggles %v", c.width, c.replace, hide.Path, hide.Toggles)
		}
	}
}
