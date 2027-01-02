package app

// The dedicated review layout: the review card at full size beside the saved
// reviews and the configurable reviewers.

import (
	"context"
	"errors"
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

	// The instructions field fills the window but for this much, in base px.
	reviewerFormRestH = 470
	reviewerFormMinH  = 180
)

// reviewerRow is one reviewer in the side column. Index is its place there.
type reviewerRow struct {
	Index             int
	Name, Title, Meta string
	On, Editing       bool
}

// reviewerForm is the editor of one reviewer, in the main area.
type reviewerForm struct {
	Open              bool
	Title, Hint       string
	Own, New, Edited  bool
	Problem, FileNote string
	Height            int
}

// defaultReviewers is the built-in reviewers and the installed skills.
func defaultReviewers(dir string) []codereview.Lens {
	home, _ := os.UserHomeDir()
	return codereview.Lenses(codereview.ReviewSkills(codereview.SkillDirs(dir, home)))
}

// allReviewers is every reviewer, off ones included: built-in, installed
// skills, then the user's own.
func (a *App) allReviewers(dir string) []codereview.Reviewer {
	return a.review.reviewers.Reviewers(defaultReviewers(dir))
}

// reviewLenses is the reviewers a review runs, with their instructions files
// read now so that edits to them count.
func (a *App) reviewLenses(dir string) ([]codereview.Lens, error) {
	a.reloadReviewers()
	home, _ := os.UserHomeDir()
	var lenses []codereview.Lens
	for _, r := range a.allReviewers(dir) {
		if !r.On {
			continue
		}
		extra := ""
		if r.Custom.File != "" {
			var err error
			if extra, err = codereview.ReadInstructions(dir, home, r.Custom.File); err != nil {
				return nil, fmt.Errorf("reviewer %s: %w", r.Name, err)
			}
		}
		lenses = append(lenses, r.Configured(extra))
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
	// A form left with unsaved text is still there.
	r.full, r.open, r.formOpen, r.sideScroll = true, true, a.reviewerFormDirty(), 0
	a.reloadReviewers()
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
	for i, rv := range a.allReviewers(a.gitDir()) {
		row := reviewerRow{Index: i, Name: rv.Name, Title: rv.Name, Meta: reviewerKind(rv), On: rv.On,
			Editing: r.formOpen && r.formOld == rv.Name}
		if rv.On {
			v.ReviewersOn++
		}
		v.Reviewers = append(v.Reviewers, row)
	}
	v.ReviewersProblem = r.reviewersProblem
	v.Form = a.reviewerFormView()
	return v
}

func reviewerKind(r codereview.Reviewer) string {
	kind := "Built-in"
	switch {
	case r.Own:
		return "Added by you"
	case r.Skill != "":
		kind = "Installed skill"
	}
	if r.Edited {
		kind += " · edited"
	}
	return kind
}

func (a *App) reviewerFormView() reviewerForm {
	r := &a.review
	if !r.formOpen {
		return reviewerForm{}
	}
	f := reviewerForm{Open: true, Own: r.formOwn, New: r.formOld == "", Problem: r.formProblem,
		Title: "Edit " + r.formOld, FileNote: "Read each time a review runs, up to 32 KB. Added after the instructions above.",
		// What the other fields and the buttons leave.
		Height: max(a.viewportH-a.zx(reviewerFormRestH), a.zx(reviewerFormMinH))}
	switch {
	case f.New:
		f.Title, f.Hint = "Add a reviewer", "It runs beside the others and reports only what you describe here."
	case f.Own:
		f.Hint = "Added by you."
	default:
		f.Hint = "Its name and the kind of problem it reports stay the same. Leave the text empty to use the default."
		f.Edited = codereview.IndexCustom(r.reviewers.Edited, r.formOld) >= 0
	}
	if path := a.reviewersPath(); path != "" {
		f.FileNote += " Your reviewers are saved for every project in " + shortPath(path) + "."
	}
	return f
}

// shownReviewer is the reviewer drawn in a row of the side column.
func (a *App) shownReviewer(row int) (reviewerRow, bool) {
	rows := a.view.Review.Reviewers
	if row < 0 || row >= len(rows) {
		return reviewerRow{}, false
	}
	return rows[row], true
}

func (a *App) toggleReviewer(index int) {
	row, ok := a.shownReviewer(index)
	if !ok {
		return
	}
	a.reportReviewers(a.updateReviewers(func(s *codereview.Settings) error {
		s.Disabled = slices.DeleteFunc(s.Disabled, func(n string) bool { return n == row.Name })
		if row.On {
			s.Disabled = append(s.Disabled, row.Name)
		}
		return nil
	}))
}

// reportReviewers tells the user when a change could not be saved.
func (a *App) reportReviewers(err error) {
	if err != nil {
		a.showToast("error", "Reviewers not saved", err.Error())
	}
	a.refresh()
}

// editReviewer opens the form for a reviewer row, or for a new one when row
// is negative.
func (a *App) editReviewer(ctx context.Context, row int) error {
	r := &a.review
	if a.reviewerFormBlocks() {
		return nil
	}
	a.reloadReviewers()
	shown, ok := a.shownReviewer(row)
	r.formOld, r.formOwn, r.formName, r.formFocus, r.formFile = "", true, "", "", ""
	if row >= 0 {
		all := a.allReviewers(a.gitDir())
		i := slices.IndexFunc(all, func(rv codereview.Reviewer) bool { return ok && rv.Name == shown.Name })
		if i < 0 { // removed in another window
			a.refresh()
			return nil
		}
		rv := all[i]
		r.formOld, r.formOwn, r.formName, r.formFocus, r.formFile = rv.Name, rv.Own, rv.Name, rv.Instructions(), rv.Custom.File
	}
	r.formOpen, r.formProblem, r.scroll = true, "", 0
	r.formStart = [3]string{r.formName, r.formFocus, r.formFile}
	form := a.page.Form()
	form.SetFormValue("reviewer-name", r.formName)
	form.SetFormValue("reviewer-focus", r.formFocus)
	form.SetFormValue("reviewer-file", r.formFile)
	a.refresh()
	if r.formOwn {
		return form.Focus(ctx, "reviewer-name")
	}
	if err := form.Focus(ctx, "reviewer-focus"); err != nil {
		return err
	}
	// Show long instructions from their start.
	return a.page.Edit().KeyDown(ctx, "ctrl+home")
}

func (a *App) reviewerFormDirty() bool {
	r := &a.review
	return r.formOpen && r.formStart != [3]string{r.formName, r.formFocus, r.formFile}
}

// reviewerFormBlocks closes the form so the main area can show something else.
// With unsaved text it keeps the form, says so and reports true.
func (a *App) reviewerFormBlocks() bool {
	r := &a.review
	if !r.full {
		return false
	}
	if !a.reviewerFormDirty() {
		r.formOpen = false
		return false
	}
	r.formProblem = "Save or cancel this reviewer first."
	a.refresh()
	return true
}

func (a *App) closeReviewerForm() {
	a.review.formOpen, a.review.scroll = false, 0
	a.refresh()
}

func (a *App) saveReviewer() {
	r := &a.review
	if !r.formOpen {
		return
	}
	c := codereview.Custom{Name: strings.TrimSpace(r.formName), Focus: strings.TrimSpace(r.formFocus), File: strings.TrimSpace(r.formFile)}
	err := a.checkReviewerFile(c.File)
	if err == nil {
		err = a.updateReviewers(func(s *codereview.Settings) error {
			defaults := defaultReviewers(a.gitDir())
			if r.formOwn {
				return putOwnReviewer(s, defaults, r.formOld, c)
			}
			c.Name = r.formOld
			putEditedReviewer(s, defaults, c)
			return nil
		})
	}
	if err != nil {
		r.formProblem = upperFirst(err.Error()) + "."
		a.refresh()
		return
	}
	a.closeReviewerForm()
}

func (a *App) checkReviewerFile(file string) error {
	if file == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	if _, err := codereview.ReadInstructions(a.gitDir(), home, file); err != nil {
		return fmt.Errorf("that file cannot be used: %w", err)
	}
	return nil
}

// putEditedReviewer stores the user's instructions for a built-in or skill
// reviewer, or drops them when they say nothing new.
func putEditedReviewer(s *codereview.Settings, defaults []codereview.Lens, c codereview.Custom) {
	for _, lens := range defaults {
		if lens.Name == c.Name && lens.Default() == c.Focus {
			c.Focus = "" // so that a later version of the default counts
		}
	}
	s.Edited = slices.DeleteFunc(s.Edited, func(old codereview.Custom) bool { return old.Name == c.Name })
	if c.Focus != "" || c.File != "" {
		s.Edited = append(s.Edited, c)
	}
}

// putOwnReviewer adds the user's own reviewer, or replaces the one called old.
func putOwnReviewer(s *codereview.Settings, defaults []codereview.Lens, old string, c codereview.Custom) error {
	// Rows and results are matched by name, so names must differ.
	taken := slices.ContainsFunc(s.Reviewers(defaults), func(r codereview.Reviewer) bool {
		return r.Name != old && strings.EqualFold(r.Name, c.Name)
	})
	at := codereview.IndexCustom(s.Custom, old)
	switch {
	case c.Name == "" || c.Focus == "" && c.File == "":
		return errors.New("give it a name, and say what to look for or name a file")
	case strings.Contains(c.Name, ":"):
		return errors.New("a name cannot contain a colon")
	case taken:
		return errors.New("another reviewer has that name")
	case at < 0 && len(s.Custom) >= maxCustomReviewer:
		return fmt.Errorf("at most %d reviewers of your own", maxCustomReviewer)
	case at < 0:
		s.Custom = append(s.Custom, c)
	default:
		s.Custom[at] = c
	}
	if i := slices.Index(s.Disabled, old); i >= 0 {
		s.Disabled[i] = c.Name
	}
	return nil
}

// resetReviewer gives a built-in or skill reviewer its own text back. It stays
// on or off.
func (a *App) resetReviewer() {
	a.dropReviewer(func(s *codereview.Settings, same func(codereview.Custom) bool) {
		s.Edited = slices.DeleteFunc(s.Edited, same)
	})
}

// removeReviewer deletes the user's own reviewer that the form shows.
func (a *App) removeReviewer() {
	name := a.review.formOld
	a.dropReviewer(func(s *codereview.Settings, same func(codereview.Custom) bool) {
		s.Custom = slices.DeleteFunc(s.Custom, same)
		s.Disabled = slices.DeleteFunc(s.Disabled, func(n string) bool { return n == name })
	})
}

func (a *App) dropReviewer(drop func(s *codereview.Settings, same func(codereview.Custom) bool)) {
	r := &a.review
	if !r.formOpen || r.formOld == "" {
		return
	}
	err := a.updateReviewers(func(s *codereview.Settings) error {
		drop(s, func(c codereview.Custom) bool { return c.Name == r.formOld })
		return nil
	})
	if err == nil {
		r.formOpen, r.scroll = false, 0
	}
	a.reportReviewers(err)
}

func upperFirst(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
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
