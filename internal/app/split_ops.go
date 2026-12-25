package app

import (
	"context"
	"strconv"
	"strings"
)

// splitDividerDrag tracks an in-progress split-divider drag.
type splitDividerDrag struct {
	active bool
	start  float64
	dx     float64
	dy     float64
}

// splitDividerW is the divider hit width in page pixels.
const splitDividerW = 6

// splitRatioStep is one keyboard nudge of the split divider.
const splitRatioStep = 0.02

// splitCloseMode selects whether closing one split side keeps its tabs.
type splitCloseMode int

const (
	// splitCloseMerge folds the closing side's tabs into the survivor.
	splitCloseMerge splitCloseMode = iota
	// splitCloseDrop discards the closing side's tabs, blocked by dirty tabs.
	splitCloseDrop
)

// SplitAxis returns the current split layout direction.
func (a *App) SplitAxis() splitAxis { return a.splitAxis }

// SetSplitAxis switches the split layout axis (horizontal, vertical, or grid).
func (a *App) SetSplitAxis(axis splitAxis) { a.setSplitAxis(axis) }

// setSplitAxis installs axis, adjusting paneCount for grid vs 2-pane splits
// and reclamping all group scroll offsets.
func (a *App) setSplitAxis(axis splitAxis) {
	a.splitAxis = axis
	switch axis {
	case splitAxisGrid:
		if a.paneCount < 3 {
			a.paneCount = 4
		}
		if a.splitRowRatio <= 0 {
			a.splitRowRatio = defaultSplitRatio
		}
	default:
		if a.paneCount > 2 {
			a.paneCount = 2
		}
	}

	if a.split {
		n := a.groupCount()
		a.ensureGroupSlots(n)
		if a.focusGroup >= n {
			a.focusGroup = 0
		}
		if path := a.leftActivePath(); path != "" {
			for g := 2; g < n; g++ {
				if len(a.groups[g].Tabs) == 0 {
					a.groups[g].Open(path, 0)
					a.groups[g].Pinned[path] = true
				}
			}
		}
		for g := 0; g < n; g++ {
			a.setGroupScrollY(g, a.clampGroupScroll(g, a.groupScrollY(g)))
		}
		a.refresh()
		a.persistSession()
	}
}

// toggleSplitAxis flips between horizontal (left/right) and vertical (top/bottom)
// splits. If no split is open yet, it opens a vertical split.
func (a *App) toggleSplitAxis() {
	if a.mode != "explorer" {
		a.showToast("info", "Split layout", "Switch to Explorer to change the split layout.")
		a.refresh()

		return
	}

	if !a.split {
		a.splitAxis = splitAxisVertical
		a.toggleSplit()
		return
	}

	if a.splitAxis == splitAxisVertical {
		a.setSplitAxis(splitAxisHorizontal)
	} else {
		a.setSplitAxis(splitAxisVertical)
	}
}

// cycleSplitAxis steps through horizontal -> vertical -> grid -> horizontal.
func (a *App) cycleSplitAxis() {
	switch a.splitAxis {
	case splitAxisHorizontal:
		a.setSplitAxis(splitAxisVertical)
	case splitAxisVertical:
		a.setSplitAxis(splitAxisGrid)
	default:
		a.setSplitAxis(splitAxisHorizontal)
	}
}

// setPaneCount configures an N-pane split layout (n >= 2 switches into split
// mode; n > 2 selects splitAxisGrid unless already grid).
func (a *App) setPaneCount(n int) {
	if n <= 1 {
		if a.split {
			a.toggleSplit()
		}
		return
	}
	a.paneCount = n
	if n > 2 && a.splitAxis != splitAxisGrid {
		a.splitAxis = splitAxisGrid
	}
	if !a.split {
		a.split = true
		a.splitRatio = a.clampSplitRatio(defaultSplitRatio, a.splitAxisTotal())
	}
	if a.splitRowRatio <= 0 {
		a.splitRowRatio = defaultSplitRatio
	}
	a.ensureGroupSlots(n)
	if path := a.leftActivePath(); path != "" {
		for g := 1; g < n; g++ {
			if g == 1 {
				if len(a.tabs2) == 0 {
					a.tabs2 = []string{path}
					a.active2 = 0
					a.syncLegacyGroup(1)
				}
			} else if len(a.groups[g].Tabs) == 0 {
				a.groups[g].Open(path, 0)
				a.groups[g].Pinned[path] = true
			}
		}
	}
	a.refresh()
	a.persistSession()
}

