package app

import (
	"math"
	"strings"
)

// paneMinHeight is the minimum height in 1x pixels for a vertically split or
// grid editor pane.
const paneMinHeight = 140

// splitAxis selects how multiple editor groups are arranged inside the editor area.
type splitAxis uint8

const (
	// splitAxisHorizontal places editor groups side by side (left / right).
	splitAxisHorizontal splitAxis = iota
	// splitAxisVertical stacks editor groups vertically (top / bottom).
	splitAxisVertical
	// splitAxisGrid arranges 3+ editor groups in a 2x2 or N-pane grid.
	splitAxisGrid
)

// String returns the canonical name of a split axis.
func (a splitAxis) String() string {
	switch a {
	case splitAxisVertical:
		return "vertical"
	case splitAxisGrid:
		return "grid"
	default:
		return "horizontal"
	}
}

// parseSplitAxis parses a split axis name, defaulting to splitAxisHorizontal.
func parseSplitAxis(raw string) splitAxis {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "vertical", "v":
		return splitAxisVertical
	case "grid", "g":
		return splitAxisGrid
	default:
		return splitAxisHorizontal
	}
}

// paneRect describes the rectangle of one editor pane in pixels.
type paneRect struct {
	Group int
	X     int
	Y     int
	W     int
	H     int
}

// paneDivider describes one 1 px gutter / hit-target divider between panes.
type paneDivider struct {
	Axis     splitAxis
	Vertical bool
	X        int
	Y        int
	W        int
	H        int
	Ratio    float64
	First    int
	Second   int
}

// paneLayoutNode is a recursive N-pane layout tree node. A leaf node has no
// children and owns Group >= 0; an internal node splits along Axis at Ratio.
type paneLayoutNode struct {
	Group    int
	Axis     splitAxis
	Ratio    float64
	Children []*paneLayoutNode
}

// groupLayout describes the active split topology and computes pane rectangles
// and dividers for any editor area dimensions.
type groupLayout struct {
	Axis       splitAxis
	Count      int
	SplitRatio float64
	RowRatio   float64
	MinPaneW   int
	MinPaneH   int
	DividerPx  int
	Root       *paneLayoutNode
}

// editorGroup is the tab set one editor pane holds. Tabs is the open order,
// Active indexes it, and Path mirrors the active tab so a template reads one
// field. The zero value is an empty group.
type editorGroup struct {
	Tabs   []string
	Active int
	Path   string
}

// Open shows path and focuses it, appending when it is not open yet. A path
// already in the group is only focused. Tabs are unlimited: the max argument
// is accepted for compatibility but never evicts.
func (g *editorGroup) Open(path string, max int) (int, string) {
	if path == "" {
		return -1, ""
	}

	if index := g.index(path); index >= 0 {
		g.Active = index
		g.Path = path

		return index, ""
	}

	g.Tabs = append(g.Tabs, path)
	g.Active = len(g.Tabs) - 1
	g.Path = path

	return g.Active, ""
}

// Select focuses one tab. An out-of-range index leaves the group unchanged.
func (g *editorGroup) Select(index int) bool {
	if index < 0 || index >= len(g.Tabs) {
		return false
	}

	g.Active = index
	g.Path = g.Tabs[index]

	return true
}

// SelectPath focuses the tab holding path.
func (g *editorGroup) SelectPath(path string) bool {
	index := g.index(path)
	if index < 0 {
		return false
	}

	return g.Select(index)
}

// Close drops one tab and keeps Active on a real tab. It reports the closed
// path; an out-of-range index changes nothing and reports false.
func (g *editorGroup) Close(index int) (string, bool) {
	if index < 0 || index >= len(g.Tabs) {
		return "", false
	}

	closed := g.Tabs[index]
	g.Tabs = append(g.Tabs[:index], g.Tabs[index+1:]...)

	if index < g.Active {
		g.Active--
	}

	if g.Active >= len(g.Tabs) {
		g.Active = len(g.Tabs) - 1
	}

	if g.Active < 0 {
		g.Active = 0
	}

	g.Path = g.ActivePath()

	return closed, true
}

// ClosePath closes the tab holding path.
func (g *editorGroup) ClosePath(path string) bool {
	index := g.index(path)
	if index < 0 {
		return false
	}

	_, ok := g.Close(index)

	return ok
}

