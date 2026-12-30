package app

import (
	"context"
	"os"
	"testing"
)

func TestSettingsCloseButtonReceivesClicks(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1035, 735)
	if err := a.chooseTheme("dracula"); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	openScrolledSettings(t, a, ctx)
	if !a.settingsOpen {
		t.Fatal("Settings did not open")
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	box, ok := a.Page().BoxByID("settings-close")
	if !ok {
		t.Fatal("no close button")
	}
	if box.W < 32 || box.H < 32 {
		t.Fatalf("close target too small: %+v", box)
	}
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, "settings-close-button")
	}
	x, y := box.X+box.W-4, box.Y+box.H/2
	if err := a.Page().Edit().Hover(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Edit().Press(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Edit().Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Click(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	if a.settingsOpen {
		t.Fatal("Close button did not close Settings")
	}
}
