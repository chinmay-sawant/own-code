package app

// The reviewers are saved in reviewers.json, beside settings.json. The file is
// written only when the user changes a reviewer. Every change reads the file
// again first and touches one reviewer by name, so saving an unrelated setting
// or changing reviewers in a second window does not undo it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

// reviewersPath is empty in an app without a config folder, as in tests that
// call New directly: those keep the reviewers in memory.
func (a *App) reviewersPath() string {
	if a.settingsPath == "" || !a.sessionReady && a.sessionPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.settingsPath), codereview.SettingsFile)
}

// reloadReviewers picks up what another window saved. When the file cannot be
// used it says so, and the reviewers last read stay in use.
func (a *App) reloadReviewers() {
	r := &a.review
	path := a.reviewersPath()
	if path == "" {
		return
	}
	s, err := codereview.ReadSettings(filepath.Dir(path))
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
		if s, err = codereview.ReadSettings(filepath.Dir(path)); err != nil {
			return err
		}
	}
	if err := change(&s); err != nil {
		return err
	}
	if path != "" {
		s.Version = codereview.SettingsVersion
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
