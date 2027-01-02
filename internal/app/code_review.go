package app

// Pre-commit code review: parallel reviewer subagents over the Git changes, a
// report card in the chat panel, and a reminder when a commit skipped it.

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentbridge"
	"github.com/chinmay-sawant/own-code/internal/agenttools"
	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

const (
	reviewCommand     = "/review"
	reviewPromptLimit = 11000
	reviewTaskTitle   = "Code review"
)

type codeReviewState struct {
	events chan reviewEvent
	gen    int

	// The current or last review.
	open, running, inspecting, stale bool
	dir                              string
	scope                            codereview.Scope
	base, head, subject              string
	commits                          []codereview.Commit
	changes                          codereview.Changes
	report                           codereview.Report
	fix                              changeSet
	agents                           []reviewAgentRow
	openAgent                        string          // the reviewer row shown unfolded
	opened                           map[string]bool // changed files any reviewer read
	sums                             map[string]string
	fixStale                         bool

	// The panel's size and position, and the saved reviews.
	ratio, dragStart, dragDy         float64
	dragging, listing, historyLoaded bool
	scroll                           int
	history                          []reviewRecord
	shownAt                          time.Time // when the saved review on screen was made
	index, taskID                    int
	// full is the dedicated review layout; form* is its reviewer editor.
	full, formOpen                bool
	formOld                       string // the reviewer being edited, empty for a new one
	formOwn                       bool   // one the user added, or is adding
	formName, formFocus, formFile string
	formStart                     [3]string // the fields as they were opened
	formProblem                   string
	sideScroll                    int
	// reviewers is what the user changed about them; see review_store.go.
	reviewers        codereview.Settings
	reviewersProblem string

	ask     *reviewAsk
	problem string
	unsaved int

	// reviewed holds repository+file-change hashes a review has covered.
	reviewed map[string]bool
	// dismissed holds reminders the user closed, so they stay closed.
	dismissed map[string]bool
	reminder  *reviewReminder
}

// reviewReminder nags until the user reviews the changes or closes it.
type reviewReminder struct {
	dir, key       string
	base           string // set once the changes are committed
	title, message string
}

type reviewEvent struct {
	gen    int
	job    *subagent.JobEvent
	done   bool
	report codereview.Report
	stale  bool
	err    error
}

type reviewAgentRow struct {
	Name, State, Class string

	Index int
	// Filled for the unfolded row only.
	Open     bool
	Lines    []string
	Findings []reviewPeekView

	lens     codereview.Lens
	opened   map[string]bool
	activity []string
	findings []codereview.Finding
}

// reviewPeekView is a finding of one reviewer, shown before the others finish.
type reviewPeekView struct {
	ID, Title, Meta string
	Lines           []string
}

const reviewActivityLimit = 6

// reviewCountRow is one kind of problem: "2" and "missing test cases".
type reviewCountRow struct {
	Index, N int
	Label    string
}

// reviewItemRow is one finding in the full layout's list.
type reviewItemRow struct {
	Index                 int
	Severity, Title, Meta string
}

type reviewFindingView struct {
	Position, Title, Severity, Category, Reviewer, Location string
	Reasoning, Suggestion                                   []string
	HasCode, FixStale                                       bool
	HasPrev, HasNext, Linkable                              bool
}

type reviewView struct {
	Show, Running, Inspecting, Done bool
	Listing, HasHistory             bool
	Height, Top                     int
	Dragging                        bool
	Choices                         []reviewChoiceRow
	History                         []reviewHistoryRow
	Title, Status, Problem          string
	Progress                        string
	Notes                           []string
	Agents                          []reviewAgentRow
	Counts                          []reviewCountRow
	Items                           []reviewItemRow
	Calls                           string
	Finding                         *reviewFindingView
	// The dedicated layout.
	Full             bool
	Form             reviewerForm
	ReviewersProblem string
	ReviewersOn      int
	// A review waiting to be confirmed.
	Ask, AskReviewers string
	AskFiles          []string
	Reviewers         []reviewerRow
	Past              []reviewHistoryRow
	SideTop           int
}

type reviewReminderView struct {
	Show, Popup    bool
	Title, Message string
}

func (a *App) reviewGit(dir string) codereview.Git {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		return gitBytes(ctx, dir, args...)
	}
}