// ActivePath returns the active tab, or "" for an empty group. Path holds the
// same value after every method call.
func (g *editorGroup) ActivePath() string {
	if g.Active < 0 || g.Active >= len(g.Tabs) {
		return ""
	}

	return g.Tabs[g.Active]
}

// Len reports how many tabs the group holds.
func (g *editorGroup) Len() int { return len(g.Tabs) }

// Paths copies the open tabs in strip order, so a caller can pass the result
// to another group without aliasing this one.
func (g *editorGroup) Paths() []string {
	if len(g.Tabs) == 0 {
		return nil
	}

	paths := make([]string, len(g.Tabs))
	copy(paths, g.Tabs)

	return paths
}

// Reset replaces the group with paths, trimming each entry, dropping blanks,
// and keeping the first of each duplicate. Tabs are unlimited; active is
// clamped to a real tab, so a restored session cannot leave Active past the
// end or Path stale.
func (g *editorGroup) Reset(paths []string, active int) {
	tabs := make([]string, 0, len(paths))

	seen := make(map[string]bool, len(paths))

	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			continue
		}

		seen[path] = true

		tabs = append(tabs, path)
	}

	g.Tabs = tabs

	g.Active = active
	if g.Active >= len(g.Tabs) {
		g.Active = len(g.Tabs) - 1
	}

	if g.Active < 0 {
		g.Active = 0
	}

	g.Path = g.ActivePath()
}

// index returns the tab holding path, or -1.
func (g *editorGroup) index(path string) int {
	for i, tab := range g.Tabs {
		if tab == path {
			return i
		}
	}

	return -1
}

// groupState holds all per-group runtime state for one editor pane: tabs, active
// index, vertical/horizontal scroll offsets, wheel remainder, tab strip window,
// per-tab scroll memory, pinned set, and preview slot.
type groupState struct {
	editorGroup
	ScrollY    int
	ScrollX    int
	WheelAccum float64
	TabStart   int
	TabScroll  map[string]int
	Pinned     map[string]bool
	PreviewTab string
}

// ensureMaps initializes nil maps on a groupState.
func (g *groupState) ensureMaps() {
	if g.TabScroll == nil {
		g.TabScroll = map[string]int{}
	}
	if g.Pinned == nil {
		g.Pinned = map[string]bool{}
	}
}

// syncPath keeps Path aligned with ActivePath.
func (g *groupState) syncPath() {
	g.Path = g.ActivePath()
}

// computeRects resolves pane rectangles and divider boxes inside the bounds
// (originX, originY, totalW, totalH).
func (l groupLayout) computeRects(originX, originY, totalW, totalH int) ([]paneRect, []paneDivider) {
	if totalW < 1 {
		totalW = 1
	}
	if totalH < 1 {
		totalH = 1
	}

	divPx := l.DividerPx
	if divPx < 1 {
		divPx = splitDividerW
	}

	if l.Root != nil {
		var rects []paneRect
		var divs []paneDivider
		l.Root.computeTreeRects(originX, originY, totalW, totalH, l.MinPaneW, l.MinPaneH, divPx, &rects, &divs)
		return rects, divs
	}

	count := l.Count
	if count <= 1 {
		return []paneRect{{Group: 0, X: originX, Y: originY, W: totalW, H: totalH}}, nil
	}

	ratio := l.SplitRatio
	if ratio <= 0 {
		ratio = defaultSplitRatio
	}
	rowRatio := l.RowRatio
	if rowRatio <= 0 {
		rowRatio = defaultSplitRatio
	}

	if count == 2 && l.Axis != splitAxisGrid {
		if l.Axis == splitAxisVertical {
			topH := splitSpan(totalH, ratio, l.MinPaneH)
			botY := originY + topH + 1
			botH := totalH - topH - 1
			if botH < 1 {
				botH = 1
			}
			divY := originY + topH - divPx/2
			if divY < originY {
				divY = originY
			}
			rects := []paneRect{
				{Group: 0, X: originX, Y: originY, W: totalW, H: topH},
				{Group: 1, X: originX, Y: botY, W: totalW, H: botH},
			}
			divs := []paneDivider{
				{
					Axis:     splitAxisVertical,
					Vertical: false,
					X:        originX,
					Y:        divY,
					W:        totalW,
					H:        divPx,
					Ratio:    ratio,
					First:    0,
					Second:   1,
				},
			}
			return rects, divs
		}

		leftW := splitSpan(totalW, ratio, l.MinPaneW)
		rightX := originX + leftW + 1
		rightW := totalW - leftW - 1
		if rightW < 1 {
			rightW = 1
		}
		divX := originX + leftW - divPx/2
		if divX < originX {
			divX = originX
		}
		rects := []paneRect{
			{Group: 0, X: originX, Y: originY, W: leftW, H: totalH},
			{Group: 1, X: rightX, Y: originY, W: rightW, H: totalH},
		}
		divs := []paneDivider{
			{
				Axis:     splitAxisHorizontal,
				Vertical: true,
				X:        divX,
				Y:        originY,
				W:        divPx,
				H:        totalH,
				Ratio:    ratio,
				First:    0,
				Second:   1,
			},
		}
		return rects, divs
	}

	return computeGridRects(originX, originY, totalW, totalH, count, ratio, rowRatio, l.MinPaneW, l.MinPaneH, divPx)
}

