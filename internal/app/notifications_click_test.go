package app

import (
	"context"
	"testing"
)

func clickNotificationControl(t *testing.T, a *App, id string) {
	t.Helper()
	box, ok := a.Page().BoxByID(id)
	if !ok {
		t.Fatalf("%s: box missing", id)
	}
	if err := a.Page().Click(context.Background(), box.X+box.W/2, box.Y+box.H/2); err != nil {
		t.Fatalf("click %s: %v", id, err)
	}
}

func TestNotificationCenterControlsReceiveClicks(t *testing.T) {
	a := newRunTestApp(t)
	a.recordNotification("success", "Saved", "main.go")
	a.refresh()
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	clickNotificationControl(t, a, "sb-notifications")
	if !a.notificationOpen {
		t.Fatal("Activity toggle did not open the notification center")
	}

	clickNotificationControl(t, a, "notification-clear")
	if len(a.notificationHistory) != 0 {
		t.Fatalf("Clear history left %d notification(s)", len(a.notificationHistory))
	}
	if !a.notificationOpen {
		t.Fatal("Clear history unexpectedly closed Activity")
	}
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	clickNotificationControl(t, a, "notification-close")
	if a.notificationOpen {
		t.Fatal("Close did not close Activity")
	}
}
