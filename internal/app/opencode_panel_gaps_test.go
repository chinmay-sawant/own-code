package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
)

var _ openCodeSessionAdmin = (*agentstore.Store)(nil)

func TestPanelGapsStreamedUTF8AndEmptyDeltas(t *testing.T) {
	r := &openCodeRun{}
	if r.appendDelta("") {
		t.Fatal("empty delta changed the run")
	}
	euro := []byte("€") // e2 82 ac
	if r.appendDelta(string(euro[:1])) || r.appendDelta(string(euro[1:2])) {
		t.Fatal("partial rune rendered early")
	}
	if !r.appendDelta(string(euro[2:])+"x") || r.text != "€x" {
		t.Fatalf("text = %q", r.text)
	}
	if !r.appendDelta("\xff") || !strings.Contains(r.text, "�") {
		t.Fatalf("invalid byte not replaced: %q", r.text)
	}
}

func TestPanelGapsMarkdownEscapes(t *testing.T) {
	out := string(renderOpenCodeMarkdown("# T\n<script>alert(1)</script> hi\n- item\n```go\nx := \"<b>\"\n"))
	if strings.Contains(out, "<script>") || strings.Contains(out, "<b>") {
		t.Fatalf("unescaped HTML: %s", out)
	}
	for _, want := range []string{`class="md-h"`, `class="md-li"`, `class="md-code"`, "&lt;script&gt;"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
}

func TestPanelGapsTranscriptScrollFollowsOnlyAtEnd(t *testing.T) {
	s := &openCodeTranscriptScroll{}
	s.measure(100, 300)
	if s.offset() != 200 || !s.atEnd() {
		t.Fatalf("not following: %d", s.offset())
	}
	s.by(-60)
	if s.atEnd() || s.offset() != 140 {
		t.Fatalf("not detached at 140: %d", s.offset())
	}
	s.measure(100, 500) // new output arrives while reading
	if s.offset() != 140 {
		t.Fatalf("reading position moved: %d", s.offset())
	}
	s.by(10000)
	if !s.atEnd() || s.offset() != 400 {
		t.Fatalf("did not reattach at end: %d", s.offset())
	}
	s.measure(100, 600)
	if s.offset() != 500 {
		t.Fatal("did not follow after reattach")
	}
}

func TestPanelGapsLiveToolRowsAndTurnSummary(t *testing.T) {
	a := newRunTestApp(t)
	a.openCode.selectedSessionID = "s1"
	run := addRun(a, "s1", "t1", "go")
	run.startedAt, run.provider, run.model = time.Now().Add(-2*time.Second), "prov", "mod"
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunDelta, text: "before"})
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunToolStart, toolID: "c1", toolName: "read_file"})
	vis := openCodeVisibleMessages(nil, run)
	if len(vis) != 4 || vis[2].Role != "tool" || !strings.Contains(vis[2].Text, "read_file [running]") {
		t.Fatalf("live tool row missing: %+v", vis)
	}
	if vis[3].Role != "turn" || !strings.Contains(vis[3].Text, "prov/mod · Running") {
		t.Fatalf("turn line = %q", vis[3].Text)
	}
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunToolDone, toolID: "c1", toolName: "read_file", text: "succeeded"})
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunDelta, text: "after"})
	vis = openCodeVisibleMessages(nil, run)
	if !strings.Contains(vis[2].Text, "[succeeded]") || vis[3].Text != "after" {
		t.Fatalf("ordering wrong: %+v", vis)
	}
	st := time.Now()
	line := openCodeTurnSummary(agentstore.Turn{ProviderID: "p", ModelID: "m", Status: agentstore.TurnFailed, StartedAt: st, EndedAt: st.Add(1500 * time.Millisecond)})
	if line != "p/m · Failed · 1.5s" {
		t.Fatalf("summary = %q", line)
	}
}

func TestPanelGapsOfflineNoticeAndWorkspaceSwitchConfirmation(t *testing.T) {
	a := newRunTestApp(t)
	a.openCode.connected = false
	if n := a.openCodeRequestNotice(); !strings.Contains(n, "Console credential") || !strings.Contains(n, "model") {
		t.Fatalf("notice = %q", n)
	}
	root := a.ws.Root
	a.openCode.allSessions = []agentstore.Session{{ID: "other", Title: "Elsewhere", WorkspaceRoot: t.TempDir()}}
	if rows := a.openCodeOtherWorkspaceSessions(); len(rows) != 1 {
		t.Fatalf("other rows = %+v", rows)
	}
	if err := a.requestOpenCodeWorkspaceSwitch("other"); err != nil {
		t.Fatal(err)
	}
	if a.openCode.pendingSwitch == nil || a.ws.Root != root || a.openCode.selectedSessionID != "" {
		t.Fatal("selecting another workspace's session switched silently")
	}
	a.openCode.panelOpen = true
	if v := a.openCodePanelView(); v.PendingSwitch == nil || !v.Offline || v.Notice == "" {
		t.Fatalf("view = %+v", v)
	}
	a.cancelOpenCodeWorkspaceSwitch()
	if a.openCode.pendingSwitch != nil || a.ws.Root != root {
		t.Fatal("cancel changed state")
	}
}