// startCodeReview reviews the staged or uncommitted changes, or with a base
// what was committed since it. request is what the developer typed after
// /review, if anything.
func (a *App) startCodeReview(ctx context.Context, request, base string) error {
	return a.startSelectedReview(ctx, request, reviewSince(base))
}

// reviewSince is what was committed since base, or the automatic choice
// without one.
func reviewSince(base string) codereview.Selection {
	if base == "" {
		return codereview.Selection{}
	}
	return codereview.Selection{Scope: codereview.ScopeCommitted, Base: base}
}

// startSelectedReview opens the card and launches the reviewers on one diff.
func (a *App) startSelectedReview(ctx context.Context, request string, sel codereview.Selection) error {
	r := &a.review
	if r.running {
		r.open, r.inspecting, r.listing, r.scroll = true, false, false, 0
		a.showToast("info", reviewTaskTitle, "A review is already running.")
		return a.opencodePanelAction(ctx, "opencode-panel-open")
	}
	dir := a.gitDir()
	if dir == "" {
		a.showToast("info", reviewTaskTitle, "Open a Git repository to review changes.")
		a.refresh()
		return nil
	}
	if a.commitDialogOpen {
		if msg := strings.TrimSpace(a.commitDialogMsg); msg != "" {
			request = strings.TrimSpace("Commit message: " + msg + "\n" + request)
		}
		a.closeCommitDialog()
	}
	r.gen++
	r.ask = nil
	r.open, r.inspecting, r.stale, r.running = true, false, false, false
	r.listing, r.scroll, r.sums, r.fixStale = false, 0, nil, false
	r.dir, r.index, r.problem, r.shownAt = dir, 0, "", time.Time{}
	r.scope, r.base, r.head, r.subject = sel.Scope, sel.Base, sel.Head, sel.Subject
	r.report, r.agents, r.changes = codereview.Report{}, nil, codereview.Changes{}
	r.openAgent, r.opened = "", map[string]bool{}
	fail := func(msg string) error {
		r.problem = msg
		a.refresh()
		return a.opencodePanelAction(ctx, "opencode-panel-open")
	}

	gctx, cancel := context.WithTimeout(ctx, 2*gitTimeout)
	defer cancel()
	// An automatic choice is made again afterwards, so staging or unstaging
	// during the review counts as a change.
	asked := sel
	sel, changes, err := codereview.CollectSelection(gctx, dir, sel, a.reviewGit(dir))
	if err != nil {
		return fail(err.Error())
	}
	r.scope, r.changes = sel.Scope, changes
	if len(changes.Files) == 0 {
		return fail("There are no text changes to review.")
	}
	if !a.anyOpenCodeConnected() {
		return fail("Connect a provider in Settings to run a review.")
	}
	lenses, err := a.reviewLenses(dir)
	if err != nil {
		return fail(err.Error())
	}
	applicable, skipped := codereview.Applicable(lenses, changes)
	if len(applicable) == 0 {
		return fail("No enabled reviewer applies to this change. Turn some on in the Code reviews view.")
	}
	mgr, root, err := a.newReviewManager(dir, r.gen, codereview.ToolBudget(changes))
	if err != nil {
		return fail(err.Error())
	}
	r.unsaved = len(a.dirtyRelPaths(root))
	for _, lens := range applicable {
		r.agents = append(r.agents, reviewAgentRow{Name: lens.Name, State: "queued", Class: "queued", Index: len(r.agents), lens: lens, opened: map[string]bool{}})
	}
	for _, name := range skipped {
		r.agents = append(r.agents, reviewAgentRow{Name: name, State: "skipped: no code changed", Class: "skipped", Index: len(r.agents)})
	}
	r.running = true
	runCtx, stop := context.WithCancel(a.openCode.lifeCtx)
	r.taskID = a.startActivityTask(reviewTaskTitle, fmt.Sprintf("%d reviewers on %s", len(applicable), filesLabel(len(changes.Files))), stop)

	gen, events, page, git, life := r.gen, r.events, a.page, a.reviewGit(dir), a.openCode.lifeCtx
	go func() {
		defer stop()
		defer mgr.Close()
		ev := reviewEvent{gen: gen, done: true}
		ev.report, ev.err = codereview.Run(runCtx, mgr, lenses, changes, request)
		if ev.err == nil {
			cctx, done := context.WithTimeout(runCtx, 2*gitTimeout)
			_, now, err := codereview.CollectSelection(cctx, dir, asked, git)
			done()
			ev.stale = err == nil && !sameChanges(changes, now)
		}
		select {
		case events <- ev:
			if page != nil {
				page.WantFrameIn(0)
			}
		case <-life.Done():
		}
	}()
	a.refresh()
	return a.opencodePanelAction(ctx, "opencode-panel-open")
}

