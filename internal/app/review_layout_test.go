package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/codereview"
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
	saved := savedReviewers(t, a)
	if len(saved.Custom) != 1 || saved.Custom[0].Focus != "unclear names" || strings.Join(saved.Disabled, ",") != "Performance" {
		t.Fatalf("saved %+v, form %q", saved, a.review.formProblem)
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
	clickReview(t, a, "reviewer-edit-5")
	clickReview(t, a, "reviewer-remove")
	if len(savedReviewers(t, a).Custom) != 0 {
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

// savedReviewers reads reviewers.json as another window would.
func savedReviewers(t *testing.T, a *App) codereview.Settings {
	t.Helper()
	var s codereview.Settings
	data, err := os.ReadFile(filepath.Join(filepath.Dir(a.settingsPath), "reviewers.json"))
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setReviewerField replaces the text of one field of the reviewer form.
func setReviewerField(t *testing.T, a *App, id, text string) {
	t.Helper()
	ctx := context.Background()
	err := a.Page().Form().Focus(ctx, id)
	if err == nil {
		err = a.Page().Edit().SelectAll(ctx)
	}
	if err == nil {
		err = a.Page().Edit().Type(ctx, text)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestReviewerBuiltInEditAndReset(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	a.settingsPath, a.sessionReady = filepath.Join(t.TempDir(), "settings.json"), true
	skill := filepath.Join(os.Getenv("HOME"), ".claude", "skills", "my-review")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("# Mine\n\n- check names\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lens := func(name string) codereview.Lens {
		t.Helper()
		lenses, err := a.reviewLenses(a.gitDir())
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lenses {
			if l.Name == name {
				return l
			}
		}
		t.Fatalf("no reviewer %s", name)
		return codereview.Lens{}
	}
	before := lens("Concurrency")

	clickReview(t, a, "act-reviews")
	clickReview(t, a, "reviewer-edit-0")
	if _, ok := a.Page().BoxByID("reviewer-name"); ok {
		t.Error("the name of a built-in reviewer can be changed")
	}
	if a.review.formFocus != before.Focus {
		t.Errorf("the form shows %q", a.review.formFocus)
	}
	// Saving without a change is not an edit.
	clickReview(t, a, "reviewer-save")
	if s := savedReviewers(t, a); len(s.Edited) != 0 {
		t.Errorf("unchanged text was saved: %+v", s)
	}

	writeReviewFile(t, a, "checks.md", "look at channels\n")
	clickReview(t, a, "reviewer-edit-0")
	setReviewerField(t, a, "reviewer-focus", "only real races")
	setReviewerField(t, a, "reviewer-file", "checks.md")
	clickReview(t, a, "reviews-new") // must not drop the text
	if !a.review.formOpen || a.review.ask != nil || a.review.formProblem == "" {
		t.Fatal("unsaved text was dropped")
	}
	clickReview(t, a, "reviewer-save")
	got := lens("Concurrency")
	if got.Category != before.Category || !strings.Contains(got.Skill, "only real races") || !strings.Contains(got.Skill, "look at channels") {
		t.Fatalf("edited reviewer = %+v (%s)", got, a.review.formProblem)
	}

	// An installed skill: its own text shows, an edit replaces it.
	clickReview(t, a, "reviewer-edit-5")
	if !strings.Contains(a.review.formFocus, "- check names") {
		t.Errorf("the form shows %q", a.review.formFocus)
	}
	setReviewerField(t, a, "reviewer-focus", "names only")
	clickReview(t, a, "reviewer-save")
	if got := lens("my-review"); got.Focus != "names only" || got.Skill != "" {
		t.Errorf("edited skill = %+v", got)
	}

	clickReview(t, a, "reviewer-edit-0")
	shot(t, a, "review-edit-builtin")
	clickReview(t, a, "reviewer-reset")
	if got := lens("Concurrency"); got != before {
		t.Errorf("after reset = %+v", got)
	}
	if s := savedReviewers(t, a); len(s.Edited) != 1 || s.Edited[0].Name != "my-review" {
		t.Errorf("reset saved %+v", s)
	}
}

func TestReviewersPersist(t *testing.T) {
	dir := t.TempDir()
	window := func() *App {
		a := newReviewApp(t, reviewProvider{})
		a.settingsPath, a.sessionReady = filepath.Join(dir, "settings.json"), true
		loaded, err := loadSettings(a.settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		a.applySettings(loaded)
		return a
	}
	// What an older version kept in settings.json is taken over.
	if err := saveSettings(filepath.Join(dir, "settings.json"), globalSettings{Review: &codereview.Settings{
		Disabled: []string{"Tests"}, Custom: []codereview.Custom{{Name: "Old", Focus: "x"}}}}); err != nil {
		t.Fatal(err)
	}
	first, second := window(), window()
	clickReview(t, first, "act-reviews")
	clickReview(t, second, "act-reviews")
	if _, err := os.Stat(filepath.Join(dir, "reviewers.json")); err == nil {
		t.Error("looking at the reviewers wrote the file")
	}
	clickReview(t, first, "reviewer-4") // Performance off
	// The second window still shows the old list. Its change, and a setting it
	// saves, keep what the first one did.
	clickReview(t, second, "reviewer-0") // Concurrency off
	second.theme = "light"
	second.persistSettings()
	first.theme = "nord"
	first.persistSettings()

	restarted := window()
	clickReview(t, restarted, "act-reviews")
	if got := strings.Join(restarted.review.reviewers.Disabled, ","); got != "Tests,Performance,Concurrency" {
		t.Errorf("off after a restart: %q", got)
	}
	if c := restarted.review.reviewers.Custom; len(c) != 1 || c[0].Name != "Old" {
		t.Errorf("own reviewers after a restart: %+v", c)
	}

	// A damaged file is reported and never written over.
	path := filepath.Join(dir, "reviewers.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := window()
	clickReview(t, broken, "act-reviews")
	if _, ok := broken.Page().BoxByID("reviewers-problem"); !ok {
		t.Error("the damaged file is not reported")
	}
	broken.clearToast()
	shot(t, broken, "review-damaged")
	clickReview(t, broken, "reviewer-0")
	if data, _ := os.ReadFile(path); string(data) != "{oops" {
		t.Errorf("the damaged file was written over: %s", data)
	}
	if !broken.toast.Show || broken.toast.Kind != "error" {
		t.Errorf("no error shown: %+v", broken.toast)
	}
}

func TestReviewerSaveErrorIsShown(t *testing.T) {
	a := newReviewApp(t, reviewProvider{})
	// The config folder cannot be made: a file has its name.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clickReview(t, a, "act-reviews")
	clickReview(t, a, "reviewer-edit-1")
	setReviewerField(t, a, "reviewer-focus", "errors")
	a.settingsPath, a.sessionReady = filepath.Join(blocker, "settings.json"), true
	clickReview(t, a, "reviewer-save")
	if !a.review.formOpen || a.review.formFocus != "errors" || a.review.formProblem == "" {
		t.Fatalf("open=%v text=%q problem=%q", a.review.formOpen, a.review.formFocus, a.review.formProblem)
	}
}

// The layout as the user sees it: their window size, zoom and theme.
func TestReviewLayoutScreens(t *testing.T) {
	ctx := context.Background()
	a := newReviewApp(t, reviewProvider{})
	a.settingsPath, a.sessionReady = filepath.Join(t.TempDir(), "settings.json"), true
	for _, name := range []string{"ponytail-review", "code-review"} {
		dir := filepath.Join(os.Getenv("HOME"), ".claude", "skills", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n\n"+strings.Repeat("- Check that the names say what the code does, and that no line is left without a reason to be there.\n", 40)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.Page().SetSize(1580, 1032)
	a.theme = "ember"
	if err := a.setZoom(ctx, 1.1); err != nil {
		t.Fatal(err)
	}
	// The history's scroll rail is a fixed box outside the sidebar.
	for range 30 {
		if out, err := exec.Command("git", "-C", a.ws.Root, "commit", "-q", "--allow-empty", "--only", "-m", "one more").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	a.refreshAfterSCMMutation(ctx)
	a.setMode(ctx, "changes")
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Page().BoxByID("history-scroll"); !ok {
		t.Fatal("the history has no scroll rail to hide")
	}
	clickReview(t, a, "act-reviews")
	if box, ok := a.Page().BoxByID("history-scroll"); ok {
		t.Errorf("the history's scroll rail shows through the layout: %+v", box)
	}
	shot(t, a, "layout-list")
	clickReview(t, a, "reviews-new")
	clickReview(t, a, "review-confirm")
	waitReview(t, a)
	a.review.report.Findings = nil
	for i, c := range []string{"concurrency", "concurrency", "error-handling", "tests", "tests", "edge-case", "quality", "quality", "quality"} {
		a.review.report.Findings = append(a.review.report.Findings, codereview.Finding{Path: "internal/app/review_layout.go", Line: 40 + i, Category: c,
			Severity: []string{"high", "medium", "low"}[i%3], Title: "A cancelled reviewer keeps its row in the running state", Reviewer: "Edge cases",
			Reasoning:  "When the run is cancelled before the first event, the row keeps its old state.\nThe user then sees a reviewer that reads forever, although nothing runs any more.",
			Suggestion: "Mark every row that has not finished as cancelled when the run ends with an error."})
	}
	a.clearToast()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	shot(t, a, "layout-summary")
	clickReview(t, a, "review-item-3")
	if !a.review.inspecting || a.review.index != 3 {
		t.Fatalf("a row opened finding %d", a.review.index)
	}
	shot(t, a, "layout-finding")
	clickReview(t, a, "reviewer-edit-5")
	shot(t, a, "layout-edit-skill")
	clickReview(t, a, "reviewer-add")
	shot(t, a, "layout-add")
	clickReview(t, a, "reviewer-cancel")
	clickReview(t, a, "review-summary")
	// A small window and a light theme.
	a.theme = "light"
	_ = a.page.SetTheme(a.activeThemeCSS())
	a.Page().SetSize(960, 700)
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	page, _ := a.Page().BoxByID("reviews-page")
	for _, id := range []string{"review-inspect", "review-fix", "review-close", "reviewer-edit-6"} {
		if box, ok := a.Page().BoxByID(id); !ok || box.X+box.W > page.X+page.W || box.Y+box.H > page.Y+page.H {
			t.Errorf("%s is outside a small window: %+v", id, box)
		}
	}
	shot(t, a, "layout-small-light")
}

func writeReviewFile(t *testing.T, a *App, name, text string) {
	t.Helper()
	if err := os.WriteFile(a.wsFull(name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
