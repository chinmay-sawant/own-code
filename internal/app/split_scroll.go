package app

import (
	"context"
	"fmt"
)

// split_scroll.go implements independent vertical scrolling for N split editor groups.
// Each editor group maintains its own vertical scroll offset, wheel accumulator,
// per-tab scroll memory, and clamping bounds.

// The file navigator is a fixed pill (bottom 34px, height 34px) over the
// editor. The status bar already ends the body; the pill sits 10px above it.
const (
	fileNavH   = 34
	fileNavGap = 12
)

// fileNavCoversEditor reports that the changed-file pill is drawn over the editor.
func (a *App) fileNavCoversEditor() bool {
	return a.fileNav != nil && a.fileNav.Len() > 0
}

// editorPillReserve is the bottom of the code body the pill covers, plus a
// small gap so the last row is not flush with the pill.
func (a *App) editorPillReserve() int {
	if !a.fileNavCoversEditor() {
		return 0
	}

	return a.zx(fileNavH) + a.zx(fileNavGap)
}

// editorClearHeight is the body height in which a text row is fully visible.
func (a *App) editorClearHeight() int {
	h := a.diffBodyHeight() - a.editorPillReserve()
	if h < a.zx(rowH) {
		h = a.zx(rowH)
	}

	return h
}

// groupBodyHeight returns the visible code-body height for one editor group.
// Single-pane and horizontal splits share the full editor bodyHeight; vertical
// and grid splits size each pane from its computed paneRect.
func (a *App) groupBodyHeight(group int) int {
	if !a.split || a.splitAxis == splitAxisHorizontal || a.mode != "explorer" {
		return a.bodyHeight()
	}

	for _, r := range a.paneRects() {
		if r.Group == group {
			h := r.H - a.zx(tabStripH) - a.zx(crumbH)
			if a.termOpen || a.problemsOpen {
				h -= a.termPanelHeight()
			}
			if h < a.zx(rowH) {
				h = a.zx(rowH)
			}
			return h
		}
	}

	return a.bodyHeight()
}

// groupClearHeight returns the unobstructed code-body height for one group.
func (a *App) groupClearHeight(group int) int {
	h := a.groupBodyHeight(group) - a.editorPillReserve()
	if h < a.zx(rowH) {
		h = a.zx(rowH)
	}

	return h
}

// editorTailRows is blank scroll space under the real rows. The page scroll
// stops at the status bar; this pad lets the last row move into the clear area.
func (a *App) editorTailRows() int {
	full := a.diffBodyHeight()
	clear := (a.editorClearHeight() / a.zx(rowH)) * a.zx(rowH)
	gap := full - clear
	if gap <= 0 {
		return 0
	}

	return (gap + a.zx(rowH) - 1) / a.zx(rowH)
}

// windowSliceForGroup returns the row range the fixed body shows and the track offset for group.
func (a *App) windowSliceForGroup(group, total int) (int, int, int) {
	return a.windowSliceForGroupReserve(group, total, 0)
}

// windowSliceForGroupReserve is windowSliceForGroup with headroom for pinned
// UI (sticky headers), sizing the visible window to groupClearHeight(group)
// and reading groupScrollY(group) for any split group 0..N-1.
func (a *App) windowSliceForGroupReserve(group, total, reserve int) (int, int, int) {
	capacity := a.groupClearHeight(group)/a.zx(rowH) - reserve
	if capacity < 1 {
		capacity = 1
	}

	offset := a.scrollY
	if a.split && group >= 0 && group < a.groupCount() {
		offset = a.groupScrollY(group)
	}

	if offset < 0 {
		offset = 0
	}

	first := offset / a.zx(rowH)
	tail := 0
	if total > capacity {
		tail = total - capacity
	}

	if first > tail {
		first = tail
	}

	// Diff rows do not go through paneRowCount, so their spacer stops at the
	// status bar. At that limit, show the tail in the clear area.
	if limit := a.pageScrollLimit(); limit > 0 && offset >= limit && first < tail {
		first = tail
	}

	end := first + capacity
	if end > total {
		end = total
	}

	return first, end, 0
}

// pageScrollLimit is the furthest the page spacer can scroll.
func (a *App) pageScrollLimit() int {
	limit := a.contentHeight() - a.viewportH
	if limit < 0 {
		return 0
	}

	return limit
}