// cycleFocusGroup advances keyboard focus to the next active editor group.
func (a *App) cycleFocusGroup() {
	if !a.split {
		return
	}
	n := a.groupCount()
	if n <= 1 {
		a.setFocusGroup(0)
		return
	}
	a.setFocusGroup((a.activeGroupIndex() + 1) % n)
}

// toggleSplit opens or closes the second editor group. Opening the split
// mirrors the focused file into the right pane so the new pane is never empty.
func (a *App) toggleSplit() {
	if a.mode != "explorer" {
		a.showToast("info", "Split editor", "Switch to Explorer to open a second code pane.")
		a.refresh()

		return
	}

	if a.split {
		a.finishEdit()
		closing := append([]string(nil), a.tabs2...)
		proceed := func(_ context.Context) error {
			a.split = false
			a.paneCount = 0
			a.focusGroup = 0
			if len(a.groups) > 2 {
				a.groups = a.groups[:2]
			}
			a.resetScroll()
			a.refresh()

			return nil
		}
		if a.gateBulkClose(1, closing, proceed) {
			return
		}
		_ = proceed(context.Background())

		return
	}

	a.split = true
	a.focusGroup = 1
	// Every fresh split opens even: a stale persisted ratio (e.g. the old
	// 0.2 floor) never carries into the new second pane.
	a.splitRatio = a.clampSplitRatio(defaultSplitRatio, a.splitAxisTotal())
	if a.splitRowRatio <= 0 {
		a.splitRowRatio = defaultSplitRatio
	}
	// The new right pane starts where the left one is: seed both groups
	// from the shared single-pane offset.
	a.scrollXGrp[0] = a.scrollX
	a.scrollXGrp[1] = a.scrollX

	if len(a.tabs2) == 0 {
		if path := a.leftActivePath(); path != "" {
			a.tabs2 = []string{path}
			a.active2 = 0

			if _, ok := a.docs[path]; !ok {
				a.docs[path] = a.ws.openDoc(path)
			}
		}
	}

	n := a.groupCount()
	a.ensureGroupSlots(n)
	a.syncLegacyGroup(0)
	a.syncLegacyGroup(1)
	if path := a.leftActivePath(); path != "" {
		for g := 2; g < n; g++ {
			if len(a.groups[g].Tabs) == 0 {
				a.groups[g].Open(path, 0)
				a.groups[g].Pinned[path] = true
			}
		}
	}

	a.resetScroll()
	a.refresh()
	a.persistSession()
}

// cycleSplitRatio steps the divider through its presets: even, narrow
// left, narrow right, then back to even. It backs the divider
// double-click and the End key so both minimize/maximize without the mouse.
func (a *App) cycleSplitRatio() {
	switch {
	case splitRatioNear(a.splitRatio, defaultSplitRatio):
		a.setSplitRatio(sessionSplitMin)
	case splitRatioNear(a.splitRatio, sessionSplitMin):
		a.setSplitRatio(sessionSplitMax)
	default:
		a.setSplitRatio(defaultSplitRatio)
	}
}

// splitRatioNear reports whether two ratios match within a hair, so exact
// preset stops still cycle even after float round-trips.
func splitRatioNear(a, b float64) bool {
	const eps = 1e-9
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < eps
}

// swapSplitGroups exchanges the left and right editor groups. Everything that
// belongs to a group travels with it: tabs and the active tab, the tab strip
// window, scroll offsets (vertical, horizontal, wheel remainder, and the
// per-tab memory), pins, and the preview slot. Focus follows the content, and
// the divider ratio flips so each side keeps the width it had. The edit buffer
// lives in the left pane, so editing folds first, exactly as a focus change
// does; unsaved text stays in its document and nothing is written.
const actionSwapEditors = "swap-editors"

