package app

import (
	"strings"
)

// treeCapacity is the raw number of 26 px rows that fit in the sidebar.
func (a *App) treeCapacity() int {
	h := a.viewportH - a.zx(windowControlTop) - a.zx(windowControlBottom) - a.zx(treeHeadH) - a.zx(treeFilterH) - a.zx(treeFootH) - a.zx(treeInnerPad) - a.sideSectionsH()
	rows := h / a.zx(treeRowH)
	if rows < 1 {
		rows = 1
	}

	return rows
}

// treeVisibleRows is the scrollable row count after reserving the sticky
// headers. The pinned block shows N ancestors, so the window below it shows
// capacity minus N rows and the pane stays exactly full.
func (a *App) treeVisibleRows() int {
	capacity := a.treeCapacity()
	reserved := len(a.stickyTreeRows())
	visible := capacity - reserved
	if visible < 1 {
		visible = 1
	}

	return visible
}

// stickyTreeRows returns the open ancestor chain above treeOffset. The first
// visible row's parents stay pinned while its children slide under them.
// A filter lists matches flat, so there is no sticky chain then.
func (a *App) stickyTreeRows() []treeRow {
	if a.filter != "" {
		return nil
	}

	if a.ws == nil || a.treeOffset <= 0 {
		return nil
	}

	var (
		stack         []*fileNode
		stackDepths   []int
		stackIgnored  []bool
		index         int
		captured      []treeRow
		capturedFound bool
	)

	var walk func(nodes []*fileNode, depth int, parentIgnored bool) bool
	walk = func(nodes []*fileNode, depth int, parentIgnored bool) bool {
		for _, node := range nodes {
			if index == a.treeOffset {
				captured = make([]treeRow, 0, len(stack))
				for i, ancestor := range stack {
					depth := stackDepths[i]
					ancestorParentIgnored := stackIgnored[i]
					row := treeRow{
						Path:        ancestor.Path,
						Label:       a.displayPath(ancestor.Path),
						Root:        depth == 0 && a.ws.composite(),
						Name:        ancestor.Name,
						Dir:         true,
						Open:        true,
						Ignored:     ancestor.Ignored,
						IgnoredNote: ancestor.Ignored && !ancestorParentIgnored,
						Indent:      a.zx(treePad) + depth*a.zx(treeIndent),
					}
					row.Short = clipTreeName(a.drawerWidth(), row.Indent, true, row.IgnoredNote, row.Name)
					row.Selected = a.explSel[ancestor.Path]
					captured = append(captured, row)
				}
				capturedFound = true

				return true
			}

			index++

			if node.Dir && a.folders[node.Path] {
				stack = append(stack, node)
				stackDepths = append(stackDepths, depth)
				stackIgnored = append(stackIgnored, parentIgnored)

				if walk(node.Children, depth+1, parentIgnored || node.Ignored) {
					return true
				}

				stack = stack[:len(stack)-1]
				stackDepths = stackDepths[:len(stackDepths)-1]
				stackIgnored = stackIgnored[:len(stackIgnored)-1]
			}
		}

		return false
	}

	walk(a.ws.Tree, 0, false)

	if !capturedFound {
		return nil
	}

	return captured
}

// treeRows returns the visible explorer rows, the total row count, the file
// count, and whether the filter is active. It never touches disk: open
// unloaded folders are enqueued to the background loader and render as
// spinner rows until receiveDirLoads installs them.
func (a *App) treeRows() ([]treeRow, int, int, bool) {
	a.scheduleOpenFoldersLoaded()

	count := len(a.ws.Files)
	if a.filter != "" {
		return a.filteredRows()
	}

	total := countTreeOpenWithState(a.ws.Tree, a.folders) + a.explorerEditRows()
	a.clampTreeOffset(total)
	visible := a.treeVisibleRows()

	rows := make([]treeRow, 0, min(total, visible))
	index := 0
	if a.explorerNewRowIn("") {
		a.emitEditNewRow(&rows, &index, a.treeOffset, a.treeOffset+visible, 0)
	}

	a.walkTree(a.ws.Tree, 0, false, &rows, &index, a.treeOffset, a.treeOffset+visible)

	return rows, total, count, false
}

// filterNote scopes the sidebar filter when lazy: ws.Files is seen-so-far,
// not the full repo.
func (a *App) filterNote() string {
	if a.filter == "" || a.ws == nil || !a.ws.Lazy {
		return ""
	}
	return "Filtering seen files only; expand folders or use Quick Open for full-repo."
}