func splitSpan(total int, ratio float64, minPane int) int {
	span := int(float64(total) * ratio)
	if minPane > 0 && total < 2*minPane {
		// No room for both floors: share evenly rather than starve one pane.
		span = total / 2
	} else if minPane > 0 {
		if span < minPane {
			span = minPane
		}
		if span > total-minPane {
			span = total - minPane
		}
	}
	if span < 1 {
		span = total
	}
	return span
}

func computeGridRects(originX, originY, totalW, totalH, count int, colRatio, rowRatio float64, minW, minH, divPx int) ([]paneRect, []paneDivider) {
	cols := int(math.Ceil(math.Sqrt(float64(count))))
	if cols < 1 {
		cols = 1
	}
	rows := (count + cols - 1) / cols
	rowHeights := splitEvenOrTwo(totalH, rows, rowRatio, minH)

	rects := make([]paneRect, 0, count)
	var divs []paneDivider

	y := originY
	group := 0
	for r := 0; r < rows; r++ {
		h := rowHeights[r]
		remaining := count - group
		panesInRow := cols
		if remaining < panesInRow {
			panesInRow = remaining
		}
		colWidths := splitEvenOrTwo(totalW, panesInRow, colRatio, minW)

		x := originX
		for c := 0; c < panesInRow; c++ {
			w := colWidths[c]
			rects = append(rects, paneRect{
				Group: group,
				X:     x,
				Y:     y,
				W:     w,
				H:     h,
			})
			if c+1 < panesInRow {
				divX := x + w - divPx/2
				if divX < x {
					divX = x
				}
				divs = append(divs, paneDivider{
					Axis:     splitAxisHorizontal,
					Vertical: true,
					X:        divX,
					Y:        y,
					W:        divPx,
					H:        h,
					Ratio:    colRatio,
					First:    group,
					Second:   group + 1,
				})
			}
			x += w + 1
			group++
		}

		if r+1 < rows {
			divY := y + h - divPx/2
			if divY < y {
				divY = y
			}
			divs = append(divs, paneDivider{
				Axis:     splitAxisVertical,
				Vertical: false,
				X:        originX,
				Y:        divY,
				W:        totalW,
				H:        divPx,
				Ratio:    rowRatio,
				First:    r,
				Second:   r + 1,
			})
		}
		y += h + 1
	}

	return rects, divs
}

func splitEvenOrTwo(total, n int, ratio float64, minPane int) []int {
	if n <= 1 {
		if total < 1 {
			total = 1
		}
		return []int{total}
	}
	if n == 2 {
		first := splitSpan(total, ratio, minPane)
		second := total - first - 1
		if second < 1 {
			second = 1
		}
		return []int{first, second}
	}

	gutters := n - 1
	avail := total - gutters
	if avail < n {
		avail = n
	}
	base := avail / n
	rem := avail % n
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = base
		if i < rem {
			out[i]++
		}
	}
	return out
}