// maxGroupScroll returns the maximum vertical scroll offset in pixels for group.
func (a *App) maxGroupScroll(group int) int {
	doc := a.groupDocAt(group)
	rows := a.paneRowCount(group, doc)
	maxY := rows*a.zx(rowH) - a.groupBodyHeight(group)
	if maxY < 0 {
		return 0
	}

	return maxY
}

// clampGroupScroll clamps y to the valid vertical scroll range [0, maxGroupScroll] for group.
func (a *App) clampGroupScroll(group, y int) int {
	if y < 0 {
		return 0
	}

	maxY := a.maxGroupScroll(group)
	if y > maxY {
		return maxY
	}

	return y
}

// resetGroupScroll zeroes one group's vertical offset, wheel accumulator,
// and horizontal offset without touching other panes. Group 0 also mirrors
// to the shared page scroll.
func (a *App) resetGroupScroll(group int) {
	if group < 0 || group >= max(2, a.groupCount()) {
		group = 0
	}

	a.ensureGroupSlots(group + 1)
	a.groups[group].ensureMaps()
	a.groups[group].ScrollY = 0
	a.groups[group].WheelAccum = 0
	a.groups[group].ScrollX = 0

	if group < 2 {
		if a.tabScroll[group] == nil {
			a.tabScroll[group] = map[string]int{}
		}
		a.scrollGroup[group] = 0
		a.splitWheelAccum[group] = 0
		a.scrollXGrp[group] = 0
	}

	if group == 0 {
		a.scrollY = 0
		a.scrollTarget = 0
		a.scrollPending = true
		a.scrollX = 0
		if a.page != nil {
			a.page.ScrollTo(0, 0)
		}
	}

	a.repositionInlineCard()
}

// saveRestoreGroupScroll saves the live offset under oldPath (the previously
// active tab) and restores newPath's remembered offset, or 0 for a first
// visit. Other groups' offsets are untouched.
func (a *App) saveRestoreGroupScroll(group int, oldPath, newPath string) {
	group = a.normalizeGroup(group)
	tabMap := a.groupTabScrollMap(group)
	liveY := a.groupScrollY(group)

	if oldPath != "" && tabMap != nil {
		tabMap[oldPath] = liveY
	}

	restored := 0
	if tabMap != nil {
		if saved, ok := tabMap[newPath]; ok {
			restored = saved
		}
	}

	clamped := a.clampGroupScroll(group, restored)
	a.setGroupScrollY(group, clamped)
	if group < 2 {
		a.splitWheelAccum[group] = 0
	}
	if gs := a.group(group); gs != nil {
		gs.WheelAccum = 0
	}

	if group == 0 {
		a.scrollY = clamped
		a.scrollTarget = a.scrollY
		a.scrollPending = true
		if a.page != nil {
			a.page.ScrollTo(0, a.scrollY)
		}
	}

	a.repositionInlineCard()
}

// restoreActiveGroupScroll restores the group's live active tab remembered
// offset, or 0. Tab closes use it after removing the tab.
func (a *App) restoreActiveGroupScroll(group int, closedPath string, closedWasActive bool) {
	group = a.normalizeGroup(group)
	tabMap := a.groupTabScrollMap(group)

	if closedWasActive && closedPath != "" && tabMap != nil {
		tabMap[closedPath] = a.groupScrollY(group)
	}

	if !closedWasActive {
		return
	}

	tabs := a.groupTabsSlice(group)
	active := a.groupActiveIndex(group)

	newPath := ""
	if active >= 0 && active < len(tabs) {
		newPath = tabs[active]
	}

	restored := 0
	if tabMap != nil && newPath != "" {
		if saved, ok := tabMap[newPath]; ok {
			restored = saved
		}
	}

	clamped := a.clampGroupScroll(group, restored)
	a.setGroupScrollY(group, clamped)
	if group < 2 {
		a.splitWheelAccum[group] = 0
	}
	if gs := a.group(group); gs != nil {
		gs.WheelAccum = 0
	}

	if group == 0 {
		a.scrollY = clamped
		a.scrollTarget = a.scrollY
		a.scrollPending = true
		if a.page != nil {
			a.page.ScrollTo(0, a.scrollY)
		}
	}

	a.repositionInlineCard()
}

// scrollGroupBy shifts group's vertical scroll offset by delta pixels, clamped to bounds.
func (a *App) scrollGroupBy(group, delta int) {
	if group < 0 || group >= a.groupCount() {
		return
	}

	current := a.groupScrollY(group)
	if !a.split && group == 0 {
		current = a.scrollY
	}

	a.scrollGroupTo(group, current+delta)
}