func (a *App) swapSplitGroups() {
	if !a.split || a.mode != "explorer" {
		a.showToast("info", "Swap editors", "Open a split first with Ctrl+\\.")
		a.refresh()

		return
	}

	if len(a.tabs) == 0 || len(a.tabs2) == 0 {
		a.showToast("info", "Swap editors", "Both panes need an open file to swap.")
		a.refresh()

		return
	}

	a.finishEdit()
	a.preview = false
	a.resetFind()

	a.tabs, a.tabs2 = a.tabs2, a.tabs
	a.active, a.active2 = a.active2, a.active
	a.tabStart[0], a.tabStart[1] = a.tabStart[1], a.tabStart[0]
	a.scrollGroup[0], a.scrollGroup[1] = a.scrollGroup[1], a.scrollGroup[0]
	a.scrollXGrp[0], a.scrollXGrp[1] = a.scrollXGrp[1], a.scrollXGrp[0]
	a.splitWheelAccum[0], a.splitWheelAccum[1] = a.splitWheelAccum[1], a.splitWheelAccum[0]
	a.tabScroll[0], a.tabScroll[1] = a.tabScroll[1], a.tabScroll[0]
	a.ensurePinnedMaps()
	a.pinned[0], a.pinned[1] = a.pinned[1], a.pinned[0]
	a.previewTab[0], a.previewTab[1] = a.previewTab[1], a.previewTab[0]
	a.syncLegacyGroup(0)
	a.syncLegacyGroup(1)

	if a.focusGroup == 0 || a.focusGroup == 1 {
		a.focusGroup = 1 - a.focusGroup
	}
	a.splitRatio = a.clampSplitRatio(1-a.splitRatio, a.splitAxisTotal())

	// The page scroll mirrors group 0, which now holds the other content.
	a.scrollY = a.scrollGroup[0]
	a.scrollTarget = a.scrollY
	a.scrollPending = true
	a.page.ScrollTo(0, a.scrollY)

	a.ensureTabVisible(0)
	a.ensureTabVisible(1)
	a.refresh()
	a.persistSession()
}

// leftActivePath returns the first group's active path.
func (a *App) leftActivePath() string {
	if a.active < 0 || a.active >= len(a.tabs) {
		return ""
	}

	return a.tabs[a.active]
}

// normalizeGroup coerces a group for opens when the split is closed or out of bounds.
func (a *App) normalizeGroup(group int) int {
	if a.split && group >= 0 && group < a.groupCount() {
		return group
	}

	return 0
}

// setFocusGroup moves keyboard and open-file routing to one pane.
func (a *App) setFocusGroup(group int) {
	if !a.split {
		a.focusGroup = 0

		return
	}

	if group < 0 || group >= a.groupCount() {
		return
	}

	if group != a.focusGroup {
		a.finishEdit()
		a.focusGroup = group
		a.preview = false
		// A file's find bar moves with the focus; syncFind reindexes it.
		if a.findDiff {
			a.resetFind()
		}
	}

	if group < 2 {
		a.ensureTabVisible(group)
	}
	a.refresh()
}

// focusGroupForClick maps a clicked box id to the pane it belongs to.
// Secondary-pane ids end in -2, -3, ... or belong to secondary tab strips;
// primary-pane ids are the un-suffixed editor boxes. Anything else (tree,
// drawers, overlays) keeps the current focus: ok is false.
func focusGroupForClick(id string) (int, bool) {
	switch id {
	case "editor-window-2", "code-body-2", "crumbs-2", "crumb-path-2",
		"tabstrip-2", "markdown-preview-2":
		return 1, true
	case "editor-window", "code-body", "crumbs", "crumb-path",
		"tabstrip", "edit-surface", "markdown-preview":
		return 0, true
	}

	if idx := strings.LastIndexByte(id, '-'); idx > 0 && idx+1 < len(id) {
		if n, err := strconv.Atoi(id[idx+1:]); err == nil && n >= 2 {
			prefix := id[:idx]
			if prefix == "editor-window" || prefix == "code-body" || prefix == "crumbs" ||
				prefix == "crumb-path" || prefix == "tabstrip" || prefix == "markdown-preview" ||
				strings.HasSuffix(prefix, "-2") || len(id) > 2 && id[len(id)-2:] == "-2" {
				return n - 1, true
			}
		}
	}

	if len(id) > 2 && id[len(id)-2:] == "-2" {
		return 1, true
	}

	if strings.HasPrefix(id, "tab") {
		rest := strings.TrimPrefix(id, "tab")
		rest = strings.TrimPrefix(rest, "-")
		if dash := strings.IndexByte(rest, '-'); dash > 0 {
			if n, err := strconv.Atoi(rest[:dash]); err == nil && n >= 2 {
				return n - 1, true
			}
		}
	}

	if len(id) >= 4 && id[:4] == "tab-" {
		return 0, true
	}

	if len(id) >= 10 && id[:10] == "edit-line-" {
		return 0, true
	}

	return 0, false
}

