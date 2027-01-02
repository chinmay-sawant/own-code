package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

func TestCancelledReviewStopsEveryRow(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	r := &a.review
	r.open, r.running, r.dir = true, true, a.gitDir()
	r.scope, r.head, r.subject = codereview.ScopeCommitted, "bf25fc8aaaa", "fix(agent): list ignored files inside the distro and refuse reads when git cannot"
	r.agents = []reviewAgentRow{
		{Name: "a", Class: "running", State: "reading"},
		{Name: "b", Class: "queued", State: "queued"},
		{Name: "c", Class: "completed", State: "1 finding"},
	}
	a.finishCodeReview(reviewEvent{done: true, err: context.Canceled})
	want := []string{"cancelled", "cancelled", "1 finding"}
	for i, row := range r.agents {
		if row.State != want[i] {
			t.Errorf("row %d = %q", i, row.State)
		}
	}
	if r.agents[0].Class != string(subagent.StatusCanceled) {
		t.Errorf("class = %q", r.agents[0].Class)
	}
	if err := a.opencodePanelAction(context.Background(), "opencode-panel-open"); err != nil {
		t.Fatal(err)
	}
	a.clearToast()
	a.refresh()
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	shot(t, a, "review-cancelled")
}
