package app

import (
	"context"
	"os"
	"regexp"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestDialogBlocksBackgroundDrag(t *testing.T) {
	ctx := context.Background()
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.settingsOpen = true

	for _, c := range []struct {
		box  ownframe.Box
		want bool
	}{
		{ownframe.Box{ID: "settings-back", Action: "settings-close"}, true},
		{ownframe.Box{ID: "settings-panel", Tag: "div"}, true},
		{ownframe.Box{ID: "code-body", Tag: "div"}, true},
		{ownframe.Box{ID: "mcp-name", Tag: "input"}, false},
		{ownframe.Box{ID: "excludes-scan", Tag: "span"}, false},
		{ownframe.Box{ID: "opencode-api-key", Tag: "span"}, false},
	} {
		claimed, err := a.onDragStart(ctx, c.box)
		if err != nil {
			t.Fatal(err)
		}
		if claimed != c.want {
			t.Errorf("%s: claimed = %v, want %v", c.box.ID, claimed, c.want)
		}
		if a.editorPressClaimed || a.termSel.dragging || a.drawerDrag || a.openCode.dockDrag {
			t.Errorf("%s started a background drag", c.box.ID)
		}
		if err := a.onDragEnd(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// Text fields in Settings must take a press, and every field a dialog
// template declares must be listed.
func TestDialogFieldsStayUsable(t *testing.T) {
	ctx := context.Background()
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.settingsOpen = true
	a.settingsTab = "files"
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"excludes-scan", "excludes-search"} {
		box, ok := a.page.BoxByID(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		claimed, err := a.Page().Testing().BeginDrag(ctx, box.X+box.W/2, box.Y+box.H/2)
		if err != nil || claimed {
			t.Errorf("%s: claimed=%v err=%v", id, claimed, err)
		}
		// A real click places the caret, then clicks: focus must stay.
		if err := a.Page().Testing().SelectAt(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
			t.Fatal(err)
		}
		if err := a.Page().Click(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
			t.Fatal(err)
		}
		if got := a.page.Form().FocusID(); got != id {
			t.Errorf("after a click on %s the focus is %q", id, got)
		}
		for i, text := range []string{"a/", "b/"} {
			if i > 0 {
				if err := a.page.Edit().Submit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.page.Edit().Type(ctx, text); err != nil {
				t.Fatal(err)
			}
		}
		if got := a.page.Form().FormValue(id); got != "a/\nb/" {
			t.Errorf("%s after Enter = %q", id, got)
		}
	}

	field := regexp.MustCompile(`<(?:input|textarea|select)\b[^>]*?\bid="([^"{]+)"`)
	for _, name := range []string{"settings", "palette", "commit_dialog", "confirm", "file_menu"} {
		raw, err := os.ReadFile("../../components/html/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range field.FindAllStringSubmatch(string(raw), -1) {
			if !dialogFields[m[1]] {
				t.Errorf("%s.html: field %q is missing from dialogFields", name, m[1])
			}
		}
	}
}

// A press on the backdrop must keep closing the dialog.
func TestDialogBackdropStillCloses(t *testing.T) {
	ctx := context.Background()
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.settingsOpen = true
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	page := a.Page().Testing()
	claimed, err := page.BeginDrag(ctx, 20, 300)
	if err != nil || !claimed {
		t.Fatalf("backdrop press: claimed=%v err=%v", claimed, err)
	}
	if err := page.EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Click(ctx, 20, 300); err != nil {
		t.Fatal(err)
	}
	if a.settingsOpen {
		t.Fatal("clicking the backdrop did not close Settings")
	}
}

// A wobbly press still clicks; a long drag does not.
func TestDialogWobblyPressClicks(t *testing.T) {
	ctx := context.Background()
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	page := a.Page().Testing()
	for _, c := range []struct {
		move float64
		open bool
	}{{80, true}, {14, false}} {
		a.settingsOpen = true
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		if claimed, err := page.BeginDrag(ctx, 20, 300); err != nil || !claimed {
			t.Fatalf("backdrop press: claimed=%v err=%v", claimed, err)
		}
		if err := page.MoveDrag(ctx, 20+c.move, 300); err != nil {
			t.Fatal(err)
		}
		if err := page.EndDrag(ctx); err != nil {
			t.Fatal(err)
		}
		if a.settingsOpen != c.open {
			t.Errorf("moved %v: settings open = %v", c.move, a.settingsOpen)
		}
	}
}
