package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

func sectionsRepo(t *testing.T) (string, *App) {
	t.Helper()
	requireGit(t)

	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Code View Test")
	runGit(t, dir, "config", "user.email", "code-view@example.com")
	writeFile(t, dir, "main.go", "package a\n\nfunc One() {}\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "first version")
	writeFile(t, dir, "main.go", "package a\n\nfunc One() {}\n\nfunc Two() {}\n\ntype Box struct{}\n")
	runGit(t, dir, "commit", "-qam", "add Two and Box")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.openFile("main.go")

	return dir, app
}

func TestSideSectionsOutlineAndToggle(t *testing.T) {
	_, app := sectionsRepo(t)

	v := app.View()
	if !v.SideSecs.Show || v.SideSecs.OutlineOpen || v.SideSecs.OutlineCount != 3 || len(v.SideSecs.Outline) != 0 {
		t.Fatalf("collapsed sections = %+v", v.SideSecs)
	}

	before := app.treeCapacity()

	app.toggleSideSection("outline")

	v = app.View()
	if !v.SideSecs.OutlineOpen || len(v.SideSecs.Outline) != 3 || v.SideSecs.Outline[1].Name != "Two" {
		t.Fatalf("open outline = %+v", v.SideSecs)
	}

	if app.treeCapacity() >= before {
		t.Fatalf("tree capacity %d did not shrink for the open section (was %d)", app.treeCapacity(), before)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, ok := boxByID(app.Page().Boxes(), "sec-outline"); !ok {
		t.Fatal("outline header missing from the layout")
	}
}

func TestSideSectionsTimelineLoadsCommits(t *testing.T) {
	_, app := sectionsRepo(t)
	ctx := context.Background()

	app.toggleSideSection("timeline")
	_ = app.View() // starts the load

	deadline := time.Now().Add(5 * time.Second)

	for time.Now().Before(deadline) {
		app.pollTimeline(ctx)

		if len(app.View().SideSecs.Timeline) == 2 {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	rows := app.View().SideSecs.Timeline
	if len(rows) != 2 || rows[0].Subject != "add Two and Box" || rows[1].Subject != "first version" {
		t.Fatalf("timeline = %+v", rows)
	}

	// Clicking the newest commit opens its diff in Source Control.
	app.openTimelineCommit(ctx, rows[0].Hash)

	if app.mode != "changes" || app.diffSource != "branch" {
		t.Fatalf("mode=%q source=%q after opening a timeline commit", app.mode, app.diffSource)
	}

	// A save drops the cache so the next frame reloads it.
	app.invalidateBlame("main.go")

	if app.sideSec.timeline["main.go"] != nil {
		t.Fatal("save must invalidate the timeline")
	}
}

func TestParseTimelineSkipsMalformed(t *testing.T) {
	got := parseTimeline("abc\x00ab\x00subject\x00Ann\x002 days ago\nbroken line\n")
	if len(got) != 1 || got[0].Short != "ab" || !strings.Contains(got[0].When, "days") {
		t.Fatalf("parsed = %+v", got)
	}
}