// splitAxisTotal returns the container span in page px along the active split axis.
func (a *App) splitAxisTotal() int {
	if a.splitAxis == splitAxisVertical {
		return a.splitDividerHPx()
	}

	return a.editorWidth()
}

// splitDividerGeometry centers the divider hit box on the 1 px gutter
// between the panes. The width is scaled for the layout zoom so the hit
// target stays 6 px at every zoom, matching the drawer-resize handle.
func (a *App) splitDividerGeometry() (int, int) {
	if a.splitAxis == splitAxisVertical {
		return a.windowControlLeftPx(), a.editorWidth()
	}

	left, width := a.paneGeometry()
	mid := left + width

	w := a.zx(splitDividerW)
	divLeft := mid - w/2
	if divLeft < left {
		divLeft = left
	}

	return divLeft, w
}

// splitDividerTopPx pins the divider to the editor top for horizontal splits,
// or to the vertical split boundary for top/bottom splits.
func (a *App) splitDividerTopPx() int {
	if a.splitAxis == splitAxisVertical {
		_, divs := a.computePaneLayout(a.editorWidth(), a.splitDividerHPx())
		if len(divs) > 0 {
			return a.zx(windowControlTop) + divs[0].Y
		}
	}

	return a.zx(windowControlTop)
}

// splitDividerHPx stretches the divider the full editor height, like the
// sidebar and details panels, so the hit box never collapses to content
// height (the engine does not resolve top+bottom into a height).
func (a *App) splitDividerHPx() int {
	h := a.viewportH - a.zx(windowControlTop) - a.zx(windowControlBottom)
	if h < 1 {
		h = 1
	}

	return h
}

// clampSplitRatio keeps a pane fraction inside the session limits and the
// minimum pane span on both sides.
func (a *App) clampSplitRatio(ratio float64, total int) float64 {
	minSpan := a.zx(paneMinWidth)
	if a.splitAxis == splitAxisVertical {
		minSpan = a.zx(paneMinHeight)
	}
	if total > 2*minSpan {
		if min := float64(minSpan) / float64(total); ratio < min {
			ratio = min
		}
		if max := float64(total-minSpan) / float64(total); ratio > max {
			ratio = max
		}
	}

	return clampSessionRatio(ratio, sessionSplitMin, sessionSplitMax)
}

// setSplitRatio applies one divider ratio. Pixel scroll offsets are already
// in row units, so the top visual row survives the wrap recompute; offsets
// only reclamp when the narrower pane shortens the scroll range. It reports
// whether the ratio moved, so drag ticks can skip refreshes when clamped.
func (a *App) setSplitRatio(ratio float64) bool {
	total := a.splitAxisTotal()
	ratio = a.clampSplitRatio(ratio, total)
	if ratio == a.splitRatio {
		return false
	}

	a.splitRatio = ratio

	n := a.groupCount()
	for group := 0; group < n; group++ {
		clamped := a.clampGroupScroll(group, a.groupScrollY(group))
		a.setGroupScrollY(group, clamped)
		if group == 0 {
			a.scrollY = clamped
		}
	}

	a.ensureTabVisible(0)
	a.ensureTabVisible(1)
	a.refresh()
	a.persistSession()

	return true
}

