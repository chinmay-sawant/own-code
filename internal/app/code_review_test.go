package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

// reviewProvider answers every reviewer; only the concurrency one finds
// something, and the error-handling one answers unusably when broken.
type reviewProvider struct{ broken bool }

func (p reviewProvider) Complete(ctx context.Context, req agent.Request) (agent.Result, error) {
	return p.Stream(ctx, req, func(agent.Event) {})
}

func (p reviewProvider) Stream(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	prompt := req.Messages[len(req.Messages)-1].Content
	text := `{"findings":[]}`
	switch {
	case strings.Contains(prompt, "Your concern: Concurrency"):
		text = `{"findings":[{"path":"counter.go","line":5,"severity":"high","title":"count is updated without a lock","reasoning":"Two goroutines calling Add at once lose an update because count++ is a read and a write.","suggestion":"Guard count with a sync.Mutex."}]}`
	case p.broken && strings.Contains(prompt, "Your concern: Error handling"):
		text = "Looks fine to me."
	}
	return agent.Result{Status: agent.StatusCompleted, Text: text}, nil
}

const reviewSource = "package counter\n\nvar count int\n\nfunc Add() { count++ }\n"

func newReviewApp(t *testing.T, provider agent.Provider) *App {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // no skills from the developer's machine
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("commit", "-q", "--allow-empty", "-m", "start")
	if err := os.WriteFile(filepath.Join(dir, "counter.go"), []byte(reviewSource), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "counter.go")
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	a.openCode.testSubagentProvider = provider
	a.openCode.connected = true
	a.openCode.consoleModels = []opencode.ConsoleModel{{ID: "m", ProviderID: "p", Type: "chat", ToolsKnown: true, ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{"chat-completions": {BaseURL: "https://x.example/v1"}}}}
	a.Page().SetSize(1500, 900)
	a.refreshAfterSCMMutation(context.Background())
	return a
}

func waitReview(t *testing.T, a *App) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); a.review.running; {
		if time.Now().After(deadline) {
			t.Fatal("review did not finish")
		}
		a.receiveCodeReview(context.Background())
		time.Sleep(10 * time.Millisecond)
	}
}

func clickReview(t *testing.T, a *App, id string) {
	t.Helper()
	ctx := context.Background()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	box, ok := a.Page().BoxByID(id)
	if !ok {
		t.Fatalf("no %s on screen", id)
	}
	if err := a.Page().Click(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
}

func shot(t *testing.T, a *App, name string) {
	t.Helper()
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, name)
	}
}

func TestCodeReviewReminderAndFindings(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{})
	a.setMode(ctx, "changes")

	if err := a.openCommitDialog(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.notificationCenterView().Reminder.Popup {
		t.Fatal("no reminder when committing unreviewed changes")
	}
	a.commitDialogMsg = "add counter"
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	shot(t, a, "review-commit-popup")
	if err := a.doCommit(ctx); err != nil {
		t.Fatal(err)
	}
	if a.review.reminder == nil || a.review.reminder.base == "" {
		t.Fatalf("reminder did not survive the commit: %+v", a.review.reminder)
	}

	clickReview(t, a, "sb-notifications")
	shot(t, a, "review-activity")
	clickReview(t, a, "activity-review-run")
	clickReview(t, a, "review-confirm")
	if !a.review.running {
		t.Fatalf("Review now did not start: %q", a.review.problem)
	}
	shot(t, a, "review-running")
	waitReview(t, a)
	if a.review.reminder != nil || len(a.review.report.Findings) != 1 || len(a.review.report.Failed) != 0 {
		t.Fatalf("reminder %+v report %+v", a.review.reminder, a.review.report)
	}
	a.clearToast()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	shot(t, a, "review-summary")

	// Committed changes open as a diff of the reviewed range.
	clickReview(t, a, "review-inspect")
	if a.mode != "changes" || a.diffSource != "branch" || a.branchPath != "counter.go" || !a.changeNav.valid {
		t.Fatalf("finding showed mode=%s source=%s path=%q", a.mode, a.diffSource, a.branchPath)
	}
	shot(t, a, "review-finding")
	clickReview(t, a, "review-close")
	if a.reviewViewState().Show {
		t.Fatal("card did not close")
	}
	history := a.notificationCenterView().Recent
	var titles []string
	for _, row := range history {
		titles = append(titles, row.Title)
	}
	if joined := strings.Join(titles, ";"); !strings.Contains(joined, "Code review finished") || !strings.Contains(joined, "Committed without code review") {
		t.Fatalf("history = %s", joined)
	}
}

