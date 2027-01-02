package app

import (
	"strings"
)

// diffColumns is the text cell count for the unified or split diff.
func (a *App) diffColumns() (int, int) {
	w := a.editorWidth()

	unified := int(float64(w-a.zx(diffUnifiedW)) / a.cellW("editor"))
	split := int(float64(w/2-a.zx(diffSplitW)) / a.cellW("editor"))

	if unified < wrapMinCols {
		unified = wrapMinCols
	}

	if split < wrapMinCols {
		split = wrapMinCols
	}

	return unified, split
}

// currentDiffRows returns the rows for the working tree or the selected commit.
func (a *App) currentDiffRows() []diffRow {
	if a.diffSource == "commit" {
		return a.commitRows
	}

	return a.diffRows
}

// diffDisplayRows expands the selected diff to the visual rows the page draws.
func (a *App) diffDisplayRows() []diffRow {
	rows := a.currentDiffRows()
	if len(rows) == 0 {
		return nil
	}

	if !a.wrap {
		return rows
	}

	unified, split := a.diffColumns()
	key := diffWrapKey{
		generation: a.diffRowsGen,
		source:     a.diffSource,
		path:       a.diffViewPath(),
		split:      a.diffSplit,
		unified:    unified,
		splitCols:  split,
	}

	if a.diffWrap.valid && a.diffWrap.key == key {
		return a.diffWrap.rows
	}
	if cached, ok := a.diffWrapCache[key]; ok {
		a.diffWrap = diffWrapCache{key: key, rows: cached, valid: true}
		return cached
	}

	wrapped := wrapDiffRows(rows, unified, split, true)
	a.diffWrap = diffWrapCache{key: key, rows: wrapped, valid: true}
	if a.diffWrapCache == nil || len(a.diffWrapCache) >= 32 {
		a.diffWrapCache = make(map[diffWrapKey][]diffRow)
	}
	a.diffWrapCache[key] = wrapped

	return wrapped
}

// diffViewPath is the file whose rows currentDiffRows returns.
func (a *App) diffViewPath() string {
	switch a.diffSource {
	case "commit":
		return a.commitFile
	case "branch":
		return a.branchPath
	case "agent":
		return a.agentPath
	case diffSourceReview:
		return a.reviewFixPath()
	default:
		return a.diffPath
	}
}

