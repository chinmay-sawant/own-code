package app

import (
	"context"
	"slices"
)

// fileMenuKeyDown moves the focus through the File drawer with the arrow keys,
// Home and End. Enter presses the focused row like any other button.
func (a *App) fileMenuKeyDown(ctx context.Context, key string) (bool, error) {
	if !a.fileMenu || a.browseOpen || a.confirmOpen || a.textFieldHasFocus() {
		return false, nil
	}
	switch key {
	case "arrowdown", "arrowup", "home", "end":
	default:
		return false, nil
	}

	ids := []string{"file-new-window", "project-toggle"}
	for _, row := range a.view.RecentRoots {
		ids = append(ids, "recent-"+row.Path)
	}
	i := slices.Index(ids, a.page.Form().FocusID())
	switch {
	case key == "home" || i < 0 && key == "arrowdown":
		i = 0
	case key == "end" || i < 0:
		i = len(ids) - 1
	case key == "arrowdown":
		i = (i + 1) % len(ids)
	default:
		i = (i + len(ids) - 1) % len(ids)
	}

	if err := a.page.Form().Focus(ctx, ids[i]); err != nil {
		return true, err
	}
	return true, a.page.Redraw(ctx)
}