func (n *paneLayoutNode) computeTreeRects(originX, originY, totalW, totalH, minW, minH, divPx int, rects *[]paneRect, divs *[]paneDivider) {
	if n == nil {
		return
	}
	if len(n.Children) == 0 {
		*rects = append(*rects, paneRect{
			Group: n.Group,
			X:     originX,
			Y:     originY,
			W:     max(1, totalW),
			H:     max(1, totalH),
		})
		return
	}
	if len(n.Children) == 1 {
		n.Children[0].computeTreeRects(originX, originY, totalW, totalH, minW, minH, divPx, rects, divs)
		return
	}

	ratio := n.Ratio
	if ratio <= 0 || ratio >= 1 {
		ratio = defaultSplitRatio
	}

	if n.Axis == splitAxisVertical {
		topH := splitSpan(totalH, ratio, minH)
		botH := max(1, totalH-topH-1)
		divY := max(originY, originY+topH-divPx/2)
		*divs = append(*divs, paneDivider{
			Axis:     splitAxisVertical,
			Vertical: false,
			X:        originX,
			Y:        divY,
			W:        max(1, totalW),
			H:        divPx,
			Ratio:    ratio,
			First:    n.Children[0].Group,
			Second:   n.Children[1].Group,
		})
		n.Children[0].computeTreeRects(originX, originY, totalW, topH, minW, minH, divPx, rects, divs)
		n.Children[1].computeTreeRects(originX, originY+topH+1, totalW, botH, minW, minH, divPx, rects, divs)
		return
	}

	leftW := splitSpan(totalW, ratio, minW)
	rightW := max(1, totalW-leftW-1)
	divX := max(originX, originX+leftW-divPx/2)
	*divs = append(*divs, paneDivider{
		Axis:     splitAxisHorizontal,
		Vertical: true,
		X:        divX,
		Y:        originY,
		W:        divPx,
		H:        max(1, totalH),
		Ratio:    ratio,
		First:    n.Children[0].Group,
		Second:   n.Children[1].Group,
	})
	n.Children[0].computeTreeRects(originX, originY, leftW, totalH, minW, minH, divPx, rects, divs)
	n.Children[1].computeTreeRects(originX+leftW+1, originY, rightW, totalH, minW, minH, divPx, rects, divs)
}

// ensureGroupSlots guarantees at least n slots in a.groups with initialized maps.
func (a *App) ensureGroupSlots(n int) {
	if n < 2 {
		n = 2
	}
	for len(a.groups) < n {
		var g groupState
		g.ensureMaps()
		a.groups = append(a.groups, g)
	}
	for i := range a.groups {
		a.groups[i].ensureMaps()
	}
}

// syncLegacyGroup mirrors legacy fields for groups 0 and 1 into a.groups[idx].
func (a *App) syncLegacyGroup(idx int) {
	if idx != 0 && idx != 1 {
		return
	}
	a.ensureGroupSlots(2)
	a.ensurePinnedMaps()
	if a.tabScroll[idx] == nil {
		a.tabScroll[idx] = map[string]int{}
	}

	g := &a.groups[idx]
	if idx == 0 {
		g.Tabs = a.tabs
		g.Active = a.active
	} else {
		g.Tabs = a.tabs2
		g.Active = a.active2
	}
	g.syncPath()
	g.ScrollY = a.scrollGroup[idx]
	g.ScrollX = a.scrollXGrp[idx]
	g.WheelAccum = a.splitWheelAccum[idx]
	g.TabStart = a.tabStart[idx]
	g.TabScroll = a.tabScroll[idx]
	g.Pinned = a.pinned[idx]
	g.PreviewTab = a.previewTab[idx]
}

// groupCount returns the number of active editor groups (1 when unsplit,
// 2 for horizontal/vertical 2-pane splits, or N for grid/multi-pane layouts).
func (a *App) groupCount() int {
	if !a.split {
		return 1
	}
	if a.paneCount > 2 {
		return a.paneCount
	}
	if a.splitAxis == splitAxisGrid {
		return 4
	}
	return 2
}

// group returns the groupState for idx if 0 <= idx < groupCount(), or nil.
// For groups 0 and 1, state is synced from the live legacy fields first so
// direct callers and tests stay consistent.
func (a *App) group(idx int) *groupState {
	if idx < 0 || idx >= a.groupCount() {
		return nil
	}
	a.ensureGroupSlots(idx + 1)
	if idx < 2 {
		a.syncLegacyGroup(idx)
	}
	return &a.groups[idx]
}

