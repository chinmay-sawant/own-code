package app

// A review started by a button is confirmed first, in the review card itself.

import (
	"context"
	"fmt"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

const reviewAskFiles = 8

// reviewAsk is a review waiting for the developer's yes.
type reviewAsk struct {
	sel                       codereview.Selection
	request, dir              string
	scope, summary, reviewers string
	files                     []string
	wasOpen                   bool
}

// askReview shows what a review would cover and waits. Whatever stops a review
// from starting is reported at once instead.
func (a *App) askReview(ctx context.Context, sel codereview.Selection) error {
	r := &a.review
	if a.reviewerFormBlocks() {
		return nil
	}
	dir := a.gitDir()
	if r.running || dir == "" {
		return a.startSelectedReview(ctx, "", sel)
	}
	gctx, cancel := context.WithTimeout(ctx, 2*gitTimeout)
	defer cancel()
	resolved, changes, err := codereview.CollectSelection(gctx, dir, sel, a.reviewGit(dir))
	lenses, lensErr := a.reviewLenses(dir)
	applicable, _ := codereview.Applicable(lenses, changes)
	if err != nil || lensErr != nil || len(changes.Files) == 0 || len(applicable) == 0 || !a.anyOpenCodeConnected() {
		return a.startSelectedReview(ctx, "", sel)
	}
	request := ""
	if a.commitDialogOpen {
		if msg := strings.TrimSpace(a.commitDialogMsg); msg != "" {
			request = "Commit message: " + msg
		}
		a.closeCommitDialog()
	}
	names := make([]string, len(applicable))
	for i, lens := range applicable {
		names[i] = lens.Name
	}
	ask := &reviewAsk{
		sel: sel, request: request, dir: dir, scope: resolved.Label(),
		summary:   fmt.Sprintf("Do you want to start? %d reviewers will send %s to your model.", len(names), filesLabel(len(changes.Files))),
		reviewers: strings.Join(names, ", "),
		wasOpen:   r.open && r.dir == dir,
	}
	for _, file := range changes.Files[:min(len(changes.Files), reviewAskFiles)] {
		ask.files = append(ask.files, file.Path)
	}
	if more := len(changes.Files) - reviewAskFiles; more > 0 {
		ask.files = append(ask.files, fmt.Sprintf("and %d more", more))
	}
	if r.dir != dir {
		r.report, r.agents, r.changes, r.problem, r.listing = codereview.Report{}, nil, codereview.Changes{}, "", true
	}
	r.ask, r.open, r.dir, r.inspecting, r.scroll = ask, true, dir, false, 0
	a.refresh()
	return a.opencodePanelAction(ctx, "opencode-panel-open")
}

// confirmReview starts the review that was asked about.
func (a *App) confirmReview(ctx context.Context) error {
	ask := a.review.ask
	if ask == nil || ask.dir != a.gitDir() {
		return nil
	}
	return a.startSelectedReview(ctx, ask.request, ask.sel)
}

func (a *App) cancelReviewAsk() {
	r := &a.review
	if r.ask == nil {
		return
	}
	r.open = r.ask.wasOpen || r.full
	r.ask, r.scroll = nil, 0
	a.refresh()
}
