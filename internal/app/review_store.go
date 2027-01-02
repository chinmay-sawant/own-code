package app

// The reviewers are saved in reviewers.json, beside settings.json. The file is
// written only when the user changes a reviewer. Every change reads the file
// again first and touches one reviewer by name, so saving an unrelated setting
// or changing reviewers in a second window does not undo it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

const (
	reviewersFileName = "reviewers.json"
	reviewersVersion  = 1
)

// reviewersPath is empty in an app without a config folder, as in tests that
// call New directly: those keep the reviewers in memory.
func (a *App) reviewersPath() string {
	if a.settingsPath == "" || !a.sessionReady && a.sessionPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.settingsPath), reviewersFileName)
}

// readReviewers reads the saved reviewers. Until the first change they come
// from settings.json, where older versions kept them.
func (a *App) readReviewers(path string) (codereview.Settings, error) {
	var s codereview.Settings
	data, err := os.ReadFile(path) //nolint:gosec // beside the settings file
	if errors.Is(err, os.ErrNotExist) {
		if old, err := loadSettings(a.settingsPath); err == nil && old.Review != nil {
			s = *old.Review
		}
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("the saved reviewers could not be read: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return codereview.Settings{}, fmt.Errorf("%s is damaged (%w). It was left as it is: fix or delete it, then reopen Code reviews", path, err)
	}
	if s.Version > reviewersVersion {
		return codereview.Settings{}, fmt.Errorf("%s was saved by a newer own-code and was left as it is", path)
	}
	return s, nil
}

// reloadReviewers picks up what another window saved. When the file cannot be
// used it says so, and the reviewers last read stay in use.
func (a *App) reloadReviewers() {
	r := &a.review
	path := a.reviewersPath()
	if path == "" {
		return
	}
	s, err := a.readReviewers(path)
	if err != nil {
		r.reviewersProblem = "Your reviewers were not loaded: " + err.Error() + "."
		if !r.full { // the layout shows it beside the reviewers
			a.showToast("error", "Reviewers not loaded", err.Error())
		}
		return
	}
	r.reviewers, r.reviewersProblem = s, ""
}

// updateReviewers applies one change to the saved reviewers. Nothing changes,
// on screen or on disk, when it returns an error.
func (a *App) updateReviewers(change func(*codereview.Settings) error) error {
	s := a.review.reviewers
	path := a.reviewersPath()
	if path != "" {
		if !a.sessionReady {
			return errors.New("this window does not save settings, because its session file could not be used")
		}
		var err error
		if s, err = a.readReviewers(path); err != nil {
			return err
		}
	}
	if err := change(&s); err != nil {
		return err
	}
	if path != "" {
		s.Version = reviewersVersion
		data, err := json.MarshalIndent(s, "", "  ")
		if err == nil {
			err = writeConfigFile(path, append(data, '\n'))
		}
		if err != nil {
			return fmt.Errorf("the change was not saved: %w", err)
		}
	}
	a.review.reviewers, a.review.reviewersProblem = s, ""
	return nil
}