// fillDiff fills the Source Control list and the selected diff rows.
func (a *App) fillDiff(v *View) {
	active := a.changes
	if a.diffSource == "branch" {
		active = a.branchChanges
	}
	if a.diffSource == "agent" {
		active = a.agentChanges
	}
	if a.diffSource == diffSourceReview {
		active = a.review.fix
	}

	// Working-tree sections keep staged rows above unstaged rows. Branch and
	// commit diffs keep the single combined list.
	stagedAll := active.Staged
	unstagedAll := active.Unstaged
	sectioned := a.diffSource != "branch" && a.diffSource != "commit" && a.diffSource != "agent" && a.diffSource != diffSourceReview
	if sectioned && len(stagedAll) == 0 && len(unstagedAll) == 0 {
		unstagedAll = active.Files
	}
	if !sectioned {
		stagedAll = nil
		unstagedAll = nil
	}

	conflictAll := []changedFile(nil)
	if sectioned && a.diffSource == "working" {
		conflictAll = active.Conflicts
	}

	files := a.sidebarChangeFiles()
	d := diffView{
		Split:      a.diffSplit,
		Sample:     active.Sample,
		Note:       active.Note,
		EmptyTitle: active.EmptyTitle,
		HasChanges: len(files) > 0,
		Count:      len(files),
		Tools:      a.changesToolsShown(),
	}
	if a.palx.compareFiles[0] != "" {
		d.BranchTitle = "File comparison"
	}

	add, del := active.totals()
	d.TotalAdd, d.TotalDel = add, del
	selected := a.diffPath
	if a.mode == "merge" {
		selected = ""
	}
	if a.diffSource == "branch" {
		selected = a.branchPath
	}
	if a.diffSource == "agent" {
		selected = a.agentPath
	}
	if a.diffSource == diffSourceReview {
		selected = a.reviewFixPath()
	}
	if a.diffSource == "commit" {
		selected = a.commitFile
		d.Note = ""
		d.EmptyTitle = "No files in this commit"
		d.TotalAdd, d.TotalDel = 0, 0
		if commit := a.findCommit(a.commitOpen); commit != nil {
			d.TotalAdd, d.TotalDel = commit.Add, commit.Del
		}
	}

	if sectioned {
		d.ConflictCount = len(conflictAll)
		d.HasConflicts = len(conflictAll) > 0
		d.StagedCount = len(stagedAll)
		d.UnstagedCount = len(unstagedAll)
		d.HasStaged = len(stagedAll) > 0
		d.HasUnstaged = len(unstagedAll) > 0
		d.HasChanges = len(stagedAll)+len(unstagedAll)+len(conflictAll) > 0
		d.Count = len(stagedAll) + len(unstagedAll) + len(conflictAll)
		d.SelectedCount = a.selectedCount()

		// Conflicts stay pinned above the windowed staged and unstaged
		// sections, so a scroll can never hide an unresolved path.
		for _, file := range conflictAll {
			d.Conflicts = append(d.Conflicts, diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Selected:    a.mode == "merge" && a.mergePath == file.Path,
				Conflicts:   file.Conflicts,
			})
		}

		total := len(stagedAll) + len(unstagedAll)
		visible := a.changeVisibleRows()
		from, to := a.changesScroll.Rows(total, visible)

		d.Scroll = total > visible
		d.AtTop = from == 0
		d.AtEnd = to >= total

		if d.Scroll {
			track := a.changesTrackHeight()
			d.ScrollTop, d.ScrollHeight, _ = a.changesScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
			d.ScrollTrack = track
			d.RailLeft = a.paneRailLeftPx()
			d.RailTop = a.zx(windowControlTop) + a.zx(treeHeadH) + a.zx(a.changesHeadHeight())
			d.RailThumbTop = d.RailTop + d.ScrollTop
			d.ThumbCells = max(1, d.ScrollHeight/a.zx(thumbCellH))
		}

		combined := make([]changedFile, 0, total)
		combined = append(combined, stagedAll...)
		combined = append(combined, unstagedAll...)
		if to > len(combined) {
			to = len(combined)
		}
		if from > to {
			from = to
		}

		for i, file := range combined[from:to] {
			row := diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Add:         file.Add,
				Del:         file.Del,
				Selected:    file.Path == selected,
				Staged:      from+i < len(stagedAll),
				Multi:       a.selected[file.Path],
				Conflicts:   file.Conflicts,
			}
			d.Files = append(d.Files, row)

			if row.Staged {
				d.Staged = append(d.Staged, row)
			} else {
				d.Unstaged = append(d.Unstaged, row)
			}
		}
	} else {
		total := len(files)
		visible := a.changeVisibleRows()
		from, to := a.changesScroll.Rows(total, visible)

		d.Scroll = total > visible
		d.AtTop = from == 0
		d.AtEnd = to >= total

		if d.Scroll {
			track := a.changesTrackHeight()
			d.ScrollTop, d.ScrollHeight, _ = a.changesScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
			d.ScrollTrack = track
			d.RailLeft = a.paneRailLeftPx()
			d.RailTop = a.zx(windowControlTop) + a.zx(treeHeadH) + a.zx(a.changesHeadHeight())
			d.RailThumbTop = d.RailTop + d.ScrollTop
			d.ThumbCells = max(1, d.ScrollHeight/a.zx(thumbCellH))
		}

		for _, file := range files[from:to] {
			d.Files = append(d.Files, diffFileRow{
				Path:        file.Path,
				Name:        baseName(file.Path),
				Dir:         dirName(file.Path),
				Status:      file.Status,
				StatusClass: "st-" + strings.ToLower(file.Status),
				Lang:        iconFor(file.Path, languageOf(file.Path)).Key,
				Badge:       iconFor(file.Path, languageOf(file.Path)).Badge,
				Add:         file.Add,
				Del:         file.Del,
				Selected:    file.Path == selected,
				Multi:       a.selected[file.Path],
			})
		}
	}

	if a.diffSource == "commit" {
		a.fillCommitDiff(v, &d)
		v.Diff = d

		return
	}

	d.Source = a.diffSource
	d.HasFiles = len(active.Files) > 0

	if a.mode == "merge" {
		v.Diff = d

		return
	}

	if !d.HasFiles {
		if d.HasConflicts {
			d.EmptyTitle = "Resolve merge conflicts"
			d.Note = "Select a Merge Conflicts row above to open the merge editor."
		}

		v.Diff = d

		return
	}

	file := findFile(active.Files, selected)
	if file == nil {
		file = &active.Files[0]
	}

	a.fillDiffFile(v, &d, file)
	d.Selected = file.Path
	v.Diff = d
}