// newReviewManager builds a read-only subagent manager for one review, using
// the configured subagent model.
func (a *App) newReviewManager(dir string, gen, toolBudget int) (*subagent.Manager, string, error) {
	root, err := remote.EvalSymlinks(dir)
	if err != nil {
		return nil, "", fmt.Errorf("could not resolve the repository folder")
	}
	// Reviewers only read one set of changes: one ignored-files listing is
	// enough for the whole run.
	tools, err := agentbridge.NewRegistryWith(root, agenttools.WithIgnoredSnapshot())
	if err != nil {
		return nil, "", fmt.Errorf("reviewer tools could not be prepared")
	}
	st := openCodeSettingsValue(a.settings.OpenCode)
	models := append(a.allOpenCodeModels()[:0:0], a.allOpenCodeModels()...)
	var parent agent.ModelTarget
	providerID, modelID := a.openCodeSessionModel(a.openCode.selectedSessionID)
	for _, m := range agent.FilterEligible(models) {
		if m.ProviderID == providerID && m.ID == modelID {
			parent, _ = agent.ResolveModel(m)
		}
	}
	cfg := subagent.Config{
		Enabled:       true,
		MaxConcurrent: st.SubagentMaxConcurrent,
		// A step makes at least one call, so the spare steps are for answering.
		MaxSteps:     toolBudget + 4,
		MaxToolCalls: toolBudget,
		Catalog:      models,
		DefaultModel: agent.PreferredDefaultModel,
		ParentTarget: parent,
		WorktreeRoot: root,
		BindContext:  agentbridge.BindContext,
		Approver:     agentbridge.NewPolicyApprover(agenttools.DefaultPolicy(), nil),
		BuildTools: func(role subagent.RoleSpec) (agent.ToolRegistry, error) {
			return subagent.FilteredToolRegistry(tools, role.AllowedTools), nil
		},
	}
	// With subagents switched off, an explicitly requested review still runs,
	// on the chat's own model.
	if st.SubagentsDisabled {
		cfg.DefaultProviderID, cfg.DefaultModelID = providerID, modelID
	} else {
		cfg.DefaultProviderID, cfg.DefaultModelID = st.SubagentProviderID, st.SubagentModelID
	}
	registry, testClient := a.openCodeBackendRegistry(), a.openCode.testSubagentProvider
	cfg.BuildProvider = func(_ context.Context, target agent.ModelTarget) (agent.Provider, func(), error) {
		if testClient != nil {
			return testClient, nil, nil
		}
		return buildProviderForTarget(registry, dir, target)
	}
	events, life, page := a.review.events, a.openCode.lifeCtx, a.page
	cfg.OnEvent = func(ev subagent.JobEvent) {
		select {
		case events <- reviewEvent{gen: gen, job: &ev}:
			if page != nil {
				page.WantFrameIn(0)
			}
		case <-life.Done():
		}
	}
	mgr, err := subagent.NewManager(cfg)
	if err != nil {
		return nil, "", err
	}
	return mgr, root, nil
}

// receiveCodeReview applies reviewer progress on the UI thread.
func (a *App) receiveCodeReview(ctx context.Context) bool {
	r := &a.review
	changed := false
	for {
		select {
		case ev := <-r.events:
			if ev.gen != r.gen || !r.running {
				continue
			}
			changed = true
			switch {
			case ev.job != nil:
				a.applyReviewJob(*ev.job)
			case ev.done:
				a.finishCodeReview(ev)
			}
		default:
			if changed {
				a.refresh()
				if a.page != nil {
					_ = a.page.Redraw(ctx)
				}
			}
			return changed
		}
	}
}

func (a *App) applyReviewJob(ev subagent.JobEvent) {
	// A late event must not bring a finished or cancelled row back to life.
	if !a.review.running {
		return
	}
	done := 0
	for i := range a.review.agents {
		row := &a.review.agents[i]
		if row.Name == ev.Name {
			a.applyReviewRow(row, ev)
		}
		if row.Class == "skipped" || subagent.JobStatus(row.Class).IsTerminal() {
			done++
		}
	}
	if task := a.activityTasks[a.review.taskID]; task != nil {
		task.Done, task.Total = done, len(a.review.agents)
	}
}

