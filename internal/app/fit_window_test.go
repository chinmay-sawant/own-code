package app

import (
	"context"
	"fmt"
	"math"
	"testing"
)

var fitCases = []struct {
	zoom   float64
	height int
}{{1, 900}, {1.61, 900}, {1, 600}, {1.61, 600}}

func fitApp(t *testing.T, zoom float64, height int) *App {
	t.Helper()
	ctx := context.Background()
	app := newTestApp(t)
	app.Page().SetSize(1500, height)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.setZoom(ctx, zoom); err != nil {
		t.Fatal(err)
	}

	return app
}

func redrawFit(t *testing.T, app *App) {
	t.Helper()
	for range 2 {
		app.refresh()
		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

// The search panel stays inside the window, footer included, and the wheel end
// of the list shows the last hit whole.
func TestSearchPanelFitsWindow(t *testing.T) {
	for _, tc := range fitCases {
		for _, replace := range []string{"", "other"} {
			name := fmt.Sprintf("zoom %v height %d replace %q", tc.zoom, tc.height, replace)
			app := fitApp(t, tc.zoom, tc.height)
			app.searchOpen = true
			app.searchQuery, app.searchReplace = "x", replace
			for i := range 30 {
				app.searchHits = append(app.searchHits, workspaceHit{Path: fmt.Sprintf("f%02d.go", i/2), Line: i + 1, Col: 1, Match: "x"})
			}
			redrawFit(t, app)

			check := func(last string) {
				t.Helper()
				boxes := app.Page().Boxes()
				panel, ok := boxByID(boxes, "search-panel")
				button, okButton := boxByID(boxes, "search-replace-all")
				if !ok || !okButton || panel.Y+panel.H > float64(tc.height) || button.Y+button.H > float64(tc.height) {
					t.Errorf("%s: panel %v+%v, button %v+%v", name, panel.Y, panel.H, button.Y, button.H)
				}
				results, _ := boxByID(boxes, "search-results")
				row, ok := boxByID(boxes, last)
				if !ok || row.Y+row.H > results.Y+results.H+0.5 {
					t.Errorf("%s: %s shown=%v bottom %v, list bottom %v", name, last, ok, row.Y+row.H, results.Y+results.H)
				}
			}
			rows := app.View().Search.Rows
			check(fmt.Sprintf("search-hit-%d", rows[len(rows)-1].Index))

			app.scrollSearchTo(1000)
			redrawFit(t, app)
			check("search-hit-29")

			app.searchStep(1) // wraps to the first hit
			app.searchStep(-1)
			redrawFit(t, app)
			check("search-hit-29")
		}
	}
}

// Scrolled to the end, the last changed file is whole above the divider, under
// every section heading and pinned conflict row.
func TestLastChangeClearsDivider(t *testing.T) {
	ctx := context.Background()

	for _, tc := range fitCases {
		// The footer only shows when the diff has a note.
		for _, note := range []string{"", "sample"} {
			conflicts := min(len(note), 1)
			name := fmt.Sprintf("zoom %v height %d conflicts %d note %q", tc.zoom, tc.height, conflicts, note)
			app := fitApp(t, tc.zoom, tc.height)
			app.setMode(ctx, "changes")
			app.changes.Staged = []changedFile{{Path: "a/staged.go", Status: "M"}}
			app.changes.Unstaged, app.changes.Conflicts = nil, nil
			app.changes.Note = note
			for i := range 30 {
				app.changes.Unstaged = append(app.changes.Unstaged, changedFile{Path: fmt.Sprintf("dir/file%02d.go", i), Status: "M"})
			}
			for i := range conflicts {
				app.changes.Conflicts = append(app.changes.Conflicts, changedFile{Path: fmt.Sprintf("c/%d.go", i), Status: "U"})
			}
			// Partially staged files make Files shorter than the two lists.
			app.changes.Files = app.changes.Unstaged
			redrawFit(t, app)
			app.scrollChanges(1000)
			redrawFit(t, app)

			boxes := app.Page().Boxes()
			last, ok := boxByID(boxes, "wrap-dir/file29.go")
			divider, okDivider := boxByID(boxes, "history-divider")
			if !ok || !okDivider || last.Y+last.H > divider.Y+0.5 {
				t.Errorf("%s: last row shown=%v ends %v, divider %v", name, ok, last.Y+last.H, divider.Y)
			}
			// Go's row count has to fill the list, not leave room for a row.
			if tc.height == 900 && divider.Y-(last.Y+last.H) >= float64(app.zx(changeRowH)) {
				t.Errorf("%s: gap below the last row %v", name, divider.Y-(last.Y+last.H))
			}
			pane, _ := boxByID(boxes, "history-pane")
			if math.Abs(pane.Y-float64(app.historyPaneTop())) > 3 {
				t.Errorf("%s: history pane at %v, Go says %d", name, pane.Y, app.historyPaneTop())
			}
		}
	}
}
