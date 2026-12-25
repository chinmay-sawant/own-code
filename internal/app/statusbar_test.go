package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestStatusBarDropsWholeItems(t *testing.T) {
	in := statusInput{
		Branch: "main", Workspace: "own-code", Changes: "6 changed · 6 modified · +70 −33",
		Lines: "21 lines", Lang: "Markdown", Zoom: "146% · 12px", Encoding: "UTF-8", EOL: "LF",
		Indent: "None", Dev: "DevTools off", Problems: "x 0 ! 5", Notifications: " ",
	}
	// Widths are the window's divided by the zoom: 860 px at 146 percent is 587.
	for _, c := range []struct {
		width int
		zoom  float64
		want  string
	}{
		{1500, 1, ""},
		{860, 1.46, "indent eol encoding dev workspace changes"},
		{1100, 1.25, "indent eol"},
		{720, 2, "indent eol encoding dev workspace changes lang"},
		{480, 2, "indent eol encoding dev workspace changes lang lines zoom"},
	} {
		got := statusBar(int(float64(c.width)/c.zoom), 1, in)
		var hidden []string
		for _, it := range []struct {
			name string
			off  bool
		}{
			{"indent", got.Indent}, {"eol", got.EOL}, {"encoding", got.Encoding}, {"dev", got.Dev},
			{"workspace", got.Workspace}, {"changes", got.Changes}, {"lang", got.Lang},
			{"lines", got.Lines}, {"zoom", got.Zoom}, {"dirty", got.Dirty},
		} {
			if it.off {
				hidden = append(hidden, it.name)
			}
		}
		if h := strings.Join(hidden, " "); h != c.want || got.Branch != "main" {
			t.Errorf("width %d zoom %v: hidden %q branch %q, want %q", c.width, c.zoom, h, got.Branch, c.want)
		}
	}

	in.Branch = "feature/a-very-long-branch-name-that-cannot-fit-anywhere"
	if got := statusBar(240, 1, in); !strings.HasSuffix(got.Branch, "…") || got.PathRunes != 0 {
		t.Errorf("long branch at 240: %+v", got)
	}

	if got := clipPathHead("internal/app/statusbar.go", 12); got != "…tatusbar.go" {
		t.Errorf("clipped path %q", got)
	}
}

// The status bar must hold its items side by side inside the window at every
// size and zoom, with the hover path showing too.
func TestStatusBarDoesNotOverlap(t *testing.T) {
	ctx := context.Background()
	dir, _ := historyRepo(t)
	long := "some/quite/long/nested/folders/a_very_long_component_filename.go"
	writeFile(t, dir, long, "package a\n\nvar x = 1\n")

	for _, mode := range []string{"file", "changes"} {
		app, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		app.ReloadChanges(ctx, false)
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		if mode == "file" {
			app.openFile(long)
		} else if err := app.onClick(ctx, ownframe.Box{Action: "mode-changes"}); err != nil {
			t.Fatal(err)
		}

		for _, size := range [][2]int{{1500, 900}, {1100, 800}, {860, 700}, {minWidth, minHeight}} {
			for _, zoom := range []float64{1, 1.46, 2, 3} {
				app.Page().SetSize(size[0], size[1])
				if err := app.setZoom(ctx, zoom); err != nil {
					t.Fatal(err)
				}
				app.hoverPath = long
				app.refresh()
				if err := app.Page().Redraw(ctx); err != nil {
					t.Fatal(err)
				}

				var items []ownframe.Box
				for _, b := range app.Page().Boxes() {
					if strings.HasPrefix(b.ID, "sb-") && b.W > 0 {
						items = append(items, b)
					}
				}
				slices.SortFunc(items, func(a, b ownframe.Box) int { return int(a.X - b.X) })
				for _, id := range []string{"sb-branch", "sb-notifications"} {
					if _, ok := boxByID(items, id); !ok {
						t.Errorf("%s %v z%v: no %s", mode, size, zoom, id)
					}
				}
				for i, b := range items {
					if b.X+b.W > float64(size[0])+0.5 {
						t.Errorf("%s %v z%v: %s ends at %.0f", mode, size, zoom, b.ID, b.X+b.W)
					}
					if i > 0 && items[i-1].X+items[i-1].W > b.X+0.5 {
						t.Errorf("%s %v z%v: %s ends at %.0f over %s at %.0f", mode, size, zoom,
							items[i-1].ID, items[i-1].X+items[i-1].W, b.ID, b.X)
					}
				}
			}
		}
		app.Close()
	}
}
