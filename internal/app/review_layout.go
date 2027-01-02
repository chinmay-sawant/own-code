package app

// The dedicated review layout: the review card at full size beside the saved
// reviews and the configurable reviewers.

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

const (
	reviewSideID      = "reviews-side"
	reviewSideInnerID = "reviews-side-inner"
	maxCustomReviewer = 10
)

// reviewSettings is which reviewers are off and which the user added.
type reviewSettings struct {
	Disabled []string            `json:"disabled,omitempty"`
	Custom   []codereview.Custom `json:"custom,omitempty"`
}

type reviewerRow struct {
	Index       int
	Name, Title string
	On, Custom  bool
}

func (a *App) reviewSettingsValue() reviewSettings {
	if a.settings.Review == nil {
		return reviewSettings{}
	}
	return *a.settings.Review
}

func (a *App) saveReviewSettings(s reviewSettings) {
	a.settings.Review = &s
	a.persistSettings()
	a.refresh()
}

// allReviewers is every reviewer, off ones included: built-in, installed
// skills, then the user's own.
func (a *App) allReviewers(dir string) []codereview.Lens {
	home, _ := os.UserHomeDir()
	lenses := codereview.Lenses(codereview.ReviewSkills(codereview.SkillDirs(dir, home)))
	return codereview.Configure(lenses, nil, a.reviewSettingsValue().Custom)
}

// reviewLenses is the reviewers a review runs, with their instructions files
// read now so that edits to them count.
func (a *App) reviewLenses(dir string) ([]codereview.Lens, error) {
	s := a.reviewSettingsValue()
	lenses := slices.DeleteFunc(a.allReviewers(dir), func(l codereview.Lens) bool { return slices.Contains(s.Disabled, l.Name) })
	home, _ := os.UserHomeDir()
	for _, c := range s.Custom {
		i := slices.IndexFunc(lenses, func(l codereview.Lens) bool { return l.Name == c.Name })
		if c.File == "" || i < 0 {
			continue
		}
		text, err := codereview.ReadInstructions(dir, home, c.File)
		if err != nil {
			return nil, fmt.Errorf("reviewer %s: %w", c.Name, err)
		}
		lenses[i] = c.Lens(text)
	}
	return lenses, nil
}

// toggleReviews is the activity bar button: it opens the review layout, and
// closes it when it is already showing.
func (a *App) toggleReviews(ctx context.Context) error {
	r := &a.review
	if r.full {
		r.full, r.open = false, false
		a.refresh()
		return nil
	}
	dir := a.gitDir()
	switch {
	case r.running && r.dir != dir:
		a.showToast("info", reviewTaskTitle, "A review of another repository is running.")
		a.refresh()
		return nil
	case !r.running && (r.dir != dir || !r.open):
		r.dir, r.problem = dir, ""
		a.showReviewList(ctx)
	}
	r.full, r.open, r.formOpen, r.sideScroll = true, true, false, 0
	a.refresh()
	// Keys must not keep going to the editor this hides.
	return a.page.Form().Focus(ctx, "")
}

// reviewFullView is the card plus the layout's side column.
func (a *App) reviewFullView() reviewView {
	r := &a.review
	v := reviewView{Show: true, Listing: true, Title: "Code reviews",
		Status: "Start one, or pick a previous review"}
	if r.dir == a.gitDir() {
		v = a.reviewCardView()
	}
	if v.Listing {
		v.Status = "Pick a previous review, or start one"
	}
	v.Full, v.SideTop, v.Height, v.Dragging = true, -r.sideScroll, 0, false
	v.Past = a.reviewHistoryRows()
	// The side column already lists them.
	v.History = nil
	off := a.reviewSettingsValue().Disabled
	lenses := a.allReviewers(a.gitDir())
	custom := len(lenses) - len(a.reviewSettingsValue().Custom)
	for i, lens := range lenses {
		v.Reviewers = append(v.Reviewers, reviewerRow{Index: i, Name: lens.Name, Title: lens.Focus,
			On: !slices.Contains(off, lens.Name), Custom: i >= custom})
	}
	v.FormOpen, v.FormProblem = r.formOpen, r.formProblem
	return v
}

func (a *App) toggleReviewer(index int) {
	lenses := a.allReviewers(a.gitDir())
	if index < 0 || index >= len(lenses) {
		return
	}
	s, name := a.reviewSettingsValue(), lenses[index].Name
	if i := slices.Index(s.Disabled, name); i >= 0 {
		s.Disabled = slices.Delete(slices.Clone(s.Disabled), i, i+1)
	} else {
		s.Disabled = append(slices.Clone(s.Disabled), name)
	}
	a.saveReviewSettings(s)
}