func (a *App) sidebarChangeFiles() []changedFile {
	if a.diffSource == "agent" {
		return a.agentChanges.Files
	}
	if a.diffSource == diffSourceReview {
		return a.review.fix.Files
	}
	if a.diffSource == "branch" {
		return a.branchChanges.Files
	}
	if a.diffSource == "commit" {
		commit := a.findCommit(a.commitOpen)
		if commit == nil {
			return nil
		}
		files := make([]changedFile, 0, len(commit.Files))
		for _, file := range commit.Files {
			files = append(files, changedFile{
				Path: file.Path, OldPath: file.OldPath, Status: file.Status,
				Add: file.Add, Del: file.Del, Binary: file.Binary,
			})
		}
		return files
	}
	if len(a.changes.Staged) == 0 && len(a.changes.Unstaged) == 0 {
		return a.changes.Files
	}

	return a.workingAllFiles()
}

// fillCommitDiff publishes the selected file from one commit.
func (a *App) fillCommitDiff(v *View, d *diffView) {
	commit := a.findCommit(a.commitOpen)
	d.Source = "commit"
	d.HasFiles = false

	if commit == nil {
		d.Note = "The selected commit is no longer in history."

		return
	}

	d.CommitHash = commit.Hash
	d.CommitShort = commit.Short
	d.CommitSubject = commit.Subject
	d.CommitAuthor = commit.Author
	d.CommitDate = commit.Date

	path := a.commitFile
	if path == "" && len(commit.Files) > 0 {
		path = commit.Files[0].Path
	}

	file := a.commitDetails[commitDetailKey(commit.Hash, path)]
	if file == nil {
		if msg, failed := a.commitErrors[commitDetailKey(commit.Hash, path)]; failed {
			d.Note = "Couldn't load the patch for " + path + ": " + msg + ". Reselect the file or press R to retry."
			d.EmptyTitle = "Commit diff"
			d.Loading = false

			return
		}
		if !a.ws.Sample && path != "" {
			d.Note = "Loading the patch for " + path + "…"
			d.Loading = true
		} else {
			d.Note = "Choose a file in the commit to read its patch."
		}

		d.EmptyTitle = "Commit diff"

		return
	}

	d.HasFiles = true
	d.Selected = file.Path
	a.fillDiffFile(v, d, file)
}

// fillDiffFile fills the diff header, document metadata, and visible rows.
func (a *App) fillDiffFile(v *View, d *diffView, file *changedFile) {
	d.Path = file.Path
	d.Name = baseName(file.Path)
	d.Dir = dirName(file.Path)
	d.Lang = languageOf(file.Path)
	d.FindNarrow = v.PaneWidth < a.zx(findNarrowW)
	d.Badge = languageInfo(languageOf(file.Path)).Badge
	d.Status = file.Status
	d.StatusCls = "st-" + strings.ToLower(file.Status)
	d.Add = file.Add
	d.Del = file.Del
	d.Hunks = len(file.Hunks)
	d.CanEdit = d.Source == "working" && !file.Binary && file.Status != "D" && !file.Oversized
	// Deleted files revert by restoring the file, untracked and added files
	// by deleting it; renames stay on file-level discard so a hunk revert
	// cannot silently undo the rename.
	d.CanRevert = d.Source == "working" && !file.Binary && !file.Oversized && file.Status != "R"

	bar := diffBar(a.rowWidth(v.PaneLeft, v.PaneWidth), a.barFont(), diffBarInput{
		Name: d.Name, Dir: d.Dir, Commit: d.CommitShort, Subject: d.CommitSubject,
		Add: d.Add, Del: d.Del, Hunks: d.Hunks, CanEdit: d.CanEdit,
	})
	d.NameShort, d.DirShort, d.SubjectShort, d.Hide = bar.Name, bar.Dir, bar.Subject, bar.Hide

	doc := a.docs[file.Path]
	if doc == nil && a.details {
		doc = a.ws.openDoc(file.Path)
		a.docs[file.Path] = doc
	}

	if doc != nil {
		v.Active = doc.Path
		v.ActiveDir = shortPath(dirName(doc.Path))
		v.ActiveName = baseName(doc.Path)
		v.Lang = doc.Lang
		v.LangLabel = languageInfo(doc.Lang).Label
		v.Badge = languageInfo(doc.Lang).Badge
		v.LineCount = len(doc.Lines)
		v.ByteSize = humanSize(doc.ByteSize)
		v.Encoding = doc.Encoding
		v.EOL = doc.EOL
		v.Indent = doc.Indent
		v.Truncated = doc.Truncated
		v.Outline = doc.Outline

		if d.Source == "commit" || d.Source == "branch" || d.Source == diffSourceReview {
			v.Status = file.Status
		} else {
			v.Status = a.statuses[doc.Path]
		}

		v.StatusClass = "st-" + strings.ToLower(v.Status)
	} else {
		// Avoid synchronously reading and tokenizing the entire file when
		// viewing its diff. Populate header/status metadata from the diff
		// and workspace index instead.
		v.Active = file.Path
		v.ActiveDir = shortPath(d.Dir)
		v.ActiveName = d.Name
		v.Lang = d.Lang
		v.LangLabel = languageInfo(d.Lang).Label
		v.Badge = d.Badge
		v.LineCount = file.TotalLines
		if meta := a.ws.ByPath[file.Path]; meta != nil {
			v.ByteSize = humanSize(meta.Size)
			v.Encoding = meta.Encoding
			v.EOL = meta.EOL
			v.Indent = meta.Indent
		}
		if d.Source == "commit" || d.Source == "branch" || d.Source == diffSourceReview {
			v.Status = file.Status
		} else {
			v.Status = a.statuses[file.Path]
		}
		v.StatusClass = "st-" + strings.ToLower(v.Status)
	}

	rows := a.diffDisplayRows()
	if !a.wrap {
		d.ScrollX = a.scrollX
	}

	start, end, track := a.windowSlice(len(rows))
	d.TrackTop = track

	changeRows := a.fileNavChangeRows(file.Path)
	changeIndex := a.fileNavChangeIndex(file.Path, changeRows)
	d.CanPrevChange = changeIndex > 0
	d.CanNextChange = changeIndex+1 < len(changeRows)

	if len(rows) > 0 {
		visible := append([]diffRow(nil), rows[start:end]...)
		current := a.scrollY / a.zx(rowH)
		if a.changeNav.valid && a.changeNav.path == file.Path &&
			a.changeNav.mode == a.mode && a.changeNav.scroll == a.scrollY {
			current = a.changeNav.row
		}
		markCurrentDiffChangeWithStarts(rows, visible, start, current, a.cachedChangeStarts(rows))
		if reducedDiff(*file) {
			highlightVisibleDiffRows(visible, d.Lang)
		}
		a.markDiffFindRows(rows, visible, start)
		a.sliceUnwrappedDiffRows(visible)
		d.Rows = visible
	}
}

