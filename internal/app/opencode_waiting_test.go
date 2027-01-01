package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/agent"
)

// A turn waiting for approval in another chat, or behind a closed panel, must
// be visible, and the notice must lead to the card without approving (#36).
func TestWaitingApprovalNotice(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1440, 900)
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.selectedSessionID = "s1"
	addRun(a, "s2", "t2", "open the page")
	decide := make(chan bool, 1)
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s2", turnID: "t2", kind: openCodeRunApproval, approval: &openCodeApproval{
		req: agent.ApprovalRequest{CallID: "c2", Name: "run_shell", Summary: "ls"}, decide: decide,
	}})
	shot := func(name string) {
		t.Helper()
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		writeShot(t, a, name)
	}
	has := func(id string) bool {
		box, ok := findBoxID(a.Page().Boxes(), id)
		return ok && box.W > 0 && box.X >= 0 && box.X+box.W <= 1440 && box.Y+box.H <= 901 // the status bar items sit 1px low
	}

	shot("waiting-other-chat")
	if !has("opencode-waiting-show") || has("sb-approval") || has("opencode-approval-approve") {
		t.Fatalf("other chat: want only the panel notice, got %+v", a.view.OpenCodePanel.Waiting)
	}

	a.openCode.panelOpen = false
	shot("waiting-closed-panel")
	if !has("sb-approval") {
		t.Fatal("closed panel: no status bar notice")
	}

	// The run is not in the session list, so selecting it is a no-op here;
	// the panel must open and nothing may be decided.
	if err := a.opencodePanelAction(ctx, "opencode-session-waiting:s2"); err != nil {
		t.Fatal(err)
	}
	if !a.openCode.panelOpen || len(decide) != 0 || a.openCode.runs["s2"].approval == nil {
		t.Fatal("the notice must open the panel and leave the approval pending")
	}

	// On the waiting chat the card replaces the notice.
	a.openCode.selectedSessionID = "s2"
	shot("waiting-own-chat")
	if has("opencode-waiting-show") || !has("opencode-approval-approve") {
		t.Fatal("waiting chat: want the card and no notice")
	}

	// A call that ended on its own (timeout) is no longer waiting.
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s2", turnID: "t2", kind: openCodeRunToolDone, toolID: "c2", toolName: "run_shell"})
	if a.openCode.runs["s2"].approval != nil {
		t.Fatal("timed-out approval still pending")
	}
}
