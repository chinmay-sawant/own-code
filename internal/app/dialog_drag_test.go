package app

import (
	"context"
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
		{ownframe.Box{ID: "excludes-scan", Tag: "textarea"}, false},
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

// A press that does not move must still reach the dialog, so the backdrop
// keeps closing it.
func TestDialogClaimedPressStillClicks(t *testing.T) {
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
