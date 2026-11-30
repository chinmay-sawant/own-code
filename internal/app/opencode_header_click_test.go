package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// longTranscriptApp opens the chat panel on a transcript far taller than its
// viewport and lets it follow to the end, the state after a long reply.
func longTranscriptApp(t *testing.T) (*App, context.Context) {
	t.Helper()
	a := newRunTestApp(t)
	ctx := context.Background()
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.selectedSessionID = "sess-1"
	a.openCode.sessions = []opencode.Session{{
		ID: "sess-1", Title: "Long reply", Location: opencode.LocationRef{Directory: a.ws.Root},
	}}
	var msgs []openCodeTranscriptMessage
	for i := 0; i < 40; i++ {
		msgs = append(msgs, openCodeTranscriptMessage{
			ID: fmt.Sprintf("m%d", i), Role: "assistant",
			Text: strings.Repeat("A line of the model's reply that is long enough to wrap. ", 6),
		})
	}
	a.openCode.messages = msgs
	for i := 0; i < 4; i++ { // settle: measure, follow to the end, relayout
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		a.updateOpenCodeTranscriptMetrics()
	}
	return a, ctx
}

func clickCentre(t *testing.T, a *App, ctx context.Context, id string) {
	t.Helper()
	box, ok := a.page.BoxByID(id)
	if !ok {
		t.Fatalf("%s: box missing", id)
	}
	if err := a.Page().Click(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
		t.Fatalf("click %s: %v", id, err)
	}
}

func TestChatHeaderButtonsClickableWhenTranscriptIsScrolledToEnd(t *testing.T) {
	a, ctx := longTranscriptApp(t)
	if a.openCode.scroll.offset() <= 0 {
		t.Fatalf("setup: transcript did not overflow (offset %d)", a.openCode.scroll.offset())
	}

	clickCentre(t, a, ctx, "opencode-panel-heading")
	if !a.openCode.historyOpen {
		t.Error("clicking the chat title did not open the history dropdown")
	}
	clickCentre(t, a, ctx, "opencode-history-toggle")
	if a.openCode.historyOpen {
		t.Error("clicking the dropdown arrow did not toggle the history")
	}
	if v := a.openCodePanelView(); !v.WorkspaceAvailable || v.Busy {
		t.Fatalf("setup: New is disabled (WorkspaceAvailable=%v Busy=%v)", v.WorkspaceAvailable, v.Busy)
	}
	a.openCode.panelStatus = ""
	clickCentre(t, a, ctx, "opencode-session-new")
	// The fixture has no console client, so New answers with its connect hint;
	// any status proves the click reached the handler.
	if a.openCode.panelStatus == "" {
		t.Error("clicking New did not reach its handler")
	}
	a2, ctx2 := longTranscriptApp(t)
	clickCentre(t, a2, ctx2, "opencode-panel-hide")
	if a2.openCode.panelOpen {
		t.Error("clicking Close did not hide the chat panel")
	}
}