// adoptRightGroup collapses the split by renumbering the right group to
// group 0: tabs, active index, scroll offsets, tab strip window, pin and
// preview-tab state, and per-tab scroll memory all move over, so the
// survivor reads exactly as it did on the right. Single-pane invariants
// hold afterwards.
func (a *App) adoptRightGroup() {
	if active := a.groupActive(1); active >= 0 && active < len(a.tabs2) {
		if a.tabScroll[1] == nil {
			a.tabScroll[1] = map[string]int{}
		}

		a.tabScroll[1][a.tabs2[active]] = a.scrollGroup[1]
	}

	a.tabs = append([]string(nil), a.tabs2...)
	a.active = a.groupActive(1)
	if a.active < 0 || a.active >= len(a.tabs) {
		a.active = 0
	}

	a.scrollGroup[0] = a.scrollGroup[1]
	a.scrollXGrp[0] = a.scrollXGrp[1]
	a.tabStart[0] = a.tabStart[1]

	if a.tabScroll[0] == nil {
		a.tabScroll[0] = map[string]int{}
	}

	for path, offset := range a.tabScroll[1] {
		a.tabScroll[0][path] = offset
	}

	a.ensurePinnedMaps()
	a.pinned[0] = map[string]bool{}
	for path := range a.pinned[1] {
		a.pinned[0][path] = true
	}

	a.previewTab[0] = a.previewTab[1]

	a.tabs2 = nil
	a.active2 = 0
	a.tabStart[1] = 0
	a.scrollGroup[1] = 0
	a.scrollXGrp[1] = 0
	a.splitWheelAccum[1] = 0
	a.tabScroll[1] = map[string]int{}
	a.pinned[1] = map[string]bool{}
	a.previewTab[1] = ""
	a.split = false
	a.paneCount = 0
	a.focusGroup = 0
	if len(a.groups) > 2 {
		a.groups = a.groups[:2]
	}
	a.syncLegacyGroup(0)
	a.syncLegacyGroup(1)
}

// closeSplitSide closes one split side. Merge mode folds the closing side's
// tabs into the survivor (deduped, unlimited); drop
// mode discards them but aborts with a toast when a closing tab is dirty.
// Closing side 0 renumbers the survivor to group 0 so single-pane
// invariants hold, and focus lands on the survivor.
func (a *App) closeSplitSide(side int, mode splitCloseMode) {
	if !a.split || (side != 0 && side != 1) {
		return
	}

	a.finishEdit()

	closing := a.groupTabs(side)
	if mode == splitCloseDrop {
		for _, path := range closing {
			if a.dirty[path] {
				a.showToast("error", "Unsaved changes", "Save or revert "+baseName(path)+" before dropping this pane.")
				a.refresh()

				return
			}
		}
	}

	survivor := 1 - side
	kept := append([]string(nil), a.groupTabs(survivor)...)
	if mode == splitCloseMerge {
		seen := map[string]bool{}
		for _, path := range kept {
			seen[path] = true
		}

		for _, path := range closing {
			if !seen[path] {
				seen[path] = true
				kept = append(kept, path)
			}
		}
	}

	survivorActivePath := ""
	if active := a.groupActive(survivor); active >= 0 && active < len(a.groupTabs(survivor)) {
		survivorActivePath = a.groupTabs(survivor)[active]
	}

	survivorActive := 0
	for i, path := range kept {
		if path == survivorActivePath {
			survivorActive = i

			break
		}
	}

	if side == 0 {
		// Merge into the right pane first, then renumber the survivor to
		// group 0 so single-pane invariants hold.
		a.tabs2 = kept
		a.active2 = survivorActive
		a.tabStart[1] = 0
		a.ensureTabVisible(1)
		a.adoptRightGroup()
	} else {
		a.tabs = kept
		if survivorActive >= len(a.tabs) {
			survivorActive = len(a.tabs) - 1
		}

		if survivorActive < 0 {
			survivorActive = 0
		}

		a.active = survivorActive
		a.tabs2 = nil
		a.active2 = 0
		a.tabStart[1] = 0
		a.scrollGroup[1] = 0
		a.scrollXGrp[1] = 0
		a.splitWheelAccum[1] = 0
		a.tabScroll[1] = map[string]int{}
		a.previewTab[1] = ""
		a.split = false
		a.paneCount = 0
		a.focusGroup = 0
		if len(a.groups) > 2 {
			a.groups = a.groups[:2]
		}
		a.syncLegacyGroup(0)
		a.syncLegacyGroup(1)
	}

	if len(a.tabs) == 0 {
		a.openInitial()
	}

	a.ensureTabVisible(0)
	a.refresh()
}
