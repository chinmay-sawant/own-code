package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTimelineRowsStayOnOneLine(t *testing.T) {
	dir, app := sectionsRepo(t)
	ctx := context.Background()

	writeFile(t, dir, "main.go", "package main\n\nfunc Three() {}\n")
	runGit(t, dir, "commit", "-qam", strings.Repeat("a long commit subject ", 6))
	app.toggleSideSection("timeline")

	for deadline := time.Now().Add(5 * time.Second); len(app.View().SideSecs.Timeline) < 3; {
		if time.Now().After(deadline) {
			t.Fatal("the timeline did not load")
		}

		app.pollTimeline(ctx)
		time.Sleep(10 * time.Millisecond)
	}

	app.refresh()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Every piece of the long subject must sit on one baseline: a second line
	// lands on the next commit's row.
	baselines := map[float64]bool{}

	for i := range app.Page().Probe().Display().Ops {
		if op := &app.Page().Probe().Display().Ops[i]; strings.Contains(op.Text, "long commit") {
			baselines[op.Y] = true
		}
	}

	if len(baselines) != 1 {
		t.Fatalf("the long subject painted on %d lines, want 1", len(baselines))
	}
}

func TestMarkdownSymbolKindUsesHeadingLevel(t *testing.T) {
	lines := []string{"# Title", "### Deep", "Underlined", "---"}

	for _, c := range []struct {
		line, depth int
		want        string
	}{{0, 0, "h1"}, {1, 1, "h3"}, {2, 1, "h2"}, {99, 0, "h1"}} {
		if got := markdownSymbolKind(lines, c.line, c.depth); got != c.want {
			t.Errorf("line %d depth %d = %q, want %q", c.line, c.depth, got, c.want)
		}
	}
}

func TestBreadcrumbKeepsFoldersThatFit(t *testing.T) {
	crumbs := func() []breadcrumbSegment {
		return []breadcrumbSegment{{Name: "internal"}, {Name: "app"}, {Name: "terminal.go", Active: true}}
	}
	app := &App{}

	wide := crumbs()
	fitCrumbNames(wide, app.crumbRowBudget(1180, 1500, fileCrumbRightWidePx, fileCrumbRightNarrowPx), "terminal.go")

	if wide[0].Name != "internal" {
		t.Errorf("folder cut to %q in a wide pane", wide[0].Name)
	}

	narrow := crumbs()
	fitCrumbNames(narrow, app.crumbRowBudget(500, 900, fileCrumbRightWidePx, fileCrumbRightNarrowPx), "terminal.go")

	if narrow[0].Name == "internal" || narrow[2].Name != "terminal.go" {
		t.Errorf("narrow pane = %q, want a cut folder and the whole file name", fmt.Sprint(narrow))
	}

	app.zoom = 2
	if got, full := app.crumbRowBudget(1180, 1500, 400, 320), (&App{}).crumbRowBudget(1180, 1500, 400, 320); got >= full/2 {
		t.Errorf("budget at 200%% = %d, at 100%% = %d", got, full)
	}
}

func TestDefaultBranchNoteDoesNotCompareWithItself(t *testing.T) {
	dir, _ := historyRepo(t)

	changes, err := loadBranchChanges(context.Background(), dir, "refs/heads/main", "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(changes.Note, "main is the default branch") {
		t.Fatalf("note = %q", changes.Note)
	}
}

func TestHeadingOnTheTopRowIsNotPinned(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/server.go")
	line := outlineLineOf(t, app, "backend/server.go", "checks")

	pinned := func() bool {
		for _, row := range app.View().Sticky {
			if row.Line == line {
				return true
			}
		}

		return false
	}

	scrollGroupToLine(t, app, 0, line)

	if pinned() {
		t.Error("a header on the top row is pinned over itself")
	}

	scrollGroupToLine(t, app, 0, line+1)

	if !pinned() {
		t.Error("a header that scrolled out is not pinned")
	}
}

func TestSecondPaneButtonsDrawIcons(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/server.go")
	app.toggleSplit()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	display := app.Page().Probe().Display()
	scale := display.PixelPerPoint

	if scale == 0 {
		scale = 96.0 / 72.0
	}

	for _, id := range []string{"pane-left", "split-close"} {
		box, ok := app.Page().BoxByID(id)
		if !ok {
			t.Fatalf("%s is missing", id)
		}

		for i := range display.Ops {
			op := &display.Ops[i]
			if op.Text != "" && op.X*scale >= box.X && op.X*scale < box.X+box.W && op.Y*scale >= box.Y && op.Y*scale < box.Y+box.H {
				t.Errorf("%s draws the letter %q instead of an icon", id, op.Text)
			}
		}
	}
}