// walkTree appends the visible nodes in the current offset window.
// parentIgnored tracks whether an ancestor already carries the ignored
// label, so only the topmost ignored row gets the pill. It never touches
// disk: unloaded open folders emit a synthetic spinner child, LoadErr emits
// a retry row, and dirChildCap overflow emits a "more…" row. All three are
// non-focusable placeholders excluded from TreeCount.
func (a *App) walkTree(nodes []*fileNode, depth int, parentIgnored bool, rows *[]treeRow, index *int, start, end int) {
	for _, node := range nodes {
		if *index >= end {
			return
		}

		pos := *index
		*index++

		if pos >= start {
			row := treeRow{
				Path:        node.Path,
				Label:       a.displayPath(node.Path),
				Root:        depth == 0 && a.ws.composite(),
				Name:        node.Name,
				Dir:         node.Dir,
				Ignored:     node.Ignored,
				IgnoredNote: node.Ignored && !parentIgnored,
				Indent:      a.zx(treePad) + depth*a.zx(treeIndent),
			}
			row.Short = clipTreeName(a.drawerWidth(), row.Indent, row.Dir, row.IgnoredNote, row.Name)
			row.Selected = a.explSel[node.Path]
			row.Editing = a.explorerRenameRow(node.Path)
			row.DropTarget = a.explDrag != nil && a.explDrag.Moved && a.explDrag.Valid && node.Dir && a.explDrag.Target == node.Path

			if node.Dir {
				row.Open = a.folders[node.Path]
			} else if node.Meta != nil {
				icon := iconFor(node.Path, node.Meta.Lang)
				row.Lang = icon.Key
				row.Badge = icon.Badge
				row.Status = a.statuses[node.Path]
				row.StatusClass = "st-" + strings.ToLower(row.Status)
				row.Dirty = a.isDirty(node.Path)
			}

			*rows = append(*rows, row)
		}

		if node.Dir && a.folders[node.Path] {
			// Enqueue-only: never loadNode here. Unloaded/error/capped
			// states render as synthetic rows below.
			if !node.Loaded && !node.Loading && node.LoadErr == "" {
				a.requestDirLoad(node.Path)
				node.Loading = true
			}
			if node.Loading && !node.Loaded {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…", "Loading…", depth+1, true, "", false, 0)
			} else if node.LoadErr != "" {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…retry", "Retry: "+shortPath(node.LoadErr), depth+1, false, shortPath(node.LoadErr), false, 0)
			}
			if a.explorerNewRowIn(node.Path) {
				a.emitEditNewRow(rows, index, start, end, depth+1)
			}
			a.walkTree(node.Children, depth+1, parentIgnored || node.Ignored, rows, index, start, end)
			if node.More > 0 {
				a.emitTreePlaceholder(rows, index, start, end, node.Path+"/…more", "...", depth+1, false, "", true, node.More)
			}
		}
	}
}

// emitTreePlaceholder appends one synthetic spinner/retry/more row inside the
// offset window. Placeholders never join Files/ByPath and never count toward
// TreeCount.
func (a *App) emitTreePlaceholder(rows *[]treeRow, index *int, start, end int, path, name string, depth int, loading bool, loadErr string, more bool, moreCount int) {
	if *index >= end {
		return
	}
	pos := *index
	*index++
	if pos < start {
		return
	}
	display := name
	if more {
		display = "..."
	}
	row := treeRow{
		Path:      path,
		Label:     a.displayPath(path),
		Name:      display,
		Dir:       false,
		Indent:    a.zx(treePad) + depth*a.zx(treeIndent),
		Loading:   loading,
		LoadErr:   loadErr,
		More:      more,
		MoreCount: moreCount,
	}
	if more {
		row.Name = "..."
		row.Short = "..."
	} else {
		row.Short = clipTreeName(a.drawerWidth(), row.Indent, false, false, display)
	}
	*rows = append(*rows, row)
}

// filteredRows returns the visible slice of matching paths.
func (a *App) filteredRows() ([]treeRow, int, int, bool) {
	query := strings.ToLower(a.filter)
	visible := a.treeVisibleRows()
	all := make([]treeRow, 0, min(len(a.ws.Files), visible))

	for _, file := range a.ws.Files {
		if !strings.Contains(strings.ToLower(a.displayPath(file.Path)), query) {
			continue
		}

		name := file.Name
		if a.ws.composite() {
			name += " — " + a.ws.rootName(rootOf(file.Path))
		}

		all = append(all, treeRow{
			Path:        file.Path,
			Label:       a.displayPath(file.Path),
			Name:        name,
			Indent:      a.zx(treePad),
			Ignored:     file.Ignored,
			IgnoredNote: file.Ignored,
			Lang:        iconFor(file.Path, file.Lang).Key,
			Badge:       iconFor(file.Path, file.Lang).Badge,
			Status:      a.statuses[file.Path],
			StatusClass: "st-" + strings.ToLower(a.statuses[file.Path]),
			Dirty:       a.isDirty(file.Path),
		})
	}

	a.clampTreeOffset(len(all))
	from := min(a.treeOffset, len(all))
	to := min(from+visible, len(all))

	for i := from; i < to; i++ {
		all[i].Short = clipTreeName(a.drawerWidth(), all[i].Indent, false, all[i].IgnoredNote, all[i].Name)
		all[i].Selected = a.explSel[all[i].Path]
	}

	return all[from:to], len(all), len(a.ws.Files), true
}