func (a *App) applyReviewRow(row *reviewAgentRow, ev subagent.JobEvent) {
	r := &a.review
	row.Class, row.State = string(ev.Status), string(ev.Status)
	if ev.Activity != "" {
		row.activity = append(row.activity, ev.Activity)
		row.activity = row.activity[max(len(row.activity)-reviewActivityLimit, 0):]
		if path, ok := strings.CutPrefix(ev.Activity, "read "); ok && slices.ContainsFunc(r.changes.Files, func(f codereview.FileDiff) bool { return f.Path == path }) {
			row.opened[path], r.opened[path] = true, true
		}
	}
	switch {
	case ev.Status == subagent.StatusFailed:
		row.State, _ = reviewFailure(ev.Detail)
	case ev.Status == subagent.StatusRunning && ev.ToolCalls > 0:
		row.State = fmt.Sprintf("reading · %d of %d files · %d calls", len(row.opened), len(r.changes.Files), ev.ToolCalls)
	case ev.Status == subagent.StatusCompleted:
		findings, err := codereview.ParseFindings(ev.Summary, row.lens)
		if err != nil {
			row.Class = string(subagent.StatusFailed)
			row.State, _ = reviewFailure(err.Error())
			return
		}
		row.findings, row.State = findings, findingsLabel(len(findings))
		// Remember the files as they are now, so a recommendation opened
		// before the end is not drawn over later edits.
		if r.sums == nil {
			r.sums = map[string]string{}
		}
		for path, sum := range a.reviewSums(nil, findings) {
			if _, known := r.sums[path]; !known {
				r.sums[path] = sum
			}
		}
	}
}

// reviewAgentRows is the reviewer list, with the unfolded row's details.
func (a *App) reviewAgentRows() []reviewAgentRow {
	rows := slices.Clone(a.review.agents)
	for i := range rows {
		row := &rows[i]
		if row.Name != a.review.openAgent {
			continue
		}
		row.Open = true
		switch subagent.JobStatus(row.Class) {
		case subagent.StatusQueued:
			row.Lines = []string{"Waiting for a free reviewer slot."}
		case subagent.StatusRunning:
			row.Lines = append(slices.Clone(row.activity), "Waiting for the model…")
		case subagent.StatusCompleted:
			if len(row.findings) == 0 {
				row.Lines = []string{"No problems found."}
			}
		default:
			row.Lines = []string{"This reviewer did not finish."}
		}
		for n, f := range row.findings {
			row.Findings = append(row.Findings, reviewPeekView{
				ID: fmt.Sprintf("%d-%d", i, n), Title: f.Title, Meta: f.Severity + " · " + findingLocation(f),
				Lines: append(textLines(f.Reasoning), textLines(f.Suggestion)...),
			})
		}
	}
	return rows
}

// toggleReviewAgent unfolds one reviewer's row, or folds it again.
func (a *App) toggleReviewAgent(index int) {
	r := &a.review
	if index < 0 || index >= len(r.agents) {
		return
	}
	if name := r.agents[index].Name; r.openAgent != name {
		r.openAgent = name
	} else {
		r.openAgent = ""
	}
	a.refresh()
}

// peekReview shows the code of a finding listed under its reviewer. id is
// "<reviewer>-<finding>".
func (a *App) peekReview(ctx context.Context, id string) error {
	r := &a.review
	var i, n int
	if _, err := fmt.Sscanf(id, "%d-%d", &i, &n); err != nil || i < 0 || i >= len(r.agents) || n < 0 || n >= len(r.agents[i].findings) {
		return nil
	}
	// The full layout hides the editor: showing the code leaves it.
	r.full = false
	err := a.showReviewFinding(ctx, r.agents[i].findings[n])
	a.refresh()
	return err
}

