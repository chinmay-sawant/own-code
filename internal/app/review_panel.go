package app

// The review panel: its height and drag handle, app-owned scrolling (the
// engine cannot move an inner overflow box), and the saved list of reviews.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

const (
	reviewViewportID = "review-body"
	reviewInnerID    = "review-inner"
	reviewDividerID  = "review-divider"

	reviewDefaultRatio = 0.45
	reviewMinRatio     = 0.20
	reviewMaxRatio     = 0.70
	reviewStep         = 0.05
	reviewMinH         = 180
	reviewRestH        = 300 // room kept for the chat and the composer

	reviewHistoryLimit = 20
	reviewHistoryMax   = 4 << 20
)

// reviewRecord is one finished review as it is saved.
type reviewRecord struct {
	At    time.Time        `json:"at"`
	Dir   string           `json:"dir"`
	Scope codereview.Scope `json:"scope"`
	Base  string           `json:"base,omitempty"`
	// Head and Subject name the one commit that was picked, if one was.
	Head    string            `json:"head,omitempty"`
	Subject string            `json:"subject,omitempty"`
	Files   []string          `json:"files"`
	Report  codereview.Report `json:"report"`
	// Sums are the reviewed files' hashes, so an old recommendation is not
	// drawn over code that has since changed.
	Sums map[string]string `json:"sums,omitempty"`
}

func (rec reviewRecord) selection() codereview.Selection {
	return codereview.Selection{Scope: rec.Scope, Base: rec.Base, Head: rec.Head, Subject: rec.Subject}
}

func (r *codeReviewState) selection() codereview.Selection {
	return codereview.Selection{Scope: r.scope, Base: r.base, Head: r.head, Subject: r.subject}
}

const reviewRecentCommits = 3

// reviewChoiceRow is one diff the list offers; Key follows "review-diff:".
type reviewChoiceRow struct{ Key, Title, Meta string }

// showReviewList shows the diffs to pick from and the saved reviews. The
// commits are read here, not on every refresh.
func (a *App) showReviewList(ctx context.Context) {
	r := &a.review
	r.listing, r.inspecting, r.scroll, r.commits = true, false, 0, nil
	if r.dir != "" {
		ctx, cancel := context.WithTimeout(ctx, gitTimeout)
		defer cancel()
		// A repository without a commit has none to offer.
		r.commits, _ = codereview.RecentCommits(ctx, reviewRecentCommits, a.reviewGit(r.dir))
	}
	a.refresh()
}

func (a *App) reviewChoices() []reviewChoiceRow {
	rows := []reviewChoiceRow{
		{Key: "staged", Title: "Staged changes", Meta: "What the next commit records"},
		{Key: "working", Title: "Uncommitted changes", Meta: "Staged, unstaged and new files"},
	}
	for i, c := range a.review.commits {
		rows = append(rows, reviewChoiceRow{Key: strconv.Itoa(i), Title: c.Subject, Meta: "Commit " + codereview.Short(c.Hash)})
	}
	return rows
}

// reviewChoice starts the review of the diff picked in the list.
func (a *App) reviewChoice(ctx context.Context, key string) error {
	var sel codereview.Selection
	switch key {
	case "staged":
		sel.Scope = codereview.ScopeStaged
	case "working":
		sel.Scope = codereview.ScopeWorking
	default:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(a.review.commits) || a.review.dir != a.gitDir() {
			return nil
		}
		sel = a.review.commits[i].Selection()
	}
	return a.startSelectedReview(ctx, "", sel)
}

type reviewHistoryRow struct {
	Index       int
	Title, Meta string
}

func (a *App) reviewHeight() int {
	ratio := a.review.ratio
	if ratio == 0 {
		ratio = reviewDefaultRatio
	}
	h := min(int(ratio*float64(a.viewportH)), a.viewportH-a.zx(reviewRestH))
	return max(h, a.zx(reviewMinH))
}

