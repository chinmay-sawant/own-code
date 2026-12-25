package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// A pinned tab carries the pushpin icon and a dirty tab carries the dot, so a
// dot on a tab always means unsaved.
func TestTabPinIconAndDirtyDot(t *testing.T) {
	app := newTestApp(t)
	app.openFile("README.md")               // pinned, clean
	app.openFile("backend/server.go")       // pinned, dirty
	app.openFilePreview("backend/probe.go") // preview, clean
	app.dirty["backend/server.go"] = true

	check := func(prefix string, rows []tabRow) {
		t.Helper()

		var html bytes.Buffer

		view := app.View()
		RenderAppBodyBuf(&html, &view)

		want := map[string][2]bool{ // path: pin, dot
			"README.md":         {true, false},
			"backend/server.go": {true, true},
			"backend/probe.go":  {false, false},
		}
		seen := 0

		for _, row := range rows {
			expect, ok := want[row.Path]
			if !ok {
				continue
			}

			seen++

			_, tab, found := strings.Cut(html.String(), fmt.Sprintf(`id="%s-%d"`, prefix, row.Index))
			if !found {
				t.Fatalf("%s tab %s not rendered", prefix, row.Path)
			}

			tab, _, _ = strings.Cut(tab, "</button>")
			got := [2]bool{strings.Contains(tab, `<svg class="tab-pin"`), strings.Contains(tab, `class="tab-dot"`)}
			if got != expect {
				t.Errorf("%s tab %s pin,dot = %v, want %v", prefix, row.Path, got, expect)
			}

			if strings.Contains(tab, "•") {
				t.Errorf("%s tab %s still renders a bullet", prefix, row.Path)
			}
		}

		if seen != len(want) {
			t.Fatalf("%s strip shows %d of %d tabs: %+v", prefix, seen, len(want), rows)
		}
	}

	app.refresh()
	check("tab", app.View().Tabs)

	// Same three states in the split pane.
	app.toggleSplit()
	app.setFocusGroup(1)
	app.openFile("README.md")
	app.openFile("backend/server.go")
	app.openFilePreview("backend/probe.go")
	app.refresh()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	check("tab2", app.View().Second.Tabs)
}