// customIndex maps a reviewer row to its place in the user's own list.
func (a *App) customIndex(row int) int {
	n := len(a.reviewSettingsValue().Custom)
	i := row - (len(a.allReviewers(a.gitDir())) - n)
	if i < 0 || i >= n {
		return -1
	}
	return i
}

// editReviewer opens the form for a reviewer row, or for a new one when row
// is negative.
func (a *App) editReviewer(ctx context.Context, row int) error {
	r := &a.review
	r.formOpen, r.formIndex, r.formName, r.formFocus, r.formProblem = true, -1, "", "", ""
	r.formFile = ""
	if row >= 0 {
		if r.formIndex = a.customIndex(row); r.formIndex < 0 {
			r.formOpen = false
			return nil
		}
		c := a.reviewSettingsValue().Custom[r.formIndex]
		r.formName, r.formFocus, r.formFile = c.Name, c.Focus, c.File
	}
	form := a.page.Form()
	form.SetFormValue("reviewer-name", r.formName)
	form.SetFormValue("reviewer-focus", r.formFocus)
	form.SetFormValue("reviewer-file", r.formFile)
	a.refresh()
	return form.Focus(ctx, "reviewer-name")
}

func (a *App) saveReviewer() {
	r := &a.review
	s := a.reviewSettingsValue()
	c := codereview.Custom{Name: strings.TrimSpace(r.formName), Focus: strings.TrimSpace(r.formFocus), File: strings.TrimSpace(r.formFile)}
	var fileErr error
	if c.File != "" {
		home, _ := os.UserHomeDir()
		_, fileErr = codereview.ReadInstructions(a.gitDir(), home, c.File)
	}
	old := ""
	if r.formIndex >= 0 && r.formIndex < len(s.Custom) {
		old = s.Custom[r.formIndex].Name
	}
	// Rows and results are matched by name, so names must differ.
	taken := slices.ContainsFunc(a.allReviewers(a.gitDir()), func(l codereview.Lens) bool {
		return l.Name != old && strings.EqualFold(l.Name, c.Name)
	})
	switch {
	case c.Name == "" || c.Focus == "" && c.File == "":
		r.formProblem = "Give it a name, and say what to look for or name a file."
	case fileErr != nil:
		r.formProblem = "Cannot use that file: " + fileErr.Error() + "."
	case strings.Contains(c.Name, ":"):
		r.formProblem = "A name cannot contain a colon."
	case taken:
		r.formProblem = "Another reviewer has that name."
	case old == "" && len(s.Custom) >= maxCustomReviewer:
		r.formProblem = fmt.Sprintf("At most %d reviewers of your own.", maxCustomReviewer)
	default:
		r.formOpen, r.formProblem = false, ""
		s.Custom = slices.Clone(s.Custom)
		if old == "" {
			s.Custom = append(s.Custom, c)
		} else {
			s.Custom[r.formIndex] = c
			if i := slices.Index(s.Disabled, old); i >= 0 {
				s.Disabled = slices.Clone(s.Disabled)
				s.Disabled[i] = c.Name
			}
		}
		a.saveReviewSettings(s)
		return
	}
	a.refresh()
}

func (a *App) removeReviewer(row int) {
	i := a.customIndex(row)
	if i < 0 {
		return
	}
	s := a.reviewSettingsValue()
	name := s.Custom[i].Name
	s.Custom = slices.Delete(slices.Clone(s.Custom), i, i+1)
	s.Disabled = slices.DeleteFunc(slices.Clone(s.Disabled), func(n string) bool { return n == name })
	a.review.formOpen = false
	a.saveReviewSettings(s)
}

// reviewSideWheelAt scrolls the side column; the engine cannot.
func (a *App) reviewSideWheelAt(x, y, dy float64) bool {
	if !a.review.full || dy == 0 {
		return false
	}
	vp, ok := a.page.BoxByID(reviewSideID)
	if !ok || x < vp.X || x > vp.X+vp.W || y < vp.Y || y > vp.Y+vp.H {
		return false
	}
	inner, ok := a.page.BoxByID(reviewSideInnerID)
	if !ok {
		return false
	}
	most := max(int(inner.H)-int(vp.H), 0)
	a.review.sideScroll = min(max(a.review.sideScroll-int(dy*float64(a.zx(openCodeTranscriptWheelStep))), 0), most)
	a.refresh()
	return true
}

// reviewCallsNote shows what each reviewer cost.
func reviewCallsNote(report codereview.Report) string {
	var parts []string
	for _, c := range report.Calls {
		parts = append(parts, fmt.Sprintf("%s %d", c.Name, c.Calls))
	}
	var note string
	if len(parts) > 0 {
		note = "Tool calls: " + strings.Join(parts, ", ") + "."
	}
	if len(report.Skipped) > 0 {
		note = strings.TrimSpace(note + " Skipped (no code changed): " + strings.Join(report.Skipped, ", ") + ".")
	}
	return note
}
