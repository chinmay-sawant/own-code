package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestDiffBarDropsWholeItems(t *testing.T) {
	in := diffBarInput{Name: "loop.go", Dir: "internal/agent", Add: 19, Del: 6, Hunks: 4, CanEdit: true}
	// Widths are the pane's divided by the zoom: 1183 and 397 are the editor
	// of a 1500 px window at 100 percent and at about 146 percent.
	for _, c := range []struct {
		width int
		zoom  float64
		want  barHidden
		dir   string
	}{
		{1183, 1, barHidden{}, "internal/agent"},
		{1183, 2, barHidden{Meta: true}, "internal/agent"},
		{543, 1, barHidden{Meta: true}, "internal/ag…"},
		{397, 1, barHidden{Meta: true, Refresh: true, Edit: true}, ""},
		{543, 2, barHidden{Meta: true, Refresh: true, Edit: true, Stats: true, Status: true, Wrap: true}, ""},
		{220, 1, barHidden{Meta: true, Refresh: true, Edit: true, Stats: true, Status: true, Wrap: true, Tight: true}, ""},
		{150, 1, barHidden{Meta: true, Refresh: true, Edit: true, Stats: true, Status: true, Wrap: true, Tight: true, Seg: true}, ""},
	} {
		got := diffBar(int(float64(c.width)/c.zoom), 1, in)
		if got.Hide != c.want || got.Dir != c.dir {
			t.Errorf("width %d zoom %v: hide %+v dir %q, want %+v %q", c.width, c.zoom, got.Hide, got.Dir, c.want, c.dir)
		}

		if got.Name != "loop.go" && len([]rune(got.Name)) < barNameMin {
			t.Errorf("width %d zoom %v: name %q is too short", c.width, c.zoom, got.Name)
		}
	}

	long := diffBar(220, 1, diffBarInput{Name: "opencode_agent_e2e_test.go", Add: 1, Del: 1, Hunks: 1})
	if !strings.HasSuffix(long.Name, "…") || len([]rune(long.Name)) < barNameMin || long.Hide.Seg || long.Hide.Arrows {
		t.Errorf("long name at 220: %q, %+v", long.Name, long.Hide)
	}
}

// The header rows must hold their items side by side inside the pane at every
// size and zoom.
func TestToolbarRowsDoNotOverlap(t *testing.T) {
	ctx := context.Background()
	dir, _ := historyRepo(t)
	long := "some/quite/long/nested/folders/a_very_long_component_filename.go"
	writeFile(t, dir, long, "package a\n\nvar x = 1\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "a commit with a subject that is much longer than the pane could ever hold at once")
	writeFile(t, dir, long, "package a\n\nvar x = 2\n")

	// The diff's items, the file view's and the second pane's, left to right.
	diff := []string{"crumb-commit", "crumb-subject", "commit-copy-message", "commit-copy-id", "diff-path", "diff-status", "diff-stats", "diff-seg", "hunk-prev", "hunk-next", "diff-wrap-toggle", "diff-edit", "crumb-refresh", "crumb-hunks"}
	file := []string{"crumb-status", "crumb-lang", "crumb-path", "preview-toggle", "wrap-toggle", "blame-toggle", "copy-path", "copy-file", "crumb-meta"}
	second := []string{"crumb-status-2", "crumb-lang-2", "crumb-path-2", "crumb-meta-2"}

	for _, mode := range []string{"working", "commit", "file", "split"} {
		app, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}

		app.ReloadChanges(ctx, false)

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		switch mode {
		case "working", "commit":
			if err := app.onClick(ctx, ownframe.Box{Action: "mode-changes"}); err != nil {
				t.Fatal(err)
			}

			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			if mode == "commit" {
				clickID(t, app, "commit-"+app.View().History.Commits[0].Short)
				waitForCommitPatch(t, app)
			}
		default:
			app.openFile(long)

			if mode == "split" {
				if err := app.onClick(ctx, ownframe.Box{Action: "split-toggle"}); err != nil {
					t.Fatal(err)
				}
			}
		}

		for _, size := range [][2]int{{1500, 900}, {1100, 800}, {860, 700}, {minWidth, minHeight}} {
			for _, zoom := range []float64{1, 1.25, 1.46, 2} {
				app.Page().SetSize(size[0], size[1])

				if err := app.setZoom(ctx, zoom); err != nil {
					t.Fatal(err)
				}

				if err := app.Page().Redraw(ctx); err != nil {
					t.Fatal(err)
				}

				rows := map[string][]string{"crumbs": diff}
				if mode == "file" || mode == "split" {
					rows = map[string][]string{"crumbs": file}
				}

				if mode == "split" {
					rows["crumbs-2"] = second
				}

				boxes := app.Page().Boxes()
				for row, ids := range rows {
					pane, ok := boxByID(boxes, row)
					if !ok {
						t.Fatalf("%s %v z%v: no %s", mode, size, zoom, row)
					}

					// A pane under its own floor runs off the window, and
					// nothing fits there.
					edge := min(pane.X+pane.W, float64(size[0]))
					if edge-pane.X < float64(app.zx(paneMinWidth)) {
						continue
					}

					right, found := pane.X, 0
					for _, id := range ids {
						box, ok := boxByID(boxes, id)
						if !ok {
							continue
						}

						found++

						if box.X < right-1 {
							t.Errorf("%s %v z%v: %s at %.0f overlaps what ends at %.0f", mode, size, zoom, id, box.X, right)
						}

						if box.X+box.W > edge+1 {
							t.Errorf("%s %v z%v: %s ends at %.0f, past %.0f", mode, size, zoom, id, box.X+box.W, edge)
						}

						right = box.X + box.W
					}

					if found == 0 {
						t.Errorf("%s %v z%v: %s holds nothing", mode, size, zoom, row)
					}

					// The breadcrumbs must end inside their own box.
					path, ok := boxByID(boxes, strings.Replace(row, "crumbs", "crumb-path", 1))
					if !ok {
						continue
					}

					for _, box := range boxes {
						segment := strings.HasPrefix(box.ID, "crumb-segment-") || strings.HasPrefix(box.ID, "crumb-symbol-")
						if segment && strings.HasSuffix(row, "-2") == strings.Contains(box.ID, "-2-") && box.X+box.W > path.X+path.W+1 {
							t.Errorf("%s %v z%v: %s ends at %.0f, past the path at %.0f", mode, size, zoom, box.ID, box.X+box.W, path.X+path.W)
						}
					}
				}

				if mode == "working" || mode == "commit" {
					// The retained mirror must hide what the template hides.
					mirror := renderDiffCrumbsHTML(app.View())
					for _, id := range diff {
						_, drawn := boxByID(boxes, id)
						if has := strings.Contains(mirror, `id="`+id+`"`); has != drawn {
							t.Errorf("%s %v z%v: mirror has %s=%v, template %v", mode, size, zoom, id, has, drawn)
						}
					}

					// The path box must hold the clipped folder and name.
					d := app.View().Diff
					box, _ := boxByID(boxes, "diff-path")
					label := d.NameShort
					if d.DirShort != "" {
						label = d.DirShort + "/" + label
					}

					if need := float64(len([]rune(label))) * 5.5 * zoom; box.W < need && box.X+need < float64(size[0]) && box.W > 0 {
						pane, _ := boxByID(boxes, "crumbs")
						if min(pane.W, float64(size[0])-pane.X) >= float64(app.zx(paneMinWidth)) {
							t.Errorf("%s %v z%v: path box %.0f cannot hold %q", mode, size, zoom, box.W, label)
						}
					}
				}
			}
		}
	}
}