func TestPanelGapsRenameArchiveAndPanelRenders(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	if err := a.ensureOpenCodeStore(); err != nil {
		t.Fatal(err)
	}
	root, err := canonicalWorkspaceRoot(a.ws.Root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.openCode.store.CreateSession(ctx, agentstore.Session{ID: "s-gap", WorkspaceRoot: root, Title: "Old", Agent: "opencode", Status: agentstore.SessionQueued}); err != nil {
		t.Fatal(err)
	}
	a.openCode.panelOpen = true
	if err := a.loadOpenCodeSessions(); err != nil {
		t.Fatal(err)
	}
	waitPanel := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			a.receiveOpenCode(ctx)
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for panel: status=%q", a.openCode.panelStatus)
	}
	waitPanel(func() bool { return len(a.openCodePanelView().Sessions) == 1 })
	if err := a.opencodePanelAction(ctx, "opencode-panel-history-toggle"); err != nil {
		t.Fatal(err)
	}
	a.startOpenCodeRename("s-gap")
	if err := a.page.Redraw(ctx); err != nil { // template renders the inline editor
		t.Fatal(err)
	}
	a.page.Form().SetFormValue("opencode-rename", "  New   title ")
	if err := a.saveOpenCodeRename("s-gap"); err != nil {
		t.Fatal(err)
	}
	waitPanel(func() bool { s := a.openCodePanelView().Sessions; return len(s) == 1 && s[0].Title == "New title" })
	if err := a.archiveOpenCodeSession("s-gap"); err != nil {
		t.Fatal(err)
	}
	waitPanel(func() bool { v := a.openCodePanelView(); return len(v.Sessions) == 0 && len(v.Archived) == 1 })
	if err := a.unarchiveOpenCodeSession("s-gap"); err != nil {
		t.Fatal(err)
	}
	waitPanel(func() bool { v := a.openCodePanelView(); return len(v.Sessions) == 1 && len(v.Archived) == 0 })
}

// Opening the panel at startup must not cancel the auto-connect check, or the
// panel stays offline even though an API key is configured.
func TestOpeningPanelDoesNotCancelConnectionCheck(t *testing.T) {
	a := newRunTestApp(t)
	token, _ := a.beginOpenCodeOperation(openCodeOperationCheck)
	if err := a.openOpenCodePanel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a.openCode.operation != openCodeOperationCheck || a.openCode.token != token {
		t.Fatalf("connection check was replaced: op=%v token=%d want %d", a.openCode.operation, a.openCode.token, token)
	}
	if err := a.loadOpenCodeSessions(); err != nil || a.openCode.token != token {
		t.Fatalf("refresh during a check replaced it: %v", err)
	}
}

func TestOpenCodeMarkdownInlineAndCode(t *testing.T) {
	out := string(renderOpenCodeMarkdown("**own-code** is a `Go` app, *fast*. [docs](http://x)\n\n1. one\n• dot\n> note\n\n```go\nfunc main() { return \"<b>\" }\n```"))
	for _, want := range []string{`<span class="md-b">own-code</span>`, `<span class="md-ic">Go</span>`, `<span class="md-i">fast</span>`, `<span class="md-a">docs</span>`, `class="md-li">1.`, `&bull; dot`, `class="md-q">note`, `class="t-kw"`, `&lt;b&gt;`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if strings.Contains(out, "http://x") || strings.Contains(out, "<b>") {
		t.Errorf("raw URL or HTML leaked: %s", out)
	}
}

// The framework sends drag moves as deltas; thumb drags need the running total.
func TestDragMoveAccumulatesThumbTravel(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		if err := a.onDragMove(ctx, 0, 5); err != nil {
			t.Fatal(err)
		}
	}
	if a.thumbDy != 20 {
		t.Fatalf("thumb travel = %v, want 20", a.thumbDy)
	}
	_ = a.onDragEnd(ctx)
	if a.thumbDy != 0 {
		t.Fatalf("drag end left travel %v", a.thumbDy)
	}
}

// The rail is placed from the viewport's x, y and width. A viewport that only
// moves sideways, such as when the dock opens or closes, has the same heights,
// so place must report the move or the rail keeps its old position.
func TestTranscriptPlaceReportsAHorizontalMove(t *testing.T) {
	t.Parallel()

	var s openCodeTranscriptScroll

	if !s.place(1448, 124, 471) {
		t.Fatal("first placement must report a change")
	}

	if s.place(1448, 124, 471) {
		t.Fatal("an unchanged viewport reported a move")
	}

	if !s.place(1216, 124, 363) {
		t.Fatal("a viewport that moved and narrowed was not reported")
	}

	if !s.place(1216, 140, 363) {
		t.Fatal("a vertical move was not reported")
	}
}
