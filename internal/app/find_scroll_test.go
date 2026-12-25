package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// findScrollApp opens a repo whose one file has "mark" on lines 0, 100, 200
// (far to the right) and 300, committed on main, edited on a branch and in the
// working tree.
func findScrollApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "long.txt", findScrollText("base"))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	runGit(t, dir, "switch", "-q", "-c", "side")
	writeFile(t, dir, "long.txt", findScrollText("side"))
	runGit(t, dir, "commit", "-q", "-am", "side")
	writeFile(t, dir, "long.txt", findScrollText("work"))

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.ReloadChanges(context.Background(), false)
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	return app, dir
}

// findScrollText differs between versions on line 0 and every 40th line, so a
// diff of two has hunks with hidden lines between them.
func findScrollText(version string) string {
	var b strings.Builder
	for i := range 400 {
		switch {
		case i == 200:
			fmt.Fprintf(&b, "%smark %s\n", strings.Repeat("-", 400), version)
		case i%100 == 0:
			fmt.Fprintf(&b, "mark %d %s\n", i, version)
		case i%40 == 0:
			fmt.Fprintf(&b, "line %d %s\n", i, version)
		default:
			fmt.Fprintf(&b, "line %d\n", i)
		}
	}

	return b.String()
}

func requireShown(t *testing.T, app *App, when string) {
	t.Helper()
	if len(app.findHits) == 0 || !app.hitShown(app.findHits[app.findIndex]) {
		t.Fatalf("%s: current match %d/%d is not on screen (scroll %d,%d)", when, app.findIndex, len(app.findHits), app.scrollY, app.scrollX)
	}
}

func currentText(app *App) string {
	if app.findDiff {
		return app.markOf(app.findHits[app.findIndex]).text
	}

	return app.activeDoc().Lines[app.findHits[app.findIndex].Line]
}

func TestFindTypingAnchorsAndScrolls(t *testing.T) {
	for _, diff := range []bool{false, true} {
		app, _ := findScrollApp(t)
		ctx := context.Background()
		app.wrap = false
		if diff {
			app.setMode(ctx, "changes")
			app.selectDiff("long.txt")
			// Open every hidden line.
			for range 20 {
				if err := app.onClick(ctx, ownframe.Box{Action: "diff-expand-all:0"}); err != nil {
					t.Fatal(err)
				}
			}
		} else {
			app.openFile("long.txt")
		}
		app.scrollTo(120 * app.zx(rowH))
		start := app.scrollY

		if err := app.openFind(ctx); err != nil {
			t.Fatal(err)
		}
		app.patchFindQuery(ctx, "mar")
		app.patchFindQuery(ctx, "mark")
		if !strings.Contains(currentText(app), "---mark") {
			t.Fatalf("diff=%v: current = %q, want the first match below the top", diff, currentText(app))
		}
		requireShown(t, app, "typed")
		if app.scrollY <= start || app.scrollX == 0 {
			t.Fatalf("diff=%v: scroll = %d,%d from %d", diff, app.scrollY, app.scrollX, start)
		}
		row, total := app.hitRow(app.findHits[app.findIndex])
		first, n := app.findWindow(total)
		if row-first < n/4 {
			t.Fatalf("diff=%v: match on row %d of %d, want about a third down", diff, row-first, n)
		}

		// Another query still starts from where the bar was opened, not from
		// the place the last one scrolled to.
		app.patchFindQuery(ctx, "line 1")
		if !strings.HasPrefix(currentText(app), "line 1") || app.findHits[app.findIndex].Line > 140 {
			t.Fatalf("diff=%v: the anchor crept, current = %q", diff, currentText(app))
		}
		app.patchFindQuery(ctx, "mark")

		// The same query again does not move, a longer one keeps the anchor.
		y := app.scrollY
		app.patchFindQuery(ctx, "mark ")
		app.toggleFindCase()
		if app.scrollY != y {
			t.Fatalf("diff=%v: editing the query moved the view %d -> %d", diff, y, app.scrollY)
		}

		// Enter goes to the next match, not past it.
		app.findStep(1)
		if diff {
			// The changed long line is in the diff twice: removed, added.
			requireShown(t, app, "added line")
			app.findStep(1)
		}
		if !strings.HasPrefix(currentText(app), "mark 300") {
			t.Fatalf("diff=%v: after Enter current = %q", diff, currentText(app))
		}
		requireShown(t, app, "stepped")
		if app.scrollX != 0 {
			t.Fatalf("diff=%v: scrollX = %d for a match at the line start", diff, app.scrollX)
		}

		// A match already on screen does not scroll.
		app.scrollTo(app.scrollY - app.zx(rowH))
		y = app.scrollY
		app.toggleFindCase()
		if app.scrollY != y {
			t.Fatalf("diff=%v: a visible match scrolled %d -> %d", diff, y, app.scrollY)
		}

		// After a manual scroll, typing starts from the new position.
		app.scrollTo(0)
		app.patchFindQuery(ctx, "mark")
		if !strings.HasPrefix(currentText(app), "mark 0") {
			t.Fatalf("diff=%v: after scrolling to the top current = %q", diff, currentText(app))
		}
		requireShown(t, app, "rescrolled")
	}
}

// Rows move when lines are expanded or the file reloads; the current match
// stays on the same text.
func TestFindDiffExpandReloadCommitBranch(t *testing.T) {
	app, dir := findScrollApp(t)
	ctx := context.Background()
	app.setMode(ctx, "changes")
	app.selectDiff("long.txt")
	findFor(t, app, "line 16")
	app.findStep(1)
	app.findStep(1)
	want, total := currentText(app), len(app.findHits)
	rowBefore := app.findHits[app.findIndex].Line

	for range 20 {
		if err := app.onClick(ctx, ownframe.Box{Action: "diff-expand-all:0"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(app.findHits) <= total || currentText(app) != want || app.findHits[app.findIndex].Line == rowBefore {
		t.Fatalf("expand: %d -> %d hits, current %q, want %q on a new row", total, len(app.findHits), currentText(app), want)
	}

	rowBefore = app.findHits[app.findIndex].Line
	writeFile(t, dir, "long.txt", "new first\nnew second\n"+findScrollText("work"))
	app.ReloadChanges(ctx, false)
	// A reload collapses the hidden lines again.
	for range 20 {
		if err := app.onClick(ctx, ownframe.Box{Action: "diff-expand-all:0"}); err != nil {
			t.Fatal(err)
		}
	}
	app.refresh()
	if !app.View().FindOpen || currentText(app) != want {
		t.Fatalf("reload: open=%v current %q, want %q", app.View().FindOpen, currentText(app), want)
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	clickID(t, app, "history-branch-changes")
	app.patchFindQuery(ctx, "mark")
	if view := app.View(); view.Diff.Source != "branch" || !view.FindOpen || view.FindTotal == 0 {
		t.Fatalf("branch: source=%q open=%v total=%d", view.Diff.Source, view.FindOpen, view.FindTotal)
	}

	app.selectCommitFile(ctx, app.commits.Commits[0].Hash, "long.txt")
	waitForCommitPatch(t, app)
	app.patchFindQuery(ctx, "side")
	view := app.View()
	if view.Diff.Source != "commit" || !view.FindOpen || view.FindTotal == 0 || markedText(view.Diff.Rows, "find-cur") == "" {
		t.Fatalf("commit: source=%q open=%v total=%d note=%q", view.Diff.Source, view.FindOpen, view.FindTotal, view.Diff.Note)
	}
}