// maxTreeOffset is the first offset whose window reaches the last row. The
// pinned folders depend on the offset and take rows from the window, so a
// limit worked out from the current offset moves as the list scrolls and the
// end flickers.
func (a *App) maxTreeOffset(total int) int {
	current := a.treeOffset
	defer func() { a.treeOffset = current }()

	offset := max(0, total-a.treeCapacity())
	for ; offset < total-1; offset++ {
		a.treeOffset = offset
		if total-offset <= a.treeVisibleRows() {
			break
		}
	}

	return offset
}

// clampTreeOffset keeps the first visible row inside the list.
func (a *App) clampTreeOffset(total int) {
	a.treeOffset = max(0, min(a.treeOffset, a.maxTreeOffset(total)))
}

// fillTreeScroll publishes the scrollbar thumb geometry.
func (a *App) fillTreeScroll(v *View) {
	if v.TreeTotal <= v.TreeVisible || v.TreeVisible < 1 {
		v.TreeScroll = false

		return
	}

	track := v.TreeVisible * a.zx(treeRowH)
	thumb := track * v.TreeVisible / v.TreeTotal
	if thumb < a.zx(treeThumbMin) {
		thumb = 18
	}

	if thumb > track {
		thumb = track
	}

	maxOffset := v.TreeTotal - v.TreeVisible
	room := track - thumb
	top := 0
	if maxOffset > 0 && room > 0 {
		top = v.TreeStart * room / maxOffset
	}

	v.TreeScroll = true
	v.TreeThumbH = thumb
	v.TreeThumbTop = top
	v.TreeTrackH = track
}

// countTreeOpen counts every visible node with the current fold state.
func countTreeOpen(nodes []*fileNode, open map[string]bool) int {
	total := 0

	for _, node := range nodes {
		total++

		if node.Dir && open[node.Path] {
			total += countTreeOpen(node.Children, open)
		}
	}

	return total
}

// countTreeOpenWithState counts visible nodes plus synthetic spinner/retry/
// more rows, mirroring walkTree. TreeCount (len(Files)) still excludes them;
// only the scroll total includes them so the window stays full.
func countTreeOpenWithState(nodes []*fileNode, open map[string]bool) int {
	total := 0
	for _, node := range nodes {
		total++
		if node.Dir && open[node.Path] {
			if node.Loading && !node.Loaded {
				total++
			} else if node.LoadErr != "" {
				total++
			}
			total += countTreeOpenWithState(node.Children, open)
			if node.More > 0 {
				total++
			}
		}
	}
	return total
}

// toggleFolder flips one directory and reveals its children when it opens.
func (a *App) toggleFolder(path string) {
	a.onToggleDir(path)
}

// revealTreeFolder puts a newly expanded folder at the top of the tree.
func (a *App) revealTreeFolder(path string) {
	index := 0
	if !treeRowIndex(a.ws.Tree, a.folders, path, &index) {
		return
	}

	visible := a.treeVisibleRows()
	if index > a.treeOffset+visible-4 {
		a.treeOffset = index
	}

	a.clampTreeOffset(countTreeOpen(a.ws.Tree, a.folders))
}

// treeRowIndex finds the row index of one path in the current fold state.
func treeRowIndex(nodes []*fileNode, open map[string]bool, path string, index *int) bool {
	for _, node := range nodes {
		pos := *index
		*index++

		if node.Path == path {
			*index = pos

			return true
		}

		if node.Dir && open[node.Path] && treeRowIndex(node.Children, open, path, index) {
			return true
		}
	}

	return false
}

// collapseAll closes every folder and drops in-flight directory loads so
// late replies are discarded (cancellation via token-drop).
func (a *App) collapseAll() {
	for path := range a.folders {
		delete(a.folders, path)
	}
	for path := range a.dirLoads {
		delete(a.dirLoads, path)
	}
	if a.ws != nil {
		var clear func([]*fileNode)
		clear = func(nodes []*fileNode) {
			for _, n := range nodes {
				n.Loading = false
				clear(n.Children)
			}
		}
		clear(a.ws.Tree)
	}

	a.treeOffset = 0

	if a.filter != "" {
		a.filter = ""
		a.page.Form().SetFormValue("filter", "")
	}

	a.refresh()
}
