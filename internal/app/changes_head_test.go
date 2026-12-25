package app

import (
	"context"
	"fmt"
	"math"
	"testing"
)

// The Source Control header puts title and totals on one row and the working
// tree actions on a second, so neither wraps nor covers the other. Read-only
// views keep one row, and the list starts right below in both.
func TestChangesHeadRows(t *testing.T) {
	ctx := context.Background()

	for _, zoom := range []float64{1, 1.5} {
		app := newTestApp(t)
		app.setMode(ctx, "changes")
		app.changes.Files[0].Add, app.changes.Files[0].Del = 12345, 6789
		app.changes.Staged, app.changes.Unstaged = nil, nil

		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}

		check := func(tools bool) {
			t.Helper()

			app.refresh()
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			boxes := app.Page().Boxes()
			side, _ := boxByID(boxes, "sidebar")
			title, okTitle := boxByID(boxes, "history-working")
			stats, okStats := boxByID(boxes, "changes-stats")
			list, okList := boxByID(boxes, "changes-list")
			if !okTitle || !okStats || !okList {
				t.Fatalf("zoom %v: header boxes missing", zoom)
			}

			if title.H > 22*zoom {
				t.Errorf("zoom %v: title wrapped, height %v", zoom, title.H)
			}
			if stats.H > 22*zoom || title.X+title.W > stats.X || stats.X+stats.W > side.X+side.W {
				t.Errorf("zoom %v: stats %+v collide with title %+v or leave sidebar %+v", zoom, stats, title, side)
			}

			head := changesHeadH
			if tools {
				head = changesHeadToolsH
			}
			top := app.zx(windowControlTop) + app.zx(treeHeadH) + app.zx(head)
			if math.Abs(list.Y-float64(top)) > 1.5 {
				t.Errorf("zoom %v tools %v: list y = %v, want %d", zoom, tools, list.Y, top)
			}

			commit, ok := boxByID(boxes, "changes-commit")
			if ok != tools {
				t.Fatalf("zoom %v: commit button shown = %v, want %v", zoom, ok, tools)
			}
			if !tools {
				return
			}
			if commit.Y < stats.Y+stats.H || commit.Y+commit.H > list.Y {
				t.Errorf("zoom %v: commit %+v not between stats %+v and list y %v", zoom, commit, stats, list.Y)
			}
			for _, id := range []string{"changes-stage-all", "changes-discard-all"} {
				b, ok := boxByID(boxes, id)
				if !ok || b.X+b.W > side.X+side.W || b.Y < stats.Y+stats.H || b.Y+b.H > list.Y {
					t.Errorf("zoom %v: %s misplaced: %+v", zoom, id, b)
				}
			}
		}

		check(true)
		clickID(t, app, "commit-"+app.View().History.Commits[0].Short)
		check(false)
	}
}

// The multi-select bar sits between the header and the list, so the scroll
// rail and the visible rows have to make room for it.
func TestChangesSelectionBarShiftsRail(t *testing.T) {
	ctx := context.Background()

	for _, zoom := range []float64{1, 1.5} {
		app := newTestApp(t)
		app.setMode(ctx, "changes")
		app.changes.Files = nil
		app.changes.Staged = nil
		app.changes.Unstaged = nil
		for i := range 40 {
			app.changes.Unstaged = append(app.changes.Unstaged, changedFile{Path: fmt.Sprintf("dir/file%02d.go", i), Status: "M", Add: 1})
		}
		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}

		for _, selected := range []int{0, 2} {
			for i := range selected {
				app.selected[app.changes.Unstaged[i].Path] = true
			}
			app.refresh()
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			boxes := app.Page().Boxes()
			_, bar := boxByID(boxes, "changes-selection")
			list, okList := boxByID(boxes, "changes-list")
			rail, okRail := boxByID(boxes, "changes-scroll")
			if !okList || !okRail || bar != (selected > 1) {
				t.Fatalf("zoom %v selected %d: list %v rail %v bar %v", zoom, selected, okList, okRail, bar)
			}
			if math.Abs(rail.Y-list.Y) > 1.5 {
				t.Errorf("zoom %v selected %d: rail y = %v, list y = %v", zoom, selected, rail.Y, list.Y)
			}
		}
	}
}