func (a *App) setReviewRatio(ratio float64) bool {
	ratio = min(max(ratio, reviewMinRatio), reviewMaxRatio)
	if ratio == a.review.ratio {
		return false
	}
	before := a.reviewHeight()
	a.review.ratio = ratio
	// The chat above and the review body both follow their own end. Apply the
	// new height to them in this frame: measuring it on the next one would draw
	// every drag step in the wrong place first, which shows as flicker.
	grew := a.reviewHeight() - before
	a.openCode.scroll.viewH = max(a.openCode.scroll.viewH-grew, 0)
	if most, ok := a.reviewMaxScroll(); ok {
		a.review.scroll = min(a.review.scroll, max(most-grew, 0))
	}
	a.refresh()
	return true
}

func (a *App) startReviewDrag() {
	r := &a.review
	r.dragging, r.dragDy = true, 0
	r.dragStart = float64(a.reviewHeight()) / float64(max(a.viewportH, 1))
	a.refresh()
}

// dragReview moves the top edge: dragging up makes the panel taller.
func (a *App) dragReview(dy float64) bool {
	r := &a.review
	r.dragDy += dy
	return a.setReviewRatio(r.dragStart - r.dragDy/float64(max(a.viewportH, 1)))
}

func (a *App) handleReviewDividerKey(ctx context.Context, key string) (bool, error) {
	ratio := float64(a.reviewHeight()) / float64(max(a.viewportH, 1))
	switch key {
	case "arrowup":
		ratio += reviewStep
	case "arrowdown":
		ratio -= reviewStep
	case "home":
		ratio = reviewDefaultRatio
	default:
		return true, nil
	}
	a.setReviewRatio(ratio)
	a.persistSession()
	return true, a.page.Redraw(ctx)
}

// reviewMaxScroll is how far the panel's body can move.
func (a *App) reviewMaxScroll() (int, bool) {
	vp, ok := a.page.BoxByID(reviewViewportID)
	if !ok {
		return 0, false
	}
	inner, ok := a.page.BoxByID(reviewInnerID)
	if !ok {
		return 0, false
	}
	return max(int(inner.H)-int(vp.H), 0), true
}

// clampReviewScroll keeps the offset valid after the panel or its text changed.
func (a *App) clampReviewScroll() bool {
	most, ok := a.reviewMaxScroll()
	if !ok || a.review.scroll <= most {
		return false
	}
	a.review.scroll = most
	a.refresh()
	return true
}

func (a *App) reviewWheelAt(x, y, dy float64) bool {
	if !a.openCode.panelOpen || !a.review.open || dy == 0 {
		return false
	}
	vp, ok := a.page.BoxByID(reviewViewportID)
	if !ok || x < vp.X || x > vp.X+vp.W || y < vp.Y || y > vp.Y+vp.H {
		return false
	}
	most, _ := a.reviewMaxScroll()
	a.review.scroll = min(max(a.review.scroll-int(dy*float64(a.zx(openCodeTranscriptWheelStep))), 0), most)
	a.refresh()
	return true
}

// toggleReviews is the activity rail button: it shows the saved reviews, or
// the running one, and hides the panel when it is already showing.
func (a *App) toggleReviews(ctx context.Context) error {
	r := &a.review
	dir := a.gitDir()
	if a.openCode.panelOpen && r.open && r.dir == dir {
		r.open = false
		a.refresh()
		return nil
	}
	if r.running && r.dir != dir {
		a.showToast("info", reviewTaskTitle, "A review of another repository is running.")
		a.refresh()
		return nil
	}
	if !r.running {
		r.dir, r.problem = dir, ""
		a.showReviewList(ctx)
	}
	r.open = true
	a.refresh()
	return a.opencodePanelAction(ctx, "opencode-panel-open")
}

func (a *App) reviewHistoryPath() string {
	if a.sessionPath == "" {
		return ""
	}
	return strings.TrimSuffix(a.sessionPath, ".json") + ".reviews.json"
}

