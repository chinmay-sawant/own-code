package app

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// A follow-up typed during a turn queues for its own session: it is listed and
// removable, never sent to another session, and held rather than lost when the
// turn is stopped or the send fails.
func TestOpenCodeQueuedFollowUp(t *testing.T) {
	a := newRunTestApp(t)
	a.openCode.sessions = []opencode.Session{{ID: "s1"}, {ID: "s2"}}
	a.openCode.selectedSessionID = "s1"
	addRun(a, "s1", "t1", "first")

	if v := a.openCodePanelView(); !v.Running || !v.CanInterrupt {
		t.Fatalf("view = %+v", v)
	}
	// submitOpenCodePrompt needs a workspace and provider; queue directly.
	a.openCode.composer.text = "follow up"
	if err := a.queueOpenCodePrompt("s1", "follow up"); err != nil {
		t.Fatal(err)
	}
	rows := a.openCodePanelView().Queued
	if a.openCode.composer.text != "" || len(rows) != 1 || rows[0].Text != "follow up" || rows[0].State != "Queued" || rows[0].CanSend {
		t.Fatalf("queued rows = %+v", rows)
	}

	// Another session shows nothing and its buttons cannot touch the queue.
	a.openCode.selectedSessionID = "s2"
	a.openCode.composer.text = "draft for s2"
	if rows := a.openCodePanelView().Queued; len(rows) != 0 {
		t.Fatalf("s2 rows = %+v", rows)
	}

	// The turn completes while s2 is shown and the send cannot start (no
	// provider here): the message stays with s1 and s2's draft is untouched.
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunDone, status: openCodeTurnCompleted})
	q := a.openCode.queued["s1"]
	if len(q) != 1 || q[0].held == "" || len(a.openCode.queued["s2"]) != 0 || len(a.openCode.runs) != 0 {
		t.Fatalf("queue = %+v", a.openCode.queued)
	}
	if a.openCode.selectedSessionID != "s2" || a.openCode.composer.text != "draft for s2" {
		t.Fatalf("selected %q, draft %q", a.openCode.selectedSessionID, a.openCode.composer.text)
	}

	// Stop holds what is still waiting.
	a.openCode.selectedSessionID = "s1"
	addRun(a, "s1", "t2", "again")
	_ = a.queueOpenCodePrompt("s1", "second")
	if err := a.interruptOpenCodeSession(); err != nil {
		t.Fatal(err)
	}
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t2", kind: openCodeRunDone, status: openCodeTurnCompleted})
	rows = a.openCodePanelView().Queued
	if len(rows) != 2 || !rows[1].CanSend || !strings.HasPrefix(rows[1].State, "Not sent") {
		t.Fatalf("after stop = %+v", rows)
	}

	for _, row := range rows {
		if err := a.opencodePanelAction(context.Background(), openCodeQueueRemoveAction+strconv.Itoa(row.ID)); err != nil {
			t.Fatal(err)
		}
	}
	if rows := a.openCodePanelView().Queued; len(rows) != 0 {
		t.Fatalf("after remove = %+v", rows)
	}
}

// When the turn completes the next follow-up starts a turn in its own session,
// even with another session on screen, and leaves that screen's draft alone.
func TestOpenCodeQueuedFollowUpSends(t *testing.T) {
	a := newProposalApp(t, t.TempDir())
	a.openCode.connected = true
	a.openCode.sessions = []opencode.Session{{ID: "s1"}, {ID: "s2"}}
	addRun(a, "s1", "t1", "first")
	a.openCode.composer.text = "follow up"
	if err := a.opencodePanelAction(context.Background(), "opencode-panel-hide"); err != nil {
		t.Fatal(err)
	}
	// The real send path queues while the turn is live.
	if err := a.submitOpenCodePrompt("follow up"); err != nil {
		t.Fatal(err)
	}
	if len(a.openCode.queued["s1"]) != 1 {
		t.Fatalf("queue = %+v, status %q", a.openCode.queued, a.openCode.panelStatus)
	}

	a.openCode.selectedSessionID = "s2"
	a.openCode.composer.text, a.openCode.panelStatus = "draft for s2", "Ready"
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunDone, status: openCodeTurnCompleted})

	run := a.openCodeRunFor("s1")
	if run == nil || run.prompt != "follow up" || a.openCodeRunFor("s2") != nil || len(a.openCode.queued["s1"]) != 0 {
		t.Fatalf("run = %+v, queue = %+v", run, a.openCode.queued)
	}
	if a.openCode.selectedSessionID != "s2" || a.openCode.composer.text != "draft for s2" || a.openCode.panelStatus != "Ready" {
		t.Fatalf("view moved: %q %q %q", a.openCode.selectedSessionID, a.openCode.composer.text, a.openCode.panelStatus)
	}
}

// A queued message whose turn ends before saving it comes back, with its
// context and the reason; one the turn did save does not.
func TestOpenCodeQueuedSurvivesEarlyFailure(t *testing.T) {
	a := newProposalApp(t, t.TempDir())
	a.openCode.connected = true
	a.openCode.sessions = []opencode.Session{{ID: "s1"}}
	root, err := a.openCodeChipRoot()
	if err != nil {
		t.Fatal(err)
	}
	chip := openCodeChip{ID: "c1", Kind: openCodeChipDiff, Label: "diff", Root: root}
	a.openCode.queued = map[string][]openCodeQueued{"s1": {{id: 1, composer: openCodeComposer{text: "follow up", chips: []openCodeChip{chip}}}}}
	end := func(status string, saved bool) {
		t.Helper()
		run := a.openCodeRunFor("s1")
		if run == nil {
			t.Fatalf("no run: %+v", a.openCode.queued)
		}
		ev := &openCodeRunEvent{sessionID: "s1", turnID: run.turnID, kind: openCodeRunDone, status: status}
		if saved {
			ev.messages = []openCodeTranscriptMessage{{Role: "user", TurnID: run.turnID}}
		}
		a.handleOpenCodeRunEvent(ev)
	}

	a.openCode.selectedSessionID = "other"
	a.sendOpenCodeQueued("s1", 0)
	end("Model rejected: gone.", false)
	q := a.openCode.queued["s1"]
	if len(q) != 1 || q[0].held != "Model rejected: gone." || q[0].composer.text != "follow up" || len(q[0].composer.chips) != 1 {
		t.Fatalf("queue = %+v", q)
	}

	a.sendOpenCodeQueued("s1", 0)
	end("The turn failed: see the transcript.", true)
	if q := a.openCode.queued["s1"]; len(q) != 0 {
		t.Fatalf("saved message came back: %+v", q)
	}
}

// The queue is capped so the buttons stay on screen, and a refused message
// stays in the composer.
func TestOpenCodeQueueLimit(t *testing.T) {
	a := newRunTestApp(t)
	a.openCode.selectedSessionID = "s1"
	addRun(a, "s1", "t1", "first")
	for range openCodeQueueLimit {
		_ = a.queueOpenCodePrompt("s1", "more")
	}
	_ = a.queueOpenCodePrompt("s1", "one too many")
	if n := len(a.openCode.queued["s1"]); n != openCodeQueueLimit || a.openCode.composer.text != "one too many" {
		t.Fatalf("queued %d, composer %q", n, a.openCode.composer.text)
	}
	if !strings.Contains(a.openCode.panelStatus, "Queue full") {
		t.Fatalf("status = %q", a.openCode.panelStatus)
	}
}