func (a *App) finishCodeReview(ev reviewEvent) {
	r := &a.review
	r.running = false
	a.discardActivityTask(r.taskID)
	if ev.err != nil {
		r.problem = "The review was cancelled."
		// A reviewer that never finished must not keep reading.
		for i := range r.agents {
			if row := &r.agents[i]; row.Class != "skipped" && !subagent.JobStatus(row.Class).IsTerminal() {
				row.Class, row.State = string(subagent.StatusCanceled), "cancelled"
			}
		}
		a.recordNotification("info", reviewTaskTitle, r.problem)
		return
	}
	r.report, r.stale = ev.report, ev.stale
	seen := r.sums
	r.sums = a.reviewSums(r.changes.Files, r.report.Findings)
	maps.Copy(r.sums, seen) // the earlier hash wins
	for _, failed := range r.report.Failed {
		name, why, _ := strings.Cut(failed, ": ")
		for i := range r.agents {
			if r.agents[i].Name == name {
				r.agents[i].Class = "failed"
				r.agents[i].State, _ = reviewFailure(why)
			}
		}
	}
	if r.report.Completed == 0 {
		r.problem = "No reviewer could finish, so nothing was reviewed."
		a.recordNotification("error", reviewTaskTitle, r.problem+" "+strings.Join(failureNotes(r.report.Failed), " "))
		return
	}
	summary := findingsLabel(len(r.report.Findings)) + " in " + filesLabel(len(r.changes.Files))
	kind := "success"
	if len(r.report.Failed) > 0 {
		kind = "info"
		summary += fmt.Sprintf(" · %d of %d reviewers did not finish", len(r.report.Failed), len(r.agents)-len(r.report.Skipped))
	}
	a.recordNotification(kind, "Code review finished", summary)
	a.showToast(kind, "Code review finished", summary)
	a.rememberReview()
	// Only a complete review of the current changes counts as reviewed.
	if len(r.report.Failed) > 0 || r.stale {
		return
	}
	if r.reviewed == nil {
		r.reviewed = map[string]bool{}
	}
	for _, file := range r.changes.Files {
		r.reviewed[r.dir+"\x00"+file.Hash] = true
	}
	// An older commit picked by hand does not cover the ones after it.
	if r.reminder != nil && r.reminder.dir == r.dir && r.reminder.base == r.base && a.reviewReachesHead() {
		r.reminder = nil
	}
}

func (a *App) reviewReachesHead() bool {
	if a.review.head == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(a.openCode.lifeCtx, gitTimeout)
	defer cancel()
	head, err := gitText(ctx, a.review.dir, "rev-parse", "--verify", "-q", "HEAD")
	return err == nil && head == a.review.head
}

