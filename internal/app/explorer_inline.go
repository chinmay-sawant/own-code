package app

// In-row explorer editing. Rename turns the row itself into the input; a new
// file or folder gets a synthetic row at the top of its folder. While the
// filter flattens the tree there is no folder to put a row in, so the boxed
// prompt above the tree stays in use (see ExplorerInputPrompt).

// explorerNewMode reports whether the open input creates a file or folder.
func (a *App) explorerNewMode() bool {
	return a.explorerInput.Open &&
		(a.explorerInput.Mode == explorerInputNewFile || a.explorerInput.Mode == explorerInputNewFolder)
}

// explorerRenameRow reports whether path is the row being renamed.
func (a *App) explorerRenameRow(path string) bool {
	return a.explorerInput.Open && a.filter == "" &&
		a.explorerInput.Mode == explorerInputRename && a.explorerInput.Target == path
}

// explorerNewRowIn reports whether the new-item row belongs under dir ("" is
// the workspace root).
func (a *App) explorerNewRowIn(dir string) bool {
	if !a.explorerNewMode() || a.filter != "" || a.explorerInput.Dir != dir {
		return false
	}

	return dir == "" || a.folders[dir]
}

// explorerEditRows is the number of synthetic rows the input adds.
func (a *App) explorerEditRows() int {
	if !a.explorerNewMode() || a.filter != "" {
		return 0
	}

	dir := a.explorerInput.Dir
	if dir == "" || a.folders[dir] {
		return 1
	}

	return 0
}

// emitEditNewRow appends the new-item input row inside the offset window.
func (a *App) emitEditNewRow(rows *[]treeRow, index *int, start, end, depth int) {
	if *index >= end {
		return
	}

	pos := *index
	*index++

	if pos < start {
		return
	}

	*rows = append(*rows, treeRow{
		Path:    "\x00new",
		Dir:     a.explorerInput.Mode == explorerInputNewFolder,
		Indent:  a.zx(treePad) + depth*a.zx(treeIndent),
		EditNew: true,
	})
}

// prepareExplorerInputRow opens the folder a new item lands in and scrolls
// the row the input will occupy into the window.
func (a *App) prepareExplorerInputRow() {
	if a.ws == nil || a.filter != "" {
		return
	}

	in := a.explorerInput

	switch in.Mode {
	case explorerInputNewFile, explorerInputNewFolder:
		if in.Dir != "" {
			a.folders[in.Dir] = true
			a.revealTreeRow(in.Dir)
		} else {
			a.treeOffset = 0
		}
	case explorerInputRename:
		a.revealTreeRow(in.Target)
	}
}

// revealTreeRow scrolls the tree so the row for path is inside the window.
func (a *App) revealTreeRow(path string) {
	index := 0
	if !treeRowIndex(a.ws.Tree, a.folders, path, &index) {
		return
	}

	visible := a.treeVisibleRows()

	switch {
	case index < a.treeOffset:
		a.treeOffset = index
	case index >= a.treeOffset+visible-1:
		a.treeOffset = index - visible + 2
	}

	a.clampTreeOffset(countTreeOpen(a.ws.Tree, a.folders)+a.explorerEditRows(), visible)
}
