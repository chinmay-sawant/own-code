package app

// onScroll is the windowing callback. It slices the code or diff rows around
// the viewport and reports whether the frame needs a layout. In split mode
// the page offset carries no pane state — each group scrolls through its own
// offset and rail — so only viewport resizes rebuild; the offsets stay inert.
func (a *App) onScroll(offsetY, viewH int) bool {
	if viewH <= 0 {
		viewH = a.viewportH
	}

	if a.scrollPending {
		switch offsetY {
		case a.scrollTarget:
			a.scrollPending = false
		case a.lastScroll:
			return false
		default:
			a.scrollPending = false
		}
	}

	a.popupScrolled(offsetY)
	a.lastScroll = offsetY

	cols := 0
	if a.wrapNow() {
		cols = a.codeCols()
	}

	// The toolbars, side columns and status bar are fitted to the width, which
	// can change without moving the wrap column.
	width := a.pageWidth()
	same := viewH == a.viewportH && width == a.viewportW && cols == a.viewportCols

	if a.split {
		if same {
			return false
		}
	} else if same && offsetY == a.scrollY {
		return false
	}

	if !a.split {
		if width == a.viewportW && a.sameRowScroll(offsetY, viewH, cols) {
			a.scrollY = offsetY
			a.scrollGroup[0] = offsetY
			return false
		}
		a.scrollY = offsetY
		a.scrollGroup[0] = offsetY
	}
	resized := !same
	a.viewportW = width
	a.viewportH = viewH
	a.viewportCols = cols
	a.repositionInlineCard()

	prev := a.view
	a.view = a.buildView()

	// A pure scroll step in the plain file view or diff view patches the
	// visible rows in place; the page keeps its layout and no redraw is needed.
	// A resize, a split, or a tree that has not rendered the last view all redraw.
	if !resized && !a.split && (a.patchCodeScroll(&prev, &a.view) || a.patchDiffScroll(&prev, &a.view)) {
		return false
	}

	a.publishPreviewImages()
	a.publishView()

	return true
}

// sameRowScroll reports that moving the page offset to offsetY leaves the
// rendered row window unchanged, so the frame needs no rebuild or layout. The
// row window is offset/rowH, so a pixel move inside one row (trackpad, touch,
// scrollbar drag) shows the same rows. A mouse wheel notch is 48px, more than
// two rows, so it never takes this path. The editor thumb may lag by up to one
// row of travel until the next row change.
//
// It declines for merge mode, an open inline card (its position follows the
// pixel offset), and either offset at or beyond the page scroll limit, where
// windowSliceReserve pins the window to the tail.
func (a *App) sameRowScroll(offsetY, viewH, cols int) bool {
	if a.mode != "changes" && a.mode != "explorer" {
		return false
	}

	if a.inlineCard.Show || viewH != a.viewportH || cols != a.viewportCols {
		return false
	}

	if limit := a.pageScrollLimit(); limit > 0 && (offsetY >= limit || a.scrollY >= limit) {
		return false
	}

	row := a.zx(rowH)
	if row <= 0 {
		return false
	}

	return offsetY/row == a.scrollY/row
}

// revealChangeIndex scrolls the changed-file list so one row is visible.
func (a *App) revealChangeIndex(index int) {
	total, _ := a.changeListShape()
	visible := a.changeVisibleRows()
	start, end := a.changesScroll.Rows(total, visible)

	switch {
	case index < start:
		a.changesScroll.SetOffset(index, total, visible)
	case index >= end:
		a.changesScroll.SetOffset(index-visible+1, total, visible)
	}
}

// revealChangePath reveals one changed file by path.
func (a *App) revealChangePath(path string) {
	for i, file := range a.sidebarChangeFiles() {
		if file.Path == path {
			a.revealChangeIndex(i)

			return
		}
	}
}

// scrollChanges moves the changed-file list by rows.
func (a *App) scrollChanges(rows int) {
	total, _ := a.changeListShape()
	a.changesScroll.ScrollBy(rows, total, a.changeVisibleRows())
	a.refresh()
}

// windowSlice returns the row range the fixed body shows and the track offset.
func (a *App) windowSlice(total int) (int, int, int) {
	return a.windowSliceForGroup(0, total)
}

// clampScroll keeps the target inside the page.
func (a *App) clampScroll(y int) int {
	maxY := a.contentHeight() - a.viewportH
	if maxY < 0 {
		maxY = 0
	}

	if y < 0 {
		return 0
	}

	if y > maxY {
		return maxY
	}

	return y
}

// topSourceLine is the source line at the top of the code view.
func (a *App) topSourceLine() int {
	if doc := a.activeDoc(); doc != nil {
		return a.lineOfRow(doc, a.activeGroup(), a.scrollY/a.zx(rowH))
	}

	return a.scrollY / a.zx(rowH)
}

// setScrollY updates the group-0 scroll offset and page scroll position
// without publishing a full view refresh. Callers that update other state
// (such as jumpToFirstChange) use it to avoid double refreshes.
func (a *App) setScrollY(y int) {
	target := a.clampScroll(y)
	a.scrollY = target
	a.setGroupScrollY(0, target)
	a.scrollTarget = target
	a.scrollPending = true
	a.page.ScrollTo(0, target)
	a.repositionInlineCard()
}

// scrollTo moves the page and rebuilds the visible slice, keeping an open
// inline card on its line. It is the group-0 / single-pane path: split panes
// scroll through scrollGroupTo, which mirrors group 0 here.
func (a *App) scrollTo(y int) {
	a.setScrollY(y)
	a.refresh()
}

// resetScroll returns to the top when a new file or mode opens. It zeroes
// both groups and both horizontal offsets. Split-path tab switches must use
// resetGroupScroll plus per-tab save/restore instead, so the other pane and
// the tab's own position survive.
func (a *App) resetScroll() {
	// A diff's find bar survives moving around the diffs; syncFind reindexes.
	if !a.findDiff || a.mode != "changes" {
		a.resetFind()
	}
	a.changeNav = changeNavigation{}
	needScrollReset := a.scrollY != 0 || a.lastScroll != 0
	a.scrollY = 0
	a.scrollGroup[0] = 0
	a.scrollGroup[1] = 0
	a.splitWheelAccum = [2]float64{}
	a.scrollTarget = 0
	a.scrollPending = needScrollReset
	a.scrollX = 0
	a.scrollXGrp = [2]int{}
	for group := 0; group < 2; group++ {
		if a.tabScroll[group] == nil {
			a.tabScroll[group] = map[string]int{}
		}
	}
	for i := range a.groups {
		a.groups[i].ScrollY = 0
		a.groups[i].ScrollX = 0
		a.groups[i].WheelAccum = 0
		a.groups[i].ensureMaps()
	}
	if needScrollReset {
		a.page.ScrollTo(0, 0)
	}
	a.repositionInlineCard()
}
