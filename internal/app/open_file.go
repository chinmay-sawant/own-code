package app

import (
	"context"
	"strings"
)

// tabRowsFor returns one group's open tabs in strip order. Index tracks
// the full-list position for actions on a windowed strip.
func (a *App) tabRowsFor(group int) []tabRow {
	tabs := a.groupTabs(group)
	active := a.groupActive(group)
	rows := make([]tabRow, 0, len(tabs))

	for i, path := range tabs {
		doc := a.docs[path]
		lang := languageOf(path)
		if doc != nil {
			lang = doc.Lang
		}

		status := a.statuses[path]

		rows = append(rows, tabRow{
			Index:       i,
			Path:        path,
			Name:        baseName(path),
			Lang:        iconFor(path, lang).Key,
			Badge:       iconFor(path, lang).Badge,
			Status:      status,
			StatusClass: "st-" + strings.ToLower(status),
			Active:      i == active && a.mode == "explorer",
			Dirty:       a.isDirty(path),
			Preview:     a.isPreviewTab(group, path),
			Pinned:      a.isPinned(group, path),
		})
	}

	a.qualifyTabRows(rows)

	return a.decorateTabDragRows(group, rows)
}

// recentRows lists the welcome shortcuts that exist in this workspace.
func (a *App) recentRows() []recentRow {
	rows := make([]recentRow, 0, maxRecent)

	for _, path := range a.recent {
		if a.ws.ByPath[path] == nil {
			continue
		}

		lang := languageOf(path)
		rows = append(rows, recentRow{
			Path:  path,
			Name:  baseName(path),
			Dir:   a.displayPath(dirName(path)),
			Lang:  iconFor(path, lang).Key,
			Badge: iconFor(path, lang).Badge,
		})

		if len(rows) >= maxRecent {
			break
		}
	}

	return rows
}

// addRecent moves path to the front of the recent list.
func (a *App) addRecent(path string) {
	next := []string{path}

	for _, old := range a.recent {
		if old == path || a.ws.ByPath[old] == nil || len(next) >= maxRecent {
			continue
		}

		next = append(next, old)
	}

	a.recent = next
}

// previousFile returns the most recently used file other than the active
// one that still exists in the workspace.
func (a *App) previousFile() (string, bool) {
	current := ""
	if tabs, active := a.groupTabs(a.activeGroup()), a.groupActive(a.activeGroup()); active >= 0 && active < len(tabs) {
		current = tabs[active]
	}

	for _, path := range a.recent {
		if path != current && a.ws.ByPath[path] != nil {
			return path, true
		}
	}

	return "", false
}

// switchToPreviousFile opens the recent-file switcher.
func (a *App) switchToPreviousFile(ctx context.Context) error {
	return a.openRecentPalette(ctx)
}

// activeDoc returns the document behind the focused group's active tab.
func (a *App) activeDoc() *fileDoc {
	return a.groupDoc(a.activeGroup())
}

// openFile opens or focuses one file in the group that has focus.
func (a *App) openFile(path string) { a.openFileIn(a.activeGroup(), path) }

// openFileIn opens or focuses one file in a specific editor group.
func (a *App) openFileIn(group int, path string) { a.openFileAt(group, path, true) }

// openFileAt is the shared file opener. Recorded opens push the file onto the
// back/forward history; history jumps reuse the same layout without recording.
func (a *App) openFileAt(group int, path string, record bool) {
	a.review.full = false
	if a.ws == nil {
		a.showToast("error", "Not in workspace", path+" is not part of this workspace.")
		a.refresh()

		return
	}

	if a.mergeOpen && a.mergeDirty {
		grp, pth, rec := group, path, record
		if a.requestMergeLeave(func(ctx context.Context) error {
			a.openFileAt(grp, pth, rec)

			return nil
		}) {
			return
		}
	}

	// In a composite, a disk path or a path through a parent of a nested root
	// opens as the owning root's file, so one file never gets two buffers.
	path = a.canonicalPath(path)

	if a.ws.ByPath[path] == nil {
		a.ws.ensureFileLoaded(path)
	}

	if a.ws.ByPath[path] == nil {
		if _, err := a.ws.ensureFile(path); err != nil {
			a.showToast("error", "Not in workspace", path+" is not part of this workspace.")
			a.refresh()

			return
		}
	}

	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	a.finishEdit()
	a.firstChangePending = ""

	if _, ok := a.docs[path]; !ok {
		a.docs[path] = a.ws.openDoc(path)
	}

	group = a.normalizeGroup(group)
	var (
		tabs   *[]string
		active *int
	)
	switch {
	case group == 1:
		tabs = &a.tabs2
		active = &a.active2
	case group >= 2:
		gs := a.groupSlot(group)
		tabs = &gs.Tabs
		active = &gs.Active
	default:
		tabs = &a.tabs
		active = &a.active
	}

	oldPath := ""
	if *active >= 0 && *active < len(*tabs) {
		oldPath = (*tabs)[*active]
	}

	found := -1

	for i, open := range *tabs {
		if open == path {
			found = i

			break
		}
	}

	if found < 0 {
		// Tabs are unlimited: every new path appends. The strip windows
		// full-width tabs with scroll arrows, so overflow scrolls instead
		// of evicting.
		*tabs = append(*tabs, path)
		found = len(*tabs) - 1
	}

	// Explicit opens pin their tab; a preview hit becomes pinned.
	if group < 2 {
		a.ensurePinnedMaps()
		a.pinned[group][path] = true
		if a.previewTab[group] == path {
			a.previewTab[group] = ""
		}
	} else {
		gs := a.groupSlot(group)
		gs.ensureMaps()
		gs.Pinned[path] = true
		if gs.PreviewTab == path {
			gs.PreviewTab = ""
		}
		gs.Path = path
	}

	*active = found
	if group < 2 {
		a.syncLegacyGroup(group)
	}
	a.focusGroup = group
	a.mode = "explorer"
	if group < 2 {
		a.ensureTabVisible(group)
	}
	// Preview stays on across files; fillCode gates it to Markdown.
	a.inlineCard = inlineCard{}
	a.paletteOpen = false
	a.paletteQuery = ""
	a.paletteIndex = 0
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.addRecent(path)
	if record {
		a.pushNavHistory(path)
	}
	if a.split {
		// Per-tab memory: the previously active tab keeps its offset and
		// the opened file restores its own (or 0). The other pane is
		// untouched.
		a.saveRestoreGroupScroll(group, oldPath, path)
	} else {
		a.resetScroll()
	}
	a.refresh()
	a.jumpToFirstChange(path)
}