// unreviewedStaged returns the staged changes no review has covered, as a key
// that changes when they do.
func (a *App) unreviewedStaged(ctx context.Context) (string, int) {
	dir := a.gitDir()
	if dir == "" {
		return "", 0
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	changes, err := codereview.Collect(ctx, dir, codereview.ScopeStaged, "", a.reviewGit(dir))
	if err != nil {
		return "", 0
	}
	var key strings.Builder
	n := 0
	for _, file := range changes.Files {
		if !a.review.reviewed[dir+"\x00"+file.Hash] {
			key.WriteString(file.Hash)
			n++
		}
	}
	return key.String(), n
}

// remindBeforeCommit raises the reminder when the commit dialog opens.
func (a *App) remindBeforeCommit(ctx context.Context) {
	key, n := a.unreviewedStaged(ctx)
	r := &a.review
	if n == 0 || r.dismissed[key] || (r.reminder != nil && r.reminder.base != "") {
		return
	}
	r.reminder = &reviewReminder{dir: a.gitDir(), key: key, title: "Code review not done",
		message: filesLabel(n) + " staged without a review. Run one before you commit or push."}
}

// beforeCommit captures, ahead of a commit, whether it skips the review. The
// returned function is called only when the commit succeeds.
func (a *App) beforeCommit(ctx context.Context) func(subject string) {
	key, n := a.unreviewedStaged(ctx)
	if n == 0 {
		return func(string) { a.review.reminder = nil }
	}
	dir := a.gitDir()
	base := codereview.EmptyTree
	if head, err := gitText(ctx, dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil && head != "" {
		base = head
	}
	return func(subject string) {
		r := &a.review
		a.recordNotification("info", "Committed without code review", subject)
		if r.dismissed[key] {
			return
		}
		// Keep the earliest unreviewed base so one review covers every commit.
		if r.reminder != nil && r.reminder.dir == dir && r.reminder.base != "" {
			base = r.reminder.base
		}
		r.reminder = &reviewReminder{dir: dir, key: key, base: base, title: "Code review not done",
			message: "Committed without a review: " + subject + ". Review it before you push."}
	}
}

// dismissReviewReminder closes the reminder for good; history keeps a record.
func (a *App) dismissReviewReminder() {
	r := &a.review
	if r.reminder == nil {
		return
	}
	if r.dismissed == nil {
		r.dismissed = map[string]bool{}
	}
	r.dismissed[r.reminder.key] = true
	a.recordNotification("info", "Code review skipped", "Reminder closed: "+r.reminder.message)
	r.reminder = nil
	a.refresh()
}

func (a *App) reviewReminderViewState() reviewReminderView {
	m := a.review.reminder
	if m == nil || m.dir != a.gitDir() {
		return reviewReminderView{}
	}
	return reviewReminderView{Show: true, Popup: !a.review.running && !a.notificationOpen, Title: m.title, Message: m.message}
}

func (a *App) reviewViewState() reviewView {
	r := &a.review
	if r.full {
		return a.reviewFullView()
	}
	if !r.open || r.dir != a.gitDir() {
		return reviewView{}
	}
	return a.reviewCardView()
}

// reviewCardView is the review card, in the chat panel or the full layout.
func (a *App) reviewCardView() reviewView {
	r := &a.review
	v := reviewView{Show: true, Running: r.running, Problem: r.problem, Agents: a.reviewAgentRows(),
		Height: a.reviewHeight(), Top: -r.scroll, Dragging: r.dragging}
	if ask := r.ask; ask != nil && !r.running {
		return reviewView{Show: true, Title: "Start code review?", Status: ask.scope, Height: v.Height, Dragging: v.Dragging,
			Ask: ask.summary, AskFiles: ask.files, AskReviewers: ask.reviewers}
	}
	if r.listing && !r.running {
		v.Listing, v.Agents, v.Problem = true, nil, ""
		v.Title, v.Status = "Code reviews", "Pick a diff or a past review"
		v.Choices = a.reviewChoices()
		v.History = a.reviewHistoryRows()
		return v
	}
	v.HasHistory = !r.running
	v.Title = "Review of " + filesLabel(len(r.changes.Files))
	v.Status = r.selection().Label()
	if r.running {
		done, total := 0, 0
		for _, row := range r.agents {
			if row.Class != "skipped" {
				total++
			}
			if subagent.JobStatus(row.Class).IsTerminal() {
				done++
			}
		}
		v.Progress = fmt.Sprintf("%d of %d reviewers done · %d of %d changed files opened", done, total, len(r.opened), len(r.changes.Files))
		return v
	}
	if r.stale {
		v.Notes = append(v.Notes, "Files changed while or after this review. Run it again.")
	}
	if r.unsaved > 0 {
		v.Notes = append(v.Notes, filesLabel(r.unsaved)+" with unsaved edits: those edits were not reviewed.")
	}
	if n := len(r.changes.Skipped); n > 0 {
		v.Notes = append(v.Notes, "Not reviewed: "+strings.Join(r.changes.Skipped[:min(n, 3)], ", ")+moreLabel(n-3))
	}
	for _, file := range r.changes.Files {
		if file.Truncated {
			v.Notes = append(v.Notes, "Only part of "+file.Path+" was reviewed (size limit).")
		}
	}
	v.Notes = append(v.Notes, failureNotes(r.report.Failed)...)
	v.Calls = reviewCallsNote(r.report)
	if r.report.Completed == 0 {
		return v
	}
	v.Done, v.Agents = true, nil
	findings := r.report.Findings
	for i := 0; i < len(findings); {
		j := i + 1
		for j < len(findings) && findings[j].Category == findings[i].Category {
			j++
		}
		v.Counts = append(v.Counts, reviewCountRow{Index: i, N: j - i, Label: codereview.CategoryLabel(findings[i].Category, j-i)})
		i = j
	}
	if r.full {
		for i, f := range findings {
			v.Items = append(v.Items, reviewItemRow{Index: i, Severity: f.Severity, Title: f.Title,
				Meta: strings.Trim(findingLocation(f)+" · "+f.Reviewer, " ·")})
		}
	}
	if !r.inspecting || len(findings) == 0 {
		return v
	}
	v.Inspecting = true
	i := min(max(r.index, 0), len(findings)-1)
	f := findings[i]
	v.Finding = &reviewFindingView{
		Position: fmt.Sprintf("%d of %d", i+1, len(findings)), Title: f.Title, Severity: f.Severity,
		Category: codereview.CategoryLabel(f.Category, 1), Reviewer: f.Reviewer, Location: findingLocation(f),
		Reasoning: textLines(f.Reasoning), Suggestion: textLines(f.Suggestion),
		HasCode:  strings.TrimSpace(f.Replacement) != "",
		FixStale: r.fixStale,
		HasPrev:  i > 0, HasNext: i < len(findings)-1, Linkable: f.Path != "",
	}
	return v
}

// inspectReview explains one finding in the card and shows its code in the
// editor area.
func (a *App) inspectReview(ctx context.Context, index int) error {
	r := &a.review
	r.inspecting, r.scroll, r.fixStale = true, 0, false
	r.index = min(max(index, 0), max(len(r.report.Findings)-1, 0))
	var err error
	// The full layout hides the editor: "Show the code" leaves it.
	if !r.full {
		err = a.showReviewCode(ctx)
	}
	a.refresh()
	return err
}

// showReviewCode opens the reviewed diff in its tab, scrolled to the finding.
// A line the diff does not show opens in the file's own tab instead.
func (a *App) showReviewCode(ctx context.Context) error {
	r := &a.review
	if r.index < 0 || r.index >= len(r.report.Findings) {
		return nil
	}
	return a.showReviewFinding(ctx, r.report.Findings[r.index])
}

func (a *App) showReviewFinding(ctx context.Context, f codereview.Finding) error {
	if a.review.dir != a.gitDir() {
		return nil
	}
	if a.showReviewFix(f) {
		return nil
	}
	// No code was recommended: show the code the finding is about.
	if f.Path == "" {
		return nil
	}
	paths := a.repoPaths([]string{f.Path})
	// The path comes from a model: it must stay inside the workspace.
	if len(paths) == 0 || !safeReviewPath(f.Path) {
		a.showToast("info", reviewTaskTitle, "That file is outside the open folders.")
		return nil
	}
	path := paths[0]
	if a.showReviewDiff(ctx, path) && (f.Line == 0 || a.scrollDiffToLine(path, f.Line)) {
		return nil
	}
	if _, err := os.Stat(a.wsFull(path)); err != nil {
		a.showToast("info", reviewTaskTitle, f.Path+" no longer exists.")
		return nil
	}
	a.setMode(ctx, "explorer")
	return a.jumpToDefinition(ctx, path, max(f.Line-1, 0))
}

// showReviewDiff puts path's diff in the editor area, when the reviewed
// changes include it.
func (a *App) showReviewDiff(ctx context.Context, path string) bool {
	r := &a.review
	if r.scope != codereview.ScopeCommitted {
		if findFile(a.changes.Files, path) == nil {
			return false
		}
		a.selectDiff(path)
		return true
	}
	compare := [2]string{r.base, "HEAD"}
	if r.head != "" {
		compare[1] = r.head
	}
	if a.diffSource != "branch" || a.palx.compare != compare {
		a.palx.compareFiles = [2]string{}
		a.mode = "changes"
		a.presentBranchChanges(ctx, compare)
	}
	if a.palx.compare != compare || findFile(a.branchChanges.Files, path) == nil {
		return false
	}
	a.mode, a.diffSource, a.branchPath = "changes", "branch", path
	a.rebuildDiffRows()
	a.resetScroll()
	return true
}

// scrollDiffToLine brings the new-side line into view and marks its change.
func (a *App) scrollDiffToLine(path string, line int) bool {
	no := strconv.Itoa(line)
	for i, row := range a.diffDisplayRows() {
		if row.Cont || (row.NewNo != no && row.RightNo != no) {
			continue
		}
		a.setScrollY(max(i-4, 0) * a.zx(rowH))
		a.changeNav = changeNavigation{path: path, mode: a.mode, group: a.activeGroup(), row: i, scroll: a.scrollY, valid: true}
		return true
	}
	return false
}

func safeReviewPath(path string) bool {
	clean := strings.ReplaceAll(path, `\`, "/")
	return clean != "" && !strings.HasPrefix(clean, "/") && !strings.Contains("/"+clean+"/", "/../")
}

// followUpReview asks the primary agent to act on the findings. Its edits stay
// proposals the user accepts or rejects.
func (a *App) followUpReview(testsOnly bool) error {
	r := &a.review
	if len(r.report.Findings) == 0 {
		return nil
	}
	if a.openCodeRunFor(a.openCode.selectedSessionID) != nil {
		a.showToast("info", reviewTaskTitle, "Wait for the agent's current turn to finish.")
		a.refresh()
		return nil
	}
	picked := r.report.Findings
	task := "Propose fixes for these code review findings. Read the code first and check each one; skip and explain any that is wrong."
	if testsOnly {
		task = "Write tests for these code review findings. Follow the repository's existing test style; each test should fail while the problem exists."
		var missing []codereview.Finding
		for _, f := range picked {
			if f.Category == codereview.CategoryTests {
				missing = append(missing, f)
			}
		}
		if len(missing) > 0 {
			picked = missing
		}
	}
	var b strings.Builder
	b.WriteString(task + "\n")
	for i, f := range picked {
		line := fmt.Sprintf("\n%d. %s:%d %s\n%s\nSuggested: %s\n", i+1, f.Path, f.Line, f.Title, f.Reasoning, f.Suggestion)
		if b.Len()+len(line) > reviewPromptLimit {
			fmt.Fprintf(&b, "\n(%d more findings left out for length.)", len(picked)-i)
			break
		}
		b.WriteString(line)
	}
	r.inspecting, r.full = false, false
	return a.submitOpenCodePrompt(b.String())
}

// reviewFailure turns a reviewer's error into a short state for its row and
// a sentence that says what to do about it.
func reviewFailure(why string) (state, advice string) {
	switch {
	case strings.Contains(why, "HTTP 401"):
		return "sign-in needed", "The provider rejected the API key. Check it in Settings."
	case strings.Contains(why, "HTTP 403"):
		return "no model access", "Your account cannot use this model. Pick another subagent model below."
	case strings.Contains(why, "HTTP 429"):
		return "rate limited", "The model's usage limit was reached. Wait a little or pick another subagent model below."
	case strings.Contains(why, "HTTP 5"):
		return "provider error", "The provider had a server error. Try the review again."
	case strings.Contains(why, "timed out"):
		return "timed out", "The model took too long. Try again or pick another subagent model below."
	case strings.Contains(why, "step limit"):
		return "ran out of steps", "It read too much code to finish. Try again, or review fewer files at once."
	case strings.Contains(why, "did not answer with findings"):
		return "unclear answer", "The model did not reply in the expected format. Try again or pick another subagent model below."
	case strings.Contains(why, "canceled"):
		return "cancelled", "Stopped before it finished."
	}
	if runes := []rune(why); len(runes) > 160 {
		why = string(runes[:160]) + "…"
	}
	return "not finished", "The model request did not complete: " + why
}

// failureNotes says once per cause which reviewers it stopped.
func failureNotes(failed []string) []string {
	var order []string
	names := map[string][]string{}
	for _, f := range failed {
		name, why, _ := strings.Cut(f, ": ")
		_, advice := reviewFailure(why)
		if names[advice] == nil {
			order = append(order, advice)
		}
		names[advice] = append(names[advice], name)
	}
	out := make([]string, 0, len(order))
	for _, advice := range order {
		out = append(out, "Not checked: "+strings.Join(names[advice], ", ")+". "+advice)
	}
	return out
}

// reviewRequest recognizes "/review [what to focus on]" typed in the chat.
func reviewRequest(prompt string) (string, bool) {
	rest, ok := strings.CutPrefix(prompt, reviewCommand)
	if !ok || (rest != "" && !strings.ContainsAny(rest[:1], " \t\n")) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func sameChanges(a, b codereview.Changes) bool {
	if len(a.Files) != len(b.Files) {
		return false
	}
	for i := range a.Files {
		if a.Files[i].Hash != b.Files[i].Hash {
			return false
		}
	}
	return true
}

func newCodeReviewState() codeReviewState {
	return codeReviewState{events: make(chan reviewEvent, 64)}
}

func textLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func findingLocation(f codereview.Finding) string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.Path, f.Line)
	}
	return f.Path
}

func filesLabel(n int) string {
	if n == 1 {
		return "1 changed file"
	}
	return fmt.Sprintf("%d changed files", n)
}

func findingsLabel(n int) string {
	switch n {
	case 0:
		return "No findings"
	case 1:
		return "1 finding"
	}
	return fmt.Sprintf("%d findings", n)
}

func moreLabel(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(" and %d more", n)
}