// sliceUnwrappedDiffRows trims unwrapped diff rows to their visible rune
// window, with hunk labels clipped the way clipDiffRows clips them. The laid
// text then fits its cell, so the engine never wraps it into the rows below.
// EditStart keeps full-line columns and click math keeps the full scrollX.
func (a *App) sliceUnwrappedDiffRows(visible []diffRow) {
	if a.wrap {
		for i := range visible {
			visible[i].ScrollX = 0
		}

		return
	}

	unified, split := a.diffColumns()
	col, rem := a.hscrollWindow(a.cellW("editor"), unified)

	for i := range visible {
		row := &visible[i]
		if row.Kind == rowExpand {
			continue
		}

		if row.Kind == "split" {
			row.Left = sliceSegments(row.Left, col, split)
			row.Right = sliceSegments(row.Right, col, split)
		} else {
			row.Left = sliceSegments(row.Left, col, unified)
			row.Right = sliceSegments(row.Right, col, unified)
		}

		if row.Hunk != "" {
			if runes := []rune(row.Hunk); len(runes) > unified {
				row.Hunk = string(runes[:unified]) + "…"
			}
		}

		row.ScrollX = rem
	}
}

func diffChangedRow(row diffRow) bool {
	return row.Kind == rowAdd || row.Kind == rowDel ||
		row.Kind == "split" && (row.LeftKind == rowDel || row.RightKind == rowAdd)
}

func diffChangeStarts(rows []diffRow) []int {
	var starts []int
	inside := false
	for i, row := range rows {
		changed := diffChangedRow(row)
		if changed && !inside {
			starts = append(starts, i)
		}
		inside = changed
	}
	return starts
}

func markCurrentDiffChange(rows, visible []diffRow, start, current int) {
	markCurrentDiffChangeWithStarts(rows, visible, start, current, diffChangeStarts(rows))
}

// markCurrentDiffChangeWithStarts is markCurrentDiffChange with precomputed
// starts, for the per-frame path that reuses the cached scan.
func markCurrentDiffChangeWithStarts(rows, visible []diffRow, start, current int, starts []int) {
	if len(starts) == 0 {
		return
	}
	selected := starts[0]
	for _, row := range starts {
		if row > current {
			break
		}
		selected = row
	}
	end := selected
	for end < len(rows) && diffChangedRow(rows[end]) {
		end++
	}
	for i := range visible {
		visible[i].Current = start+i >= selected && start+i < end
	}
}

