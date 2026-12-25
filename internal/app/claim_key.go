package app

// claimKey keeps the window from moving focus on a Tab the app uses, and from
// blurring a field on an Escape before onKeyDown has seen which one had focus.
func (a *App) claimKey(key string) bool {
	switch key {
	case "tab":
		// Ctrl+Tab is the recent-file switcher, not a focus move.
		if a.ctrl {
			return !a.settingsOpen && !a.confirmOpen && !a.commitDialogOpen
		}

		return a.terminalOwnsKeys() || a.editorOwnsTab()
	case "escape":
		// Blurred first, Escape would look like the editor's and end the edit.
		return a.editing && a.textFieldHasFocus()
	}

	return false
}

// editorOwnsTab reports whether Tab indents: a file is being edited, nothing
// lies over it and no control has focus.
func (a *App) editorOwnsTab() bool {
	if !a.editing || a.edit == nil || a.fieldOwnsKeys() {
		return false
	}

	if a.settingsOpen || a.menuOpen || a.fileMenu || a.browseOpen || a.branchOpen || a.notificationOpen {
		return false
	}

	switch a.page.Form().FocusID() {
	case "", "editor", "edit-surface":
		return true
	}

	return false
}
