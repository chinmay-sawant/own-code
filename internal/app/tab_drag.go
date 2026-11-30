package app

import (
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

type tabDragState struct {
	SourceGroup int
	SourceIndex int
	Path        string
	StartX      float64
	StartY      float64
	X           float64
	Y           float64
	Started     bool
	Moved       bool
	TargetGroup int
	TargetIndex int
}

func tabAction(action string) (group, index int, ok bool) {
	switch {
	case strings.HasPrefix(action, "tab2:"):
		index, ok = actionIndex(action, "tab2:")
		return 1, index, ok
	case strings.HasPrefix(action, "tab:"):
		index, ok = actionIndex(action, "tab:")
		return 0, index, ok
	default:
		return 0, 0, false
	}
}

func (a *App) startTabDrag(box ownframe.Box) bool {
	if a.mode != "explorer" || a.confirmOpen || a.settingsOpen || a.paletteOpen || a.menuOpen {
		return false
	}
	group, index, ok := tabAction(box.Action)
	if !ok || (group == 1 && !a.split) {
		return false
	}
	tabs := a.groupTabs(group)
	if index >= len(tabs) {
		return false
	}
	a.tabDrag = &tabDragState{
		SourceGroup: group,
		SourceIndex: index,
		Path:        tabs[index],
		TargetGroup: -1,
	}
	return true
}

func (a *App) captureTabDragPress(box ownframe.Box, x, y float64) bool {
	if a.tabDrag == nil {
		return false
	}
	group, index, ok := tabAction(box.Action)
	if !ok || group != a.tabDrag.SourceGroup || index != a.tabDrag.SourceIndex {
		return false
	}
	sx, sy := a.page.Scroll().ScrollOffset()
	a.tabDrag.StartX = x + float64(sx)
	a.tabDrag.StartY = y + float64(sy)
	a.tabDrag.X = a.tabDrag.StartX
	a.tabDrag.Y = a.tabDrag.StartY
	a.tabDrag.Started = true
	return true
}

func (a *App) moveTabDrag(dx, dy float64) {
	drag := a.tabDrag
	if drag == nil || !drag.Started {
		return
	}
	drag.X += dx
	drag.Y += dy
	if !drag.Moved && (absFloat(drag.X-drag.StartX) > 4 || absFloat(drag.Y-drag.StartY) > 4) {
		drag.Moved = true
	}
	drag.TargetGroup = -1
	if !drag.Moved {
		return
	}
	x, y := drag.X, drag.Y
	boxes := a.page.Boxes()
	for group, id := range []string{"tabstrip", "tabstrip-2"} {
		if group == 1 && !a.split {
			continue
		}
		strip, ok := findBoxID(boxes, id)
		if !ok || x < strip.X || x > strip.X+strip.W || y < strip.Y || y > strip.Y+strip.H {
			continue
		}
		drag.TargetGroup = group
		drag.TargetIndex = len(a.groupTabs(group))
		for _, box := range boxes {
			boxGroup, index, isTab := tabAction(box.Action)
			if !isTab || boxGroup != group || x < box.X || x > box.X+box.W || y < box.Y || y > box.Y+box.H {
				continue
			}
			drag.TargetIndex = index
			if x >= box.X+box.W/2 {
				drag.TargetIndex++
			}
			break
		}
		return
	}
}

func (a *App) finishTabDrag() (int, int, bool) {
	drag := a.tabDrag
	a.tabDrag = nil
	if drag == nil || !drag.Moved || drag.TargetGroup < 0 {
		return 0, 0, false
	}
	group, index, ok := a.moveTabToDrop(drag)
	return group, index, ok
}

func (a *App) moveTabToDrop(drag *tabDragState) (int, int, bool) {
	if drag == nil || drag.SourceGroup < 0 || drag.SourceGroup > 1 || drag.TargetGroup < 0 || drag.TargetGroup > 1 {
		return 0, 0, false
	}
	if drag.TargetGroup == 1 && !a.split {
		return 0, 0, false
	}
	source := append([]string(nil), a.groupTabs(drag.SourceGroup)...)
	if drag.SourceIndex < 0 || drag.SourceIndex >= len(source) || source[drag.SourceIndex] != drag.Path {
		return 0, 0, false
	}
	target := append([]string(nil), a.groupTabs(drag.TargetGroup)...)
	if drag.SourceGroup == drag.TargetGroup {
		insert := drag.TargetIndex
		if insert < 0 {
			insert = 0
		}
		if insert > len(source) {
			insert = len(source)
		}
		from := drag.SourceIndex
		without := append(source[:from], source[from+1:]...)
		if insert > from {
			insert--
		}
		if insert < 0 {
			insert = 0
		}
		if insert > len(without) {
			insert = len(without)
		}
		if insert == from {
			return 0, 0, false
		}
		reordered := make([]string, 0, len(source))
		reordered = append(reordered, without[:insert]...)
		reordered = append(reordered, drag.Path)
		reordered = append(reordered, without[insert:]...)
		a.setGroupTabs(drag.SourceGroup, reordered, activeTabIndex(reordered, a.groupTabsActivePath(drag.SourceGroup)))
		return drag.SourceGroup, insert, true
	}

	for i, path := range target {
		if path == drag.Path {
			return drag.TargetGroup, i, true
		}
	}
	oldSourceActive := a.groupTabsActivePath(drag.SourceGroup)
	oldSourceIndex := a.groupActive(drag.SourceGroup)
	oldTargetActive := a.groupTabsActivePath(drag.TargetGroup)
	wasSourceActive := oldSourceActive == drag.Path
	insert := drag.TargetIndex
	if insert < 0 {
		insert = 0
	}
	if insert > len(target) {
		insert = len(target)
	}
	source = append(source[:drag.SourceIndex], source[drag.SourceIndex+1:]...)
	target = append(target, "")
	copy(target[insert+1:], target[insert:])
	target[insert] = drag.Path

	nextSourceActive := -1
	if len(source) > 0 {
		if oldSourceActive != drag.Path {
			nextSourceActive = activeTabIndex(source, oldSourceActive)
		}
		if nextSourceActive < 0 {
			nextSourceActive = min(oldSourceIndex, len(source)-1)
		}
	}
	nextTargetActive := activeTabIndex(target, oldTargetActive)
	if nextTargetActive < 0 && len(target) > 0 {
		nextTargetActive = 0
	}
	a.setGroupTabs(drag.SourceGroup, source, nextSourceActive)
	a.setGroupTabs(drag.TargetGroup, target, nextTargetActive)

	a.ensurePinnedMaps()
	if a.pinned[drag.SourceGroup][drag.Path] {
		a.pinned[drag.TargetGroup][drag.Path] = true
	} else {
		delete(a.pinned[drag.TargetGroup], drag.Path)
	}
	delete(a.pinned[drag.SourceGroup], drag.Path)
	if a.previewTab[drag.SourceGroup] == drag.Path {
		a.previewTab[drag.TargetGroup] = drag.Path
		a.previewTab[drag.SourceGroup] = ""
	}

	if a.tabScroll[drag.TargetGroup] == nil {
		a.tabScroll[drag.TargetGroup] = map[string]int{}
	}
	if a.tabScroll[drag.TargetGroup][drag.Path] == 0 {
		if saved, ok := a.tabScroll[drag.SourceGroup][drag.Path]; ok {
			a.tabScroll[drag.TargetGroup][drag.Path] = saved
		} else if wasSourceActive {
			a.tabScroll[drag.TargetGroup][drag.Path] = a.scrollGroup[drag.SourceGroup]
		}
	}
	if wasSourceActive {
		a.restoreActiveGroupScroll(drag.SourceGroup, drag.Path, true)
	}
	a.ensureTabVisible(drag.SourceGroup)
	a.ensureTabVisible(drag.TargetGroup)
	return drag.TargetGroup, insert, true
}

func (a *App) groupTabsActivePath(group int) string {
	tabs := a.groupTabs(group)
	active := a.groupActive(group)
	if active < 0 || active >= len(tabs) {
		return ""
	}
	return tabs[active]
}

func activeTabIndex(tabs []string, path string) int {
	if path == "" {
		return -1
	}
	for i, candidate := range tabs {
		if candidate == path {
			return i
		}
	}
	return -1
}

func (a *App) setGroupTabs(group int, tabs []string, active int) {
	if group == 1 {
		a.tabs2 = tabs
		a.active2 = active
		return
	}
	a.tabs = tabs
	a.active = active
}

func (a *App) decorateTabDragRows(group int, rows []tabRow) []tabRow {
	drag := a.tabDrag
	if drag == nil {
		return rows
	}
	for i := range rows {
		row := &rows[i]
		row.Dragging = drag.SourceGroup == group && row.Path == drag.Path
		if drag.TargetGroup != group {
			continue
		}
		row.DropBefore = drag.TargetIndex == row.Index && row.Path != drag.Path
		row.DropAfter = drag.TargetIndex == row.Index+1 && row.Path != drag.Path
	}
	return rows
}

func (a *App) tabDropAppend(group int) bool {
	return a.tabDrag != nil && a.tabDrag.TargetGroup == group && len(a.groupTabs(group)) == 0
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