func TestReviewFailureMessages(t *testing.T) {
	notes := failureNotes([]string{
		"Tests: OpenCode Console rate limit reached (HTTP 429). Try again shortly.",
		"Performance: OpenCode Console rate limit reached (HTTP 429). slow down",
		"Edge cases: the reviewer did not answer with findings",
	})
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "Not checked: Tests, Performance. The model's usage limit") {
		t.Fatalf("notes = %q", notes)
	}
	if state, _ := reviewFailure("OpenCode Console denied access to this model (HTTP 403)."); state != "no model access" {
		t.Fatalf("state = %q", state)
	}
}

func TestCodeReviewFindingOpensDiffTab(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	if err := a.submitOpenCodePrompt("/review"); err != nil {
		t.Fatal(err)
	}
	waitReview(t, a)
	clickReview(t, a, "review-count-0")
	if a.mode != "changes" || a.diffSource != "working" || a.diffPath != "counter.go" || !a.changeNav.valid {
		t.Fatalf("finding showed mode=%s source=%s path=%q", a.mode, a.diffSource, a.diffPath)
	}
	shot(t, a, "review-diff-staged")

	// A line the diff does not have opens the file itself.
	a.review.report.Findings[0].Line = 99
	clickReview(t, a, "review-open")
	if a.mode != "explorer" || a.activeDocPath() != "counter.go" {
		t.Fatalf("fallback showed mode=%s doc=%q", a.mode, a.activeDocPath())
	}
}