// reviewHistory is the saved reviews, newest first.
func (a *App) reviewHistory() []reviewRecord {
	r := &a.review
	if r.historyLoaded {
		return r.history
	}
	r.historyLoaded = true
	path := a.reviewHistoryPath()
	if path == "" {
		return r.history
	}
	file, err := os.Open(path)
	if err != nil {
		return r.history
	}
	defer func() { _ = file.Close() }()
	var saved []reviewRecord
	if json.NewDecoder(io.LimitReader(file, reviewHistoryMax)).Decode(&saved) == nil {
		r.history = saved
	}
	return r.history
}

// rememberReview adds the review just finished to the saved list.
func (a *App) rememberReview() {
	r := &a.review
	record := reviewRecord{At: time.Now(), Dir: r.dir, Scope: r.scope, Base: r.base, Head: r.head, Subject: r.subject, Report: r.report, Sums: r.sums}
	for _, file := range r.changes.Files {
		record.Files = append(record.Files, file.Path)
	}
	history := append([]reviewRecord{record}, a.reviewHistory()...)
	r.history = history[:min(len(history), reviewHistoryLimit)]
	path := a.reviewHistoryPath()
	if path == "" {
		return
	}
	data, err := json.Marshal(r.history)
	// The file quotes the user's code: keep it private and replace it whole.
	if err == nil {
		err = os.WriteFile(path+".tmp", data, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		a.recordNotification("error", reviewTaskTitle, "The review could not be saved: "+err.Error())
	}
}

// openPastReview shows a saved review in the panel.
func (a *App) openPastReview(index int) {
	r := &a.review
	history := a.reviewHistory()
	if r.running || index < 0 || index >= len(history) || history[index].Dir != a.gitDir() {
		return
	}
	record := history[index]
	r.dir, r.scope, r.base, r.report, r.sums = record.Dir, record.Scope, record.Base, record.Report, record.Sums
	r.head, r.subject = record.Head, record.Subject
	r.changes = codereview.Changes{}
	for _, path := range record.Files {
		r.changes.Files = append(r.changes.Files, codereview.FileDiff{Path: path})
	}
	r.agents, r.problem, r.unsaved, r.stale, r.fixStale = nil, "", 0, false, false
	r.open, r.listing, r.inspecting, r.index, r.scroll = true, false, false, 0, 0
	a.refresh()
}

func (a *App) reviewHistoryRows() []reviewHistoryRow {
	var rows []reviewHistoryRow
	now := time.Now()
	for i, record := range a.reviewHistory() {
		if record.Dir != a.gitDir() {
			continue
		}
		when := record.At.Format("2 Jan 15:04")
		if record.At.Format("2006-01-02") == now.Format("2006-01-02") {
			when = "Today " + record.At.Format("15:04")
		}
		rows = append(rows, reviewHistoryRow{
			Index: i,
			Title: when + " · " + findingsLabel(len(record.Report.Findings)),
			Meta:  fmt.Sprintf("%s · %s", filesLabel(len(record.Files)), record.selection().Label()),
		})
	}
	return rows
}

// reviewSum hashes a workspace file; a missing file has the empty hash.
func (a *App) reviewSum(path string) string {
	full := a.wsFull(path)
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() > reviewFixMax {
		return ""
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// reviewSums records the files the findings recommend changes to.
func (a *App) reviewSums(findings []codereview.Finding) map[string]string {
	sums := map[string]string{}
	for _, f := range findings {
		rel := f.FixPath
		if rel == "" {
			rel = f.Path
		}
		if !safeReviewPath(rel) || sensitive.Path(rel) {
			continue
		}
		if paths := a.repoPaths([]string{rel}); len(paths) > 0 {
			sums[paths[0]] = a.reviewSum(paths[0])
		}
	}
	return sums
}
