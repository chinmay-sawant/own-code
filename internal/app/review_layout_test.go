package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewLayout(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{})
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	a.sessionReady = true

	clickReview(t, a, "act-reviews")
	if !a.review.full {
		t.Fatal("the icon did not open the layout")
	}
	if _, ok := a.Page().BoxByID("sidebar"); ok {
		t.Fatal("the sidebar still shows")
	}

	// A reviewer is turned off, one is added, edited and removed.
	clickReview(t, a, "reviewer-4") // Performance
	clickReview(t, a, "reviewer-add")
	for id, text := range map[string]string{"reviewer-name": "Naming", "reviewer-focus": "unclear names"} {
		if err := a.Page().Form().Focus(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := a.Page().Edit().Type(ctx, text); err != nil {
			t.Fatal(err)
		}
	}
	shot(t, a, "review-layout-form")
	clickReview(t, a, "reviewer-save")
	saved, err := loadSettings(a.settingsPath)
	if err != nil || saved.Review == nil || len(saved.Review.Custom) != 1 || saved.Review.Custom[0].Focus != "unclear names" ||
		strings.Join(saved.Review.Disabled, ",") != "Performance" {
		t.Fatalf("saved %+v, %v, form %q", saved.Review, err, a.review.formProblem)
	}
	clickReview(t, a, "reviewer-edit-5")
	if a.review.formName != "Naming" {
		t.Fatalf("editing %q", a.review.formName)
	}
	clickReview(t, a, "reviewer-cancel")

	clickReview(t, a, "reviews-new")
	shot(t, a, "review-layout-ask")
	clickReview(t, a, "review-confirm")
	waitReview(t, a)
	var ran []string
	for _, c := range a.review.report.Calls {
		ran = append(ran, c.Name)
	}
	if got := strings.Join(ran, ","); got != "Concurrency,Error handling,Edge cases,Tests,Naming" {
		t.Fatalf("ran %q (%s)", got, a.review.problem)
	}
	a.clearToast()
	shot(t, a, "review-layout-summary")
	clickReview(t, a, "review-inspect")
	if !a.review.full {
		t.Fatal("inspecting left the layout")
	}
	shot(t, a, "review-layout-finding")

	// A saved review says when the code moved on.
	writeReviewFile(t, a, "counter.go", "package counter\n")
	clickReview(t, a, "reviews-past-0")
	if !a.review.stale {
		t.Fatal("a changed file was not noticed")
	}
	clickReview(t, a, "reviewer-remove-5")
	if len(a.reviewSettingsValue().Custom) != 0 {
		t.Fatal("not removed")
	}
	clickReview(t, a, "review-inspect")
	clickReview(t, a, "review-open")
	if a.review.full {
		t.Fatal("showing the code stayed in the layout")
	}
	shot(t, a, "review-layout-code")
	clickReview(t, a, "act-reviews")
	clickReview(t, a, "act-explorer")
	if a.review.full {
		t.Fatal("Explorer did not leave the layout")
	}
}

func writeReviewFile(t *testing.T, a *App, name, text string) {
	t.Helper()
	if err := os.WriteFile(a.wsFull(name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