// scrollGroupTo sets group's vertical scroll offset to target pixels, clamped to bounds.
func (a *App) scrollGroupTo(group, target int) {
	if group < 0 || group >= a.groupCount() {
		return
	}

	target = a.clampGroupScroll(group, target)
	a.setGroupScrollY(group, target)

	if !a.split && group == 0 {
		a.scrollY = target
		a.scrollTarget = target
		a.scrollPending = true
		if a.page != nil {
			a.page.ScrollTo(0, target)
		}
	} else if a.split && group == 0 {
		a.scrollY = target
	}

	a.refresh()
}

// scrollFocusedGroupPatched moves the focused editor group by delta pixels,
// patching the plain file or diff view in place when eligible and falling back
// to a full refresh and Redraw otherwise.
func (a *App) scrollFocusedGroupPatched(ctx context.Context, delta int) error {
	if a.mode == "changes" || !a.split {
		return a.scrollToPatched(ctx, a.scrollY+delta)
	}

	a.scrollGroupBy(a.activeGroupIndex(), delta)
	return a.page.Redraw(ctx)
}

// scrollFocusedGroupToPatched sets the scroll offset of the focused editor
// group, patching in place when eligible.
func (a *App) scrollFocusedGroupToPatched(ctx context.Context, target int) error {
	if a.mode == "changes" || !a.split {
		return a.scrollToPatched(ctx, target)
	}

	a.scrollGroupTo(a.activeGroupIndex(), target)
	return a.page.Redraw(ctx)
}

// scrollFocusedGroupToEndPatched scrolls the focused editor group to the
// bottom, patching in place when eligible.
func (a *App) scrollFocusedGroupToEndPatched(ctx context.Context) error {
	if a.mode == "changes" || !a.split {
		return a.scrollToPatched(ctx, a.contentHeight())
	}

	group := a.activeGroupIndex()
	a.scrollGroupTo(group, a.maxGroupScroll(group))
	return a.page.Redraw(ctx)
}

// scrollEditorGroupByWheel applies a vertical mouse wheel delta to one editor
// group. dy is the wheel sign: negative moves the text downward.
func (a *App) scrollEditorGroupByWheel(group int, dy float64) {
	if group < 0 || group >= a.groupCount() {
		return
	}

	var accum float64
	if group < 2 {
		a.splitWheelAccum[group] += -dy * float64(scrollStep)
		accum = a.splitWheelAccum[group]
	} else if gs := a.group(group); gs != nil {
		gs.WheelAccum += -dy * float64(scrollStep)
		accum = gs.WheelAccum
	}

	step := int(accum)
	if group < 2 {
		a.splitWheelAccum[group] -= float64(step)
		if gs := a.group(group); gs != nil {
			gs.WheelAccum = a.splitWheelAccum[group]
		}
	} else if gs := a.group(group); gs != nil {
		gs.WheelAccum -= float64(step)
	}

	if step != 0 {
		a.scrollGroupBy(group, step)
	}
}

// isOverPane reports whether (x, y) in viewport coordinates lies over editor pane group.
func (a *App) isOverPane(group int, x, y float64) bool {
	if group < 0 || group >= a.groupCount() {
		return false
	}

	if !a.split || (a.splitAxis == splitAxisHorizontal && a.groupCount() == 2) {
		id := "editor-window"
		if group >= 1 {
			id = fmt.Sprintf("editor-window-%d", group+1)
		}

		if a.page != nil {
			if box, ok := findBoxID(a.page.Boxes(), id); ok {
				return x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H
			}
		}
	}

	if !a.split {
		if group != 0 {
			return false
		}
		left, width := a.paneGeometry()
		top := float64(a.zx(windowControlTop))
		bottom := float64(a.viewportH - a.zx(windowControlBottom))

		return x >= float64(left) && x <= float64(left+width) && y >= top && y <= bottom
	}

	if a.splitAxis == splitAxisHorizontal && a.groupCount() == 2 {
		var left, width int
		if group == 1 {
			left, width = a.secondGeometry()
		} else {
			left, width = a.paneGeometry()
		}
		top := float64(a.zx(windowControlTop))
		bottom := float64(a.viewportH - a.zx(windowControlBottom))

		return x >= float64(left) && x <= float64(left+width) && y >= top && y <= bottom
	}

	for _, r := range a.paneRects() {
		if r.Group == group {
			return x >= float64(r.X) && x <= float64(r.X+r.W) && y >= float64(r.Y) && y <= float64(r.Y+r.H)
		}
	}

	return false
}