// selectTab focuses one tab in the first group.
func (a *App) selectTab(index int) { a.selectTabIn(0, index) }

// selectTabIn focuses one tab in a specific group.
func (a *App) selectTabIn(group, index int) { a.selectTabAt(group, index, true) }

// selectTabAt is the shared tab focuser. History jumps reuse the same layout
// without recording a new entry.
func (a *App) selectTabAt(group, index int, record bool) {
	group = a.normalizeGroup(group)

	tabs := a.groupTabsSlice(group)
	if index < 0 || index >= len(tabs) {
		return
	}

	oldPath := ""
	if active := a.groupActiveIndex(group); active >= 0 && active < len(tabs) {
		oldPath = tabs[active]
	}

	a.finishEdit()

	switch {
	case group == 1:
		a.active2 = index
		a.syncLegacyGroup(1)
	case group >= 2:
		gs := a.groupSlot(group)
		gs.Select(index)
	default:
		a.active = index
		a.syncLegacyGroup(0)
	}

	a.focusGroup = group
	a.mode = "explorer"
	if record {
		a.pushNavHistory(tabs[index])
	}
	// Preview stays on across tabs; fillCode gates it to Markdown.
	if a.split {
		a.saveRestoreGroupScroll(group, oldPath, tabs[index])
	} else {
		a.resetScroll()
	}
	if group < 2 {
		a.ensureTabVisible(group)
	}
	a.refresh()
}

// closeTab closes one tab in the first group.
func (a *App) closeTab(index int) { a.closeTabIn(0, index) }

// closeTabIn closes one tab in a specific group.
func (a *App) closeTabIn(group, index int) {
	group = a.normalizeGroup(group)

	tabs := a.groupTabsSlice(group)
	if index < 0 || index >= len(tabs) {
		return
	}

	closedPath := tabs[index]
	closedWasActive := index == a.groupActiveIndex(group)

	a.finishEdit()
	// Push the closed stack on every close (with a dirty snapshot when
	// needed) and drop the tab's preview/pin state.
	if group < 2 {
		a.pushClosed(group, index, closedPath)
		a.clearTabState(group, closedPath)
	} else {
		gs := a.groupSlot(group)
		gs.ensureMaps()
		delete(gs.Pinned, closedPath)
		if gs.PreviewTab == closedPath {
			gs.PreviewTab = ""
		}
		gs.Close(index)
	}

	if group < 2 {
		next := append([]string(nil), tabs[:index]...)
		next = append(next, tabs[index+1:]...)

		if group == 1 {
			a.tabs2 = next
			if index < a.active2 {
				a.active2--
			}

			if a.active2 >= len(a.tabs2) {
				a.active2 = len(a.tabs2) - 1
			}

			if a.active2 < 0 {
				a.active2 = 0
			}
			a.syncLegacyGroup(1)
		} else {
			a.tabs = next

			if index < a.active {
				a.active--
			}

			if a.active >= len(a.tabs) {
				a.active = len(a.tabs) - 1
			}

			if a.active < 0 {
				a.active = 0
			}
			a.syncLegacyGroup(0)
		}
	}

	if a.split {
		switch {
		case group >= 2:
			a.restoreActiveGroupScroll(group, closedPath, closedWasActive)
		case group == 1 && len(a.tabs2) == 0 && a.groupCount() == 2:
			// Auto-close on an emptied right pane: the left pane keeps
			// its tabs, focus, and offsets exactly as they are.
			a.split = false
			a.paneCount = 0
			a.focusGroup = 0
			a.resetGroupScroll(1)
		case group == 0 && len(a.tabs) == 0 && a.groupCount() == 2:
			if len(a.tabs2) > 0 {
				// Last tab of the left while split: collapse onto the
				// renumbered right instead of showing an empty left.
				a.adoptRightGroup()
			} else {
				a.split = false
				a.paneCount = 0
				a.focusGroup = 0
				a.resetScroll()
			}
		default:
			a.restoreActiveGroupScroll(group, closedPath, closedWasActive)
		}
	} else {
		// Preview stays on across tabs; fillCode gates it to Markdown.
		a.resetScroll()
	}

	// The dirty entry for a path with no remaining tab is dropped so the
	// map never leaks. Dialog arms save or discard before closing, so a
	// direct close only ever drops a clean entry here.
	if !a.pathOpenInTabs(closedPath) {
		a.setDirty(closedPath, false)
	}

	// Preview stays on across tabs; fillCode gates it to Markdown.
	a.ensureTabVisible(0)
	a.ensureTabVisible(1)
	a.refresh()
}
