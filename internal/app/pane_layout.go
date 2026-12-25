package app

// bodyHeight is the editor body below the tab strip and breadcrumbs.
func (a *App) bodyHeight() int {
	h := a.viewportH - a.zx(editorBodyTop) - a.zx(windowControlBottom)
	if a.termOpen || a.problemsOpen {
		h -= a.termPanelHeight()
	}

	if h < a.zx(rowH) {
		h = a.zx(rowH)
	}

	return h
}

// historyVisible reports whether the commit rail shares the editor.
func (a *App) historyVisible() bool {
	return a.mode == "changes" && !a.commits.Unavailable && a.historyLabel != ""
}

// historyHeight is the clamped top pane height.
func (a *App) historyHeight() int {
	if !a.historyVisible() {
		return 0
	}

	stack := a.drawerStackHeight()
	maxH := stack - a.zx(changesMinH)

	h := 0
	if !a.historyManual {
		rows := min(len(a.commits.Commits), historyAutoRows)
		if rows < 1 {
			rows = 1
		}

		h = a.zx(histHeadH) + a.zx(historyPad) + rows*a.zx(histRowH) + a.zx(historyAutoPad)
	} else {
		h = int(float64(stack) * a.historyRatio)
	}
	if h < a.zx(histMinH) {
		h = a.zx(histMinH)
	}

	if maxH < a.zx(histMinH) {
		return stack / halfDivisor
	}

	if h > maxH {
		h = maxH
	}

	return h
}

// historyPaneTop is the page y of the history rail's top edge.
func (a *App) historyPaneTop() int {
	return a.viewportH - a.zx(windowControlBottom) - a.zx(treeFootH) - a.historyHeight()
}

// historyVisibleRows is how many 42 px commit rows fit in the rail.
func (a *App) historyVisibleRows() int {
	h := a.historyHeight() - a.zx(histHeadH) - a.zx(historyPad)
	rows := h / a.zx(histRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// historyTrackHeight is the rail's pixel height below its header.
func (a *App) historyTrackHeight() int {
	h := a.historyHeight() - a.zx(histHeadH) - a.zx(historyPad)
	if h < 1 {
		h = 1
	}

	return h
}

// pageWidth is the current page width, with the default as a fallback.
func (a *App) pageWidth() int {
	w, _ := a.page.Size()
	if w < 1 {
		w = defaultWidth
	}

	return w
}

// diffBodyHeight is the editor body. History lives in the sidebar.
func (a *App) diffBodyHeight() int { return a.bodyHeight() }

// changesToolsShown reports whether the Source Control header carries the
// Commit and stage/discard row: a working tree that has changes.
func (a *App) changesToolsShown() bool {
	c := a.changes

	return a.diffSource == "working" && len(c.Staged)+len(c.Unstaged)+len(c.Files)+len(c.Conflicts) > 0
}

// changesHeadHeight is the unzoomed height above the changed-file list:
// .changes-head plus the multi-select bar when it shows.
func (a *App) changesHeadHeight() int {
	h := changesHeadH
	if a.changesToolsShown() {
		h = changesHeadToolsH
	}
	if a.diffSource == "working" && len(a.selected) > 1 && a.selectedCount() > 1 {
		h += changesSelectH
	}

	return h
}

// drawerStackHeight is the Source Control space between the side header and
// footer, after the changes header and divider.
func (a *App) drawerStackHeight() int {
	h := a.viewportH - a.zx(windowControlTop) - a.zx(windowControlBottom) - a.zx(treeHeadH) - a.zx(treeFootH) - a.zx(a.changesHeadHeight()) - a.zx(histSplitH)
	if h < 1 {
		h = 1
	}

	return h
}

// changeVisibleRows is how many 38 px change rows fit above History.
func (a *App) changeVisibleRows() int {
	stack := a.drawerStackHeight()
	body := stack - a.historyHeight()
	rows := (body - a.zx(changeListPad)) / a.zx(changeRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// changesTrackHeight is the pixel height of the changed-file rail.
func (a *App) changesTrackHeight() int {
	h := a.drawerStackHeight() - a.historyHeight() - a.zx(changeListPad)
	if h < 1 {
		h = 1
	}

	return h
}

// contentHeight is the page height for the current mode. The fixed window controls
// covers the rest, so a short file leaves the page at one viewport. In split
// mode the spacer follows the taller pane (group 0 wins ties): the right pane
// is virtual with its own rail, and a dual spacer is out of scope.
func (a *App) contentHeight() int {
	rows := 0

	switch a.mode {
	case "merge":
		rows = len(a.mergeRows)
	case "changes":
		rows = len(a.diffDisplayRows())
	default:
		rows = a.paneRowCount(0, a.groupDoc(0))

		if a.split {
			for g := 1; g < a.groupCount(); g++ {
				rows = max(rows, a.paneRowCount(g, a.groupDocAt(g)))
			}
		}
	}

	h := a.zx(editorBodyTop) + rows*a.zx(rowH) + a.zx(windowControlBottom)
	if a.termOpen || a.problemsOpen {
		h += a.termPanelHeight()
	}

	if h < a.viewportH {
		h = a.viewportH
	}

	return h
}

// editorWidth is the live editor column after the details drawer. The window
// already sizes the page to the strip beside the devtools dock.
func (a *App) editorWidth() int {
	w := defaultWidth
	if a.page != nil {
		w, _ = a.page.Size()
	}

	if a.details {
		w -= a.zx(detailsWidth)
	}

	w -= a.agentDockWidth()

	if w < a.windowControlLeftPx()+a.zx(paneMinWidth) {
		w = a.windowControlLeftPx() + a.zx(paneMinWidth)
	}

	return w - a.windowControlLeftPx()
}

// codeCols is the number of monospace cells that fit in the focused pane.
func (a *App) codeCols() int {
	return a.codeColsForGroup(a.activeGroup())
}
