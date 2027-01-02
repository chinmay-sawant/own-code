package codereview

// The reviewers the user saved. The app writes them; the app and the MCP
// server both read them.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// SettingsFile holds the reviewers, in the app's config folder.
	SettingsFile = "reviewers.json"
	// SettingsVersion is what this build writes.
	SettingsVersion = 1
)

// ConfigDir is the app's config folder.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ownframe", "code-view"), nil
}

// ReadSettings reads the reviewers saved in dir. Until the first change they
// come from settings.json, where older versions kept them.
func ReadSettings(dir string) (Settings, error) {
	var s Settings
	path := filepath.Join(dir, SettingsFile)
	data, err := os.ReadFile(path) //nolint:gosec // the app's own config folder
	if errors.Is(err, os.ErrNotExist) {
		var old struct {
			Review Settings `json:"review"`
		}
		data, err = os.ReadFile(filepath.Join(dir, "settings.json")) //nolint:gosec // same folder
		if err == nil && json.Unmarshal(data, &old) == nil {
			s = old.Review
		}
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("the saved reviewers could not be read: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("%s is damaged (%w). It was left as it is: fix or delete it, then reopen Code reviews", path, err)
	}
	if s.Version > SettingsVersion {
		return Settings{}, fmt.Errorf("%s was saved by a newer own-code and was left as it is", path)
	}
	return s, nil
}

// Enabled is the reviewers that are on, ready to run, with their instructions
// files read now so that edits to them count. A reviewer whose file cannot be
// read is left out and named in the error.
func (s Settings) Enabled(defaults []Lens, root, home string) ([]Lens, error) {
	var lenses []Lens
	var errs []error
	for _, r := range s.Reviewers(defaults) {
		if !r.On {
			continue
		}
		extra := ""
		if r.Custom.File != "" {
			var err error
			if extra, err = ReadInstructions(root, home, r.Custom.File); err != nil {
				errs = append(errs, fmt.Errorf("reviewer %s: %w", r.Name, err))
				continue
			}
		}
		lenses = append(lenses, r.Configured(extra))
	}
	return lenses, errors.Join(errs...)
}