// cachedChangeStarts returns the change-block starts for the current display
// rows, rescanning only when the diff generation, wrap shape, or row count
// changed since the last call.
func (a *App) cachedChangeStarts(rows []diffRow) []int {
	unified, split := 0, 0
	if a.wrap {
		unified, split = a.diffColumns()
	}
	if a.changeStartsOK && a.changeStartsGen == a.diffRowsGen &&
		a.changeStartsWrap == a.wrap && a.changeStartsCols == [2]int{unified, split} &&
		a.changeStartsN == len(rows) {
		return a.changeStarts
	}
	starts := diffChangeStarts(rows)
	a.changeStarts = starts
	a.changeStartsGen = a.diffRowsGen
	a.changeStartsWrap = a.wrap
	a.changeStartsCols = [2]int{unified, split}
	a.changeStartsN = len(rows)
	a.changeStartsOK = true
	return starts
}

type diffRowsCacheKey struct {
	source string
	path   string
	split  bool
}

type diffRowsCacheEntry struct {
	filePtr    *changedFile
	hunksPtr   *hunk
	hunksLen   int
	totalLines int
	add, del   int
	rows       []diffRow
	gen        uint64
}

// rebuildDiffRows renders every row for the selected file and split mode.
func (a *App) rebuildDiffRows() {
	if a.diffSource == "commit" {
		a.rebuildCommitRows()

		return
	}

	a.diffRows = nil

	file := findFile(a.changes.Files, a.diffPath)
	if a.diffSource == "branch" {
		file = findFile(a.branchChanges.Files, a.branchPath)
	}
	if a.diffSource == diffSourceReview {
		file = findFile(a.review.fix.Files, a.reviewFixPath())
	}
	if a.diffSource == "agent" {
		a.diffRowsSeq++
		a.diffRowsGen = a.diffRowsSeq
		a.rebuildAgentDiffRows()
		return
	}
	if file == nil {
		a.diffRowsSeq++
		a.diffRowsGen = a.diffRowsSeq
		return
	}

	if file.TotalLines == 0 && !file.Oversized && a.diffSource != "branch" && a.diffSource != diffSourceReview {
		file.TotalLines = a.fileTotalLines(file.Path)
	}

	var hunksPtr *hunk
	if len(file.Hunks) > 0 {
		hunksPtr = &file.Hunks[0]
	}
	cacheKey := diffRowsCacheKey{source: a.diffSource, path: file.Path, split: a.diffSplit}
	if entry, ok := a.diffRowsCache[cacheKey]; ok &&
		entry.filePtr == file &&
		entry.hunksLen == len(file.Hunks) &&
		entry.hunksPtr == hunksPtr &&
		entry.totalLines == file.TotalLines &&
		entry.add == file.Add &&
		entry.del == file.Del {
		a.diffRows = entry.rows
		a.diffRowsGen = entry.gen
		return
	}

	a.diffRowsSeq++
	a.diffRowsGen = a.diffRowsSeq

	lang := languageOf(file.Path)
	if a.diffSplit {
		a.diffRows = diffRowsSplit(*file, lang)
	} else {
		a.diffRows = diffRowsUnified(*file, lang)
	}
	if a.diffSource == "branch" || a.diffSource == diffSourceReview {
		rows := a.diffRows[:0]
		for _, row := range a.diffRows {
			if a.diffSource == diffSourceReview {
				row.HasRevert, row.EditLine, row.EditID = false, 0, ""
			}
			if row.Kind != rowExpand {
				rows = append(rows, row)
			}
		}
		a.diffRows = rows
	}

	if a.diffRowsCache == nil || len(a.diffRowsCache) >= 32 {
		a.diffRowsCache = make(map[diffRowsCacheKey]diffRowsCacheEntry)
	}
	a.diffRowsCache[cacheKey] = diffRowsCacheEntry{
		filePtr:    file,
		hunksPtr:   hunksPtr,
		hunksLen:   len(file.Hunks),
		totalLines: file.TotalLines,
		add:        file.Add,
		del:        file.Del,
		rows:       a.diffRows,
		gen:        a.diffRowsGen,
	}
}

// jumpHunk moves to the previous or next change block in the current diff.
// It shares fileNavChangeStep so the crumbs arrows and the bottom-center
// navigator use one highlight and one enabled state. A lone addition, or an
// adjacent addition and deletion, is one block, so both arrows stay off.
// With several blocks the down arrow starts on and the up arrow turns on
// after stepping down.
func (a *App) jumpHunk(delta int) {
	a.fileNavChangeStep(delta)
}