// groupSlot returns the backing groupState slot for idx >= 0 regardless of split state.
func (a *App) groupSlot(idx int) *groupState {
	if idx < 0 {
		idx = 0
	}
	a.ensureGroupSlots(idx + 1)
	if idx < 2 {
		a.syncLegacyGroup(idx)
	}
	return &a.groups[idx]
}

// activeGroupIndex returns the focused group index clamped to [0, groupCount()-1].
func (a *App) activeGroupIndex() int {
	if !a.split {
		return 0
	}
	if a.focusGroup < 0 || a.focusGroup >= a.groupCount() {
		return 0
	}
	return a.focusGroup
}

// activeGroupState returns the focused editor group's state.
func (a *App) activeGroupState() *groupState {
	return a.group(a.activeGroupIndex())
}

// groupTabsSlice returns the tab paths for any group 0..groupCount()-1.
func (a *App) groupTabsSlice(group int) []string {
	if g := a.group(group); g != nil {
		return g.Tabs
	}
	return nil
}

// groupActiveIndex returns the active tab index for any group 0..groupCount()-1.
func (a *App) groupActiveIndex(group int) int {
	if g := a.group(group); g != nil {
		return g.Active
	}
	return 0
}

// groupDocAt returns the active document for any group 0..groupCount()-1.
func (a *App) groupDocAt(group int) *fileDoc {
	g := a.group(group)
	if g == nil || g.Active < 0 || g.Active >= len(g.Tabs) {
		return nil
	}
	return a.docs[g.Tabs[g.Active]]
}

// groupScrollY returns the vertical scroll offset for group.
func (a *App) groupScrollY(group int) int {
	if group == 0 || group == 1 {
		return a.scrollGroup[group]
	}
	if g := a.group(group); g != nil {
		return g.ScrollY
	}
	return 0
}

// setGroupScrollY sets the vertical scroll offset for group.
func (a *App) setGroupScrollY(group, y int) {
	if group == 0 || group == 1 {
		a.scrollGroup[group] = y
		a.ensureGroupSlots(2)
		a.groups[group].ScrollY = y
		return
	}
	if g := a.group(group); g != nil {
		g.ScrollY = y
	}
}

// groupTabScrollMap returns the per-tab scroll memory map for group.
func (a *App) groupTabScrollMap(group int) map[string]int {
	if group == 0 || group == 1 {
		if a.tabScroll[group] == nil {
			a.tabScroll[group] = map[string]int{}
		}
		return a.tabScroll[group]
	}
	if g := a.group(group); g != nil {
		g.ensureMaps()
		return g.TabScroll
	}
	return nil
}

// buildGroupLayout builds the active groupLayout from App state.
func (a *App) buildGroupLayout() groupLayout {
	count := a.groupCount()
	if a.mode != "explorer" {
		count = 1
	}
	ratio := a.splitRatio
	if ratio <= 0 {
		ratio = defaultSplitRatio
	}
	rowRatio := a.splitRowRatio
	if rowRatio <= 0 {
		rowRatio = defaultSplitRatio
	}
	return groupLayout{
		Axis:       a.splitAxis,
		Count:      count,
		SplitRatio: ratio,
		RowRatio:   rowRatio,
		MinPaneW:   a.zx(paneMinWidth),
		MinPaneH:   a.zx(paneMinHeight),
		DividerPx:  a.zx(splitDividerW),
	}
}

// computePaneRects computes pane rectangles in local [0..totalW) x [0..totalH)
// editor coordinates for the current split axis and group count.
func (a *App) computePaneRects(totalW, totalH int) []paneRect {
	rects, _ := a.buildGroupLayout().computeRects(0, 0, totalW, totalH)
	return rects
}

// computePaneLayout computes both pane rectangles and divider boxes in local
// [0..totalW) x [0..totalH) coordinates.
func (a *App) computePaneLayout(totalW, totalH int) ([]paneRect, []paneDivider) {
	return a.buildGroupLayout().computeRects(0, 0, totalW, totalH)
}

// paneRects computes pane rectangles in page coordinates for the live editor area.
func (a *App) paneRects() []paneRect {
	rects, _ := a.buildGroupLayout().computeRects(
		a.windowControlLeftPx(),
		a.zx(windowControlTop),
		a.editorWidth(),
		a.splitDividerHPx(),
	)
	return rects
}