func TestReviewFixDiff(t *testing.T) {
	current := "a\nb\nc\nd\ne\n"
	f := codereview.Finding{Title: "t", StartLine: 2, EndLine: 4, Replacement: "b\nC1\nC2\nd\n"}
	change, ok := reviewFixDiff("x.go", current, true, f)
	if !ok || change.Add != 2 || change.Del != 1 {
		t.Fatalf("%v %+v", ok, change)
	}
	// An insertion at the top and one in the middle leave the rest alone.
	spread, ok := reviewFixDiff("x.go", current, true, codereview.Finding{StartLine: 1, EndLine: 5, Replacement: "new\na\nb\nc\nmid\nd\ne"})
	if !ok || spread.Add != 2 || spread.Del != 0 {
		t.Fatalf("%v %+v", ok, spread)
	}
	added, ok := reviewFixDiff("new_test.go", "", false, codereview.Finding{Replacement: "package x\n"})
	if !ok || added.Status != "A" || added.Add != 1 || added.Del != 0 {
		t.Fatalf("%v %+v", ok, added)
	}
	for _, bad := range []codereview.Finding{
		{Replacement: ""},
		{StartLine: 4, EndLine: 9, Replacement: "x"},
		{StartLine: 3, EndLine: 2, Replacement: "x"},
		{StartLine: 2, EndLine: 2, Replacement: "b"},
	} {
		if _, ok := reviewFixDiff("x.go", current, true, bad); ok {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestCodeReviewNextShowsEachRecommendation(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	if err := a.submitOpenCodePrompt("/review"); err != nil {
		t.Fatal(err)
	}
	waitReview(t, a)
	a.review.report.Findings = []codereview.Finding{
		{Path: "counter.go", Line: 5, Title: "race", Category: "concurrency", StartLine: 5, EndLine: 5, Replacement: "func Add() { atomic.AddInt64(&count, 1) }"},
		{Path: "counter.go", Line: 5, Title: "no test", Category: "tests", FixPath: "counter_test.go", Replacement: "package counter\n\nfunc TestAdd(t *testing.T) {}"},
	}
	clickReview(t, a, "review-inspect")
	if a.diffSource != diffSourceReview || a.reviewFixPath() != "counter.go" {
		t.Fatalf("first: source=%s path=%q", a.diffSource, a.reviewFixPath())
	}
	shot(t, a, "review-fix-1")
	clickReview(t, a, "review-next")
	if a.diffSource != diffSourceReview || a.reviewFixPath() != "counter_test.go" {
		t.Fatalf("next: source=%s path=%q", a.diffSource, a.reviewFixPath())
	}
	shot(t, a, "review-fix-2")
	if _, err := os.Stat(filepath.Join(a.ws.Root, "counter_test.go")); !os.IsNotExist(err) {
		t.Fatal("a preview wrote to the workspace")
	}
	clickReview(t, a, "review-prev")
	if a.reviewFixPath() != "counter.go" {
		t.Fatalf("prev: %q", a.reviewFixPath())
	}
}

func TestReviewPanelResizeScrollAndHistory(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	a.sessionPath = filepath.Join(t.TempDir(), "s.json")
	if err := a.submitOpenCodePrompt("/review"); err != nil {
		t.Fatal(err)
	}
	waitReview(t, a)
	ctx := context.Background()
	long := codereview.Finding{Path: "counter.go", Line: 5, Title: "long", Category: "concurrency", Reasoning: strings.Repeat("A long explanation line.\n", 60)}
	a.review.report.Findings = []codereview.Finding{long, long}
	clickReview(t, a, "review-inspect")
	height := func() float64 {
		box, ok := a.Page().BoxByID("review-card")
		if !ok {
			t.Fatal("no review card")
		}
		return box.H
	}
	before := height()
	// A chat that follows its newest line must stay pinned while dragging.
	for i := 0; i < 40; i++ {
		a.openCode.messages = append(a.openCode.messages, openCodeTranscriptMessage{ID: fmt.Sprint("m", i), Role: "user", Text: "a line of chat", Kind: "text"})
	}
	for i := 0; i < 4; i++ { // settle: measure, follow to the end, lay out again
		a.updateOpenCodeTranscriptMetrics()
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pinned := func(when string) {
		view, _ := a.Page().BoxByID(openCodeTranscriptViewportID)
		inner, _ := a.Page().BoxByID(openCodeTranscriptInnerID)
		if off := (inner.Y + inner.H) - (view.Y + view.H); off < -2 || off > 2 {
			t.Fatalf("%s: the chat is %.0f px off its end", when, off)
		}
	}
	pinned("before the drag")
	// A real press-and-drag on the handle, in small steps like a mouse.
	grip, ok := a.Page().BoxByID(reviewDividerID)
	if !ok {
		t.Fatal("no drag handle")
	}
	x, y := grip.X+grip.W/2, grip.Y+grip.H/2
	if claimed, err := a.Page().Testing().BeginDrag(ctx, x, y); err != nil || !claimed {
		t.Fatalf("the handle did not take the drag: %v %v", claimed, err)
	}
	for i := 1; i <= 12; i++ {
		if err := a.Page().Testing().MoveDrag(ctx, x, y-float64(i*10)); err != nil {
			t.Fatal(err)
		}
		pinned(fmt.Sprint("step ", i))
		// The handle must stay under the pointer at every step.
		now, _ := a.Page().BoxByID(reviewDividerID)
		if off := now.Y + now.H/2 - (y - float64(i*10)); off < -2 || off > 2 {
			t.Fatalf("step %d: handle is %.1f px from the pointer", i, off)
		}
	}
	if err := a.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	if got := height(); got < before+100 {
		t.Fatalf("drag up: %v -> %v", before, got)
	}
	vp, _ := a.Page().BoxByID(reviewViewportID)
	if !a.reviewWheelAt(vp.X+5, vp.Y+5, -5) || a.review.scroll == 0 {
		t.Fatal("the body did not scroll")
	}
	// Scrolled-away content must not take the fixed buttons' clicks.
	clickReview(t, a, "review-next")
	if a.review.index != 1 || a.review.scroll != 0 {
		t.Fatalf("next: index=%d scroll=%d", a.review.index, a.review.scroll)
	}
	a.reviewWheelAt(vp.X+5, vp.Y+5, -100)
	clickReview(t, a, "review-prev")
	if a.review.index != 0 {
		t.Fatal("prev did not work after scrolling to the end")
	}
	card, _ := a.Page().BoxByID("review-card")
	if fix, ok := a.Page().BoxByID("review-fix"); !ok || fix.Y+fix.H > card.Y+card.H+1 {
		t.Fatalf("long text pushed the buttons out of the panel: %+v in %+v", fix, card)
	}
	shot(t, a, "review-panel")

	clickReview(t, a, "act-reviews") // the full layout
	clickReview(t, a, "act-reviews") // hide
	if a.review.open || a.review.full {
		t.Fatal("the rail button did not hide the review")
	}
	// A fresh app state reads the saved list back.
	a.review.history, a.review.historyLoaded, a.review.report = nil, false, codereview.Report{}
	clickReview(t, a, "act-reviews")
	if !a.review.listing || len(a.reviewHistoryRows()) != 1 {
		t.Fatalf("listing=%v rows=%d", a.review.listing, len(a.reviewHistoryRows()))
	}
	shot(t, a, "review-list")
	clickReview(t, a, "reviews-past-0")
	if a.review.listing || len(a.review.report.Findings) == 0 {
		t.Fatal("the saved review did not open")
	}
	clickReview(t, a, "review-history")
	if !a.review.listing {
		t.Fatal("History did not return to the list")
	}
	clickReview(t, a, "reviews-new")
	if a.review.running || a.reviewViewState().Ask == "" {
		t.Fatal("the button started a review without asking")
	}
	clickReview(t, a, "review-ask-cancel")
	if a.review.running || a.review.ask != nil || !a.review.listing {
		t.Fatal("cancel did not return to the list")
	}
	clickReview(t, a, "reviews-new")
	shot(t, a, "review-ask")
	clickReview(t, a, "review-confirm")
	if a.review.listing || !a.review.running {
		t.Fatalf("Review changes in the list did not start: listing=%v running=%v", a.review.listing, a.review.running)
	}
	waitReview(t, a)
	if len(a.reviewHistoryRows()) != 2 {
		t.Fatalf("saved reviews: %d", len(a.reviewHistoryRows()))
	}
}

func TestCodeReviewDismissAndPartialFailure(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{broken: true})
	if err := a.openCommitDialog(ctx); err != nil {
		t.Fatal(err)
	}
	clickReview(t, a, "review-popup-close")
	if a.review.reminder != nil || a.notificationCenterView().Recent[0].Title != "Code review skipped" {
		t.Fatalf("close did not dismiss: %+v", a.review.reminder)
	}
	a.closeCommitDialog()
	if err := a.openCommitDialog(ctx); err != nil {
		t.Fatal(err)
	}
	if a.review.reminder != nil {
		t.Fatal("a closed reminder came back for the same changes")
	}
	a.closeCommitDialog()

	// A reviewer without a usable answer must not read as reviewed.
	if err := a.submitOpenCodePrompt("/review check the counter"); err != nil {
		t.Fatal(err)
	}
	waitReview(t, a)
	if len(a.review.report.Failed) != 1 {
		t.Fatalf("failed = %v (%s)", a.review.report.Failed, a.review.problem)
	}
	if _, n := a.unreviewedStaged(ctx); n != 1 {
		t.Fatal("partial review marked the change reviewed")
	}
	if _, ok := reviewRequest("/reviewer"); ok {
		t.Fatal("/reviewer is not the command")
	}
}

func TestCodeReviewPickedCommit(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{})
	a.sessionPath = filepath.Join(t.TempDir(), "s.json")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", a.ws.Root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("commit", "-q", "-m", "add counter")
	if err := os.WriteFile(filepath.Join(a.ws.Root, "other.go"), []byte("package counter\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "other.go")
	git("commit", "-q", "-m", "add other")
	a.refreshAfterSCMMutation(ctx)

	clickReview(t, a, "act-reviews")
	shot(t, a, "review-choices")
	clickReview(t, a, "review-diff-1")
	clickReview(t, a, "review-confirm")
	waitReview(t, a)
	if got := a.reviewViewState().Status; !strings.HasPrefix(got, "commit ") || !strings.HasSuffix(got, " add counter") {
		t.Fatalf("status = %q (%s)", got, a.review.problem)
	}
	if files := a.review.changes.Files; len(files) != 1 || files[0].Path != "counter.go" {
		t.Fatalf("reviewed %+v", files)
	}
	a.clearToast()
	shot(t, a, "review-commit-result")
	clickReview(t, a, "review-inspect")
	a.review.report.Findings[0].Replacement = ""
	clickReview(t, a, "review-open")
	if a.diffSource != "branch" || a.branchPath != "counter.go" || a.palx.compare[1] != a.review.head {
		t.Fatalf("finding showed source=%s path=%q compare=%v", a.diffSource, a.branchPath, a.palx.compare)
	}

	// The first commit of the repository (an empty one before it) still diffs
	// against the empty tree, and the saved list names each diff.
	if _, err := loadRefsChanges(ctx, a.ws.Root, codereview.EmptyTree, "HEAD"); err != nil {
		t.Fatal(err)
	}
	a.review.history, a.review.historyLoaded = nil, false
	clickReview(t, a, "review-history")
	if rows := a.reviewHistoryRows(); len(rows) != 1 || !strings.Contains(rows[0].Meta, "add counter") {
		t.Fatalf("rows = %+v", rows)
	}
	shot(t, a, "review-choices-history")

	clickReview(t, a, "review-diff-staged")
	if !strings.Contains(a.review.problem, "no text changes") || a.reviewViewState().Status != "staged changes" {
		t.Fatalf("staged: %q", a.review.problem)
	}
	clickReview(t, a, "review-history")
	if !a.review.listing {
		t.Fatal("no way back to the choices")
	}
}

func TestCodeReviewRowShowsActivityAndFindings(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{})
	r := &a.review
	// A running review, driven by hand: no reviewer is started.
	r.open, r.running, r.dir, r.scope = true, true, a.gitDir(), codereview.ScopeStaged
	r.changes.Files = []codereview.FileDiff{{Path: "counter.go"}, {Path: "other.go"}}
	r.opened = map[string]bool{}
	for i, lens := range codereview.Lenses(nil)[:2] {
		r.agents = append(r.agents, reviewAgentRow{Name: lens.Name, State: "queued", Class: "queued", Index: i, lens: lens, opened: map[string]bool{}})
	}
	if err := a.opencodePanelAction(ctx, "opencode-panel-open"); err != nil {
		t.Fatal(err)
	}
	a.applyReviewJob(subagent.JobEvent{Name: "Concurrency", Status: subagent.StatusRunning, ToolCalls: 1, Activity: "read counter.go"})
	if got := r.agents[0].State; got != "reading · 1 of 2 files · 1 calls" {
		t.Fatalf("state = %q", got)
	}
	clickReview(t, a, "review-agent-0")
	if lines := a.reviewViewState().Agents[0].Lines; len(lines) != 2 || lines[0] != "read counter.go" {
		t.Fatalf("activity = %q", lines)
	}
	shot(t, a, "review-row-running")

	answer, _ := reviewProvider{}.Stream(ctx, agent.Request{Messages: []agent.Message{{Content: "Your concern: Concurrency"}}}, nil)
	a.applyReviewJob(subagent.JobEvent{Name: "Concurrency", Status: subagent.StatusCompleted, Summary: answer.Text})
	view := a.reviewViewState()
	if !view.Running || len(view.Agents[0].Findings) != 1 || view.Progress != "1 of 2 reviewers done · 1 of 2 changed files opened" {
		t.Fatalf("view = %+v", view)
	}
	clickReview(t, a, "review-peek-0-0")
	if a.mode != "changes" || a.diffPath != "counter.go" {
		t.Fatalf("finding showed mode=%s path=%q", a.mode, a.diffPath)
	}
	shot(t, a, "review-row-findings")
	clickReview(t, a, "review-agent-0")
	if a.reviewViewState().Agents[0].Open {
		t.Fatal("the row did not fold")
	}
}
