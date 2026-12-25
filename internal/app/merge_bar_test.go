package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/merge"
)

func TestMergeBarDropsWholeItems(t *testing.T) {
	const name = "token_refresh_handler_configuration.go"
	open := mergeBarInput{Name: name, Dir: "internal/services/auth", Note: "The result text is the source of truth.", Index: 1, Total: 3}
	done := open
	done.Total, done.Index = 0, 0

	for _, c := range []struct {
		width int
		in    mergeBarInput
		want  mergeHidden
	}{
		{1400, open, mergeHidden{}},
		{786, open, mergeHidden{Note: true, Short: true}},
		{543, open, mergeHidden{Note: true, Short: true, Status: true, Stage: true}},
		{397, open, mergeHidden{Note: true, Short: true, Status: true, Stage: true, ShortCount: true}},
		{220, open, mergeHidden{Note: true, Short: true, Status: true, Stage: true, ShortCount: true, Compare: true, Edit: true, Save: true, Tight: true}},
		{1400, done, mergeHidden{}},
		{397, done, mergeHidden{Note: true, Arrows: true, Short: true, Status: true}},
		{220, done, mergeHidden{Note: true, Arrows: true, Short: true, Status: true, Compare: true, Edit: true, Save: true, Tight: true}},
	} {
		got := mergeBar(c.width, 1, c.in)
		if got.Hide != c.want {
			t.Errorf("width %d total %d: %+v, want %+v", c.width, c.in.Total, got.Hide, c.want)
		}

		if len([]rune(got.Name)) < barNameMin {
			t.Errorf("width %d: name %q is too short", c.width, got.Name)
		}
	}
}

// The merge header and button rows must hold their buttons side by side
// inside the pane, at every size and zoom.
func TestMergeRowsDoNotOverlap(t *testing.T) {
	ctx := context.Background()
	long := "internal/services/authentication/providers/oauth_token_refresh_handler_configuration.go"
	line := strings.Repeat("a very long line ", 20)
	dir := mergeConflictRepo(t, long, "base\n", "ours "+line+"\n", "theirs "+line+"\n")
	app := newMergeTestApp(t, dir)
	app.openMergeConflict(ctx, long)

	rows := [][]string{
		{"merge-status", "merge-path", "merge-count", "merge-prev", "merge-next", "merge-compare", "merge-save", "merge-stage", "merge-edit", "merge-note"},
		{"merge-ours-0", "merge-theirs-0", "merge-both-0", "merge-compare-0"},
		{"merge-save-footer", "merge-stage-footer", "merge-edit-footer"},
	}
	check := func(state string) {
		for _, size := range [][2]int{{1500, 900}, {1100, 800}, {860, 700}, {minWidth, minHeight}} {
			for _, zoom := range []float64{1, 1.46, 2} {
				app.Page().SetSize(size[0], size[1])

				if err := app.setZoom(ctx, zoom); err != nil {
					t.Fatal(err)
				}

				app.refresh()

				if err := app.Page().Redraw(ctx); err != nil {
					t.Fatal(err)
				}

				pane, ok := app.Page().BoxByID("crumbs")
				if !ok {
					t.Fatalf("%s %v z%v: no crumbs", state, size, zoom)
				}

				// A pane under its own floor runs off the window.
				edge := min(pane.X+pane.W, float64(size[0]))
				if edge-pane.X < float64(app.zx(paneMinWidth)) {
					continue
				}

				for _, ids := range rows {
					right := pane.X
					for _, id := range ids {
						box, ok := app.Page().BoxByID(id)
						if !ok {
							continue
						}

						if box.X < right-1 {
							t.Errorf("%s %v z%v: %s at %.0f overlaps what ends at %.0f", state, size, zoom, id, box.X, right)
						}

						if box.X+box.W > edge+1 {
							t.Errorf("%s %v z%v: %s ends at %.0f, past %.0f", state, size, zoom, id, box.X+box.W, edge)
						}

						right = box.X + box.W
					}
				}

				for _, id := range []string{"merge-path", "merge-count"} {
					if _, ok := app.Page().BoxByID(id); !ok {
						t.Errorf("%s %v z%v: no %s", state, size, zoom, id)
					}
				}

				// Source lines are cut with an ellipsis, not at the edge.
				for _, row := range app.View().Merge.Rows {
					if strings.HasSuffix(row.Text, "line ") {
						t.Errorf("%s %v z%v: line kept whole", state, size, zoom)
					}
				}
			}
		}
	}

	check("open")

	if _, ok := app.Page().BoxByID("merge-ours-0"); !ok {
		t.Fatal("no accept button was drawn")
	}

	app.mergeAccept(merge.Ours, 0)
	check("resolved")
}

// The last row keeps Save and Edit Result when the header drops them.
func TestMergeLastRowAlwaysPresent(t *testing.T) {
	app := newMergeTestApp(t, textConflictRepo(t))
	app.openMergeConflict(context.Background(), mergeTestPath)

	rows := app.mergeRowModels()
	if last := rows[len(rows)-1]; last.Kind != mergeRowAction || last.Conflict != -1 {
		t.Fatalf("last row = %+v", last)
	}
}

func TestWrapMergeNotes(t *testing.T) {
	rows := wrapMergeNotes([]mergeRow{
		{Kind: mergeRowMeta, Label: "Note", Text: "one two three four five six"},
		{Kind: mergeRowSide, Text: "one two three four five six"},
	}, 12)

	var got []string
	for _, row := range rows {
		got = append(got, row.Label+"|"+row.Text)
	}

	want := "Note| |one two |three four |five six |one two three four five six"
	if s := strings.Join(got, " "); s != want {
		t.Fatalf("rows = %q, want %q", s, want)
	}
}
