package app

import (
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

// toggleEdit switches the focused editor between the token view and a plain
// text buffer. Editing stays in the left group; the right group is a view.
func (a *App) toggleEdit() {
	if a.split && a.focusGroup == 1 {
		a.focusGroup = 0
	}

	doc := a.groupDoc(0)
	if doc == nil || doc.Err != "" || doc.Binary || doc.Image != nil {
		a.showToast("info", "Edit", "Open a text file in the left pane before editing.")
		a.refresh()

		return
	}
	if doc.LargeReadOnly {
		a.showToast("info", "Read-only large file", "Files over 4 MB or 100,000 lines open read-only.")
		a.refresh()

		return
	}

	if a.editing {
		a.finishEdit()
		a.showToast("info", "Source view", "Edits stay in memory until you save.")
		a.refresh()

		return
	}

	diskRaw, diskErr := a.ws.readFile(doc.Path)
	diskText, _, _, decoded := decodeText(diskRaw)
	if diskErr == nil && !decoded && !a.isDirty(doc.Path) {
		a.showToast("error", "Cannot edit", "The file on disk is binary.")
		a.refresh()
		return
	}
	raw, err := []byte(diskText), diskErr
	wasDirty := a.isDirty(doc.Path)
	if wasDirty && doc.Err == "" {
		raw = []byte(docRawEditText(doc))
		err = nil
	}

	if err != nil {
		a.showToast("error", "Cannot edit", err.Error())
		a.refresh()

		return
	}

	a.edit = edit.NewBuffer(doc.Path, raw)
	if wasDirty {
		if diskErr == nil {
			a.edit.Original = edit.NewBuffer(doc.Path, []byte(diskText)).Original
			a.edit.Dirty = a.edit.Text() != a.edit.Original
		} else {
			a.edit.Original = ""
			a.edit.Dirty = true
		}
	}
	a.editing = true
	// Remember what is on disk now, so a later outside change is noticed
	// before a save can overwrite it. A dirty file keeps its older baseline.
	if !wasDirty {
		delete(a.diskBase, doc.Path)
		delete(a.extPrompted, doc.Path)
	}
	if diskErr == nil {
		a.noteDiskBaseline(doc.Path, diskRaw)
	}
	// Entering edit mode auto-pins the file so a dirty preview survives.
	a.autoPinForEdit(doc.Path)
	a.editCaret = 0
	a.editAnchor = 0
	a.restoreUndo()
	if p := a.recovery.files[doc.Path]; p != nil && p.recovered {
		a.setCursorSet(p.selection)
		a.edit.Dirty = true
	}
	a.preview = false
	a.findOpen = false
	a.replaceOpen = false
	a.resetScroll()
	a.ensureEditCaretVisible()
	a.refresh()
}

// beginEditAtLine enters edit mode with the caret on the clicked source line.
func (a *App) beginEditAtLine(line int) {
	a.beginEditAt(line, 0)
}

// beginEditAt enters edit mode with the caret at a line and display column.
// The column is a display column with tabs expanded, matching the way the
// code view paints. It is clamped to the line so a click past the end lands
// on the last glyph.
func (a *App) beginEditAt(line, displayCol int) {
	a.inlineCard = inlineCard{}

	if !a.editing {
		a.toggleEdit()
	}

	if a.edit == nil {
		return
	}

	// Editing auto-pins the file so a dirty preview is never replaced.
	a.autoPinForEdit(a.edit.Path)

	text := a.edit.Text()
	rawLine := lineTextAt(text, line)
	rawCol := rawColumnAt(rawLine, max(0, displayCol))
	if lineLen := utf8.RuneCountInString(rawLine); rawCol > lineLen {
		rawCol = lineLen
	}

	offset := lineRuneOffsetInText(text, line) + rawCol

	a.editCaret = offset
	a.editAnchor = offset
	a.ensureEditCaretVisible()
	a.refresh()
}

// editPath is the file with a live edit buffer.
func (a *App) editPath() string {
	if a.edit == nil {
		return ""
	}

	return a.edit.Path
}

// applyEditText copies the textarea value into the buffer. SetData runs on
// the next state change, so typing does not rebuild the page per keystroke.
func (a *App) applyEditText(text string) {
	if a.edit == nil {
		return
	}

	// Typing auto-pins the file so a dirty preview survives.
	a.autoPinForEdit(a.edit.Path)
	a.edit.SetText(text)
	a.setDirty(a.edit.Path, a.edit.Dirty)
	a.view.EditDirty = a.edit.Dirty
	a.scheduleAutoSave()
}

// finishEdit folds the in-memory buffer back into the document and leaves
// edit mode. Unsaved text remains visible and is marked dirty.
func (a *App) finishEdit() {
	if !a.editing {
		return
	}

	path := a.editPath()
	a.commitEditBuffer()
	if p := a.recovery.files[path]; p != nil {
		p.selection = a.cursorSet()
	}
	a.parkUndo()
	a.editing = false
	a.edit = nil
	a.editCaret = 0
	a.editAnchor = 0
	a.editUndo = nil
	a.editRedo = nil

	// Focus-change autosave fires when the buffer folds on navigation.
	if path != "" {
		a.autosaveFocusSave()
	}
}

// commitEditBuffer updates the document behind the buffer without writing to
// disk, so the source view shows the unsaved text.
func (a *App) commitEditBuffer() {
	if a.edit == nil {
		return
	}

	doc := a.docs[a.edit.Path]
	if doc == nil {
		return
	}

	foldBuffer(doc, a.edit)
	a.setDirty(doc.Path, a.edit.Dirty)
	a.lspTouch(doc.Path)
}

func foldBuffer(doc *fileDoc, buffer *edit.Buffer) {
	text := buffer.Text()
	editLines := buffer.LinesSlice()
	lines := make([]string, len(editLines))

	for i, line := range editLines {
		lines[i] = expandTabs(strings.TrimSuffix(line, "\r"))
	}

	doc.Lines = lines
	doc.Tabs = tabMapOf(editLines)
	doc.Tokens = doc.tokenizeLines(lines)
	doc.Outline = outline(doc.Lang, lines)
	doc.ByteSize = int64(len(text))
	// Unsaved text stays editable past the limits, so it can be cut back or
	// saved. A clean buffer keeps what openDoc decided from the disk file.
	if buffer.Dirty {
		doc.LargeReadOnly = false
	}
	doc.Preview = nil
	doc.PreviewLine = nil
	doc.Wrap = nil
}

// commitEditLine updates doc incrementally for a single-line edit at line
// (when the buffer line count is unchanged), preserving doc.Lines, doc.Wrap,
// doc.mm, and untouched doc.Tokens instead of re-splitting and re-wrapping
// the whole file.
func (a *App) commitEditLine(doc *fileDoc, line int, deltaBytes int64) {
	if a.edit == nil || doc == nil || line < 0 || line >= len(doc.Lines) {
		a.commitEditBuffer()
		return
	}

	rawLine := a.edit.Line(line)
	expanded := expandTabs(strings.TrimSuffix(rawLine, "\r"))
	doc.Lines[line] = expanded

	starts := tabStartsOf(rawLine)
	if len(starts) > 0 {
		if doc.Tabs == nil {
			doc.Tabs = map[int][]int{}
		}
		doc.Tabs[line] = starts
	} else if doc.Tabs != nil {
		delete(doc.Tabs, line)
		if len(doc.Tabs) == 0 {
			doc.Tabs = nil
		}
	}

	endDirty := line + 1
	if c := doc.Syntax; c != nil && len(c.lines) == len(doc.Lines) && len(doc.Tokens) == len(doc.Lines) && len(c.states) == len(doc.Lines) && !hasEarlierDirtyLine(c.dirty, line) {
		st := c.states[line]
		n := len(doc.Lines)
		i := line
		for i < n {
			isDirty := (c.dirty != nil && c.dirty[i]) || doc.Lines[i] != c.lines[i] || c.states[i] != st
			if !isDirty {
				break
			}
			c.states[i] = st
			c.lines[i] = doc.Lines[i]
			segs, next := scanLineWithState(c.lang, st, i, doc.Lines[i])
			c.tokenCache[i] = segs
			doc.Tokens[i] = segs
			st = next
			i++
		}
		if i > endDirty {
			endDirty = i
		}
		clear(c.dirty)
	} else {
		doc.Tokens = doc.tokenizeLines(doc.Lines)
		endDirty = len(doc.Lines)
	}

	if len(doc.Folded) > 0 {
		doc.regsKeyPtr = nil
		doc.foldView = nil
	}

	if len(doc.mm) == len(doc.Lines) && doc.mmKeyPtr == &doc.Lines[0] {
		trimmed := strings.TrimLeft(expanded, " \t")
		indent := min(len(expanded)-len(trimmed), minimapMaxCols)
		doc.mm[line] = minimapLine{
			indent: uint8(min(indent, 255)),
			length: uint8(min(utf8.RuneCountInString(strings.TrimRight(trimmed, " \t")), minimapMaxCols)),
		}
	}

	if doc.Wrap != nil {
		if endDirty-line > 16 || !patchWrapPlanLines(doc, doc.Wrap, line, endDirty) {
			doc.Wrap = nil
		}
	}

	doc.Outline = outline(doc.Lang, doc.Lines)
	doc.ByteSize += deltaBytes
	if a.edit.Dirty {
		doc.LargeReadOnly = false
	}
	doc.Preview = nil
	doc.PreviewLine = nil
	a.setDirty(doc.Path, a.edit.Dirty)
	a.lspTouch(doc.Path)
}

func hasEarlierDirtyLine(dirty map[int]bool, line int) bool {
	for d := range dirty {
		if d < line {
			return true
		}
	}
	return false
}

func patchWrapPlanLines(doc *fileDoc, plan *wrapPlan, startLine, endLine int) bool {
	if plan == nil || len(plan.First) != len(doc.Lines)+1 || startLine < 0 || endLine > len(doc.Lines) || startLine >= endLine {
		return false
	}
	if len(doc.Folded) > 0 && plan.fold != doc.foldMask() {
		return false
	}

	plainOnly := len(doc.Tokens) == 0 && len(doc.Lines) > 0
	var plainSeg [1]segment
	plainSeg[0].Class = classPlain

	var tmp wrapPlan
	for line := startLine; line < endLine; line++ {
		if plan.fold != nil && line < len(plan.fold.mask) && plan.fold.mask[line] {
			continue
		}
		if plainOnly {
			plainSeg[0].Text = doc.Lines[line]
			tmp.wrapLine(line, plainSeg[:], plan.Cols)
		} else {
			tmp.wrapLine(line, doc.Tokens[line], plan.Cols)
		}
	}

	oldStart := plan.First[startLine]
	oldEnd := plan.First[endLine]
	origRows := len(plan.Rows)
	oldCount := oldEnd - oldStart
	newCount := len(tmp.Rows)
	delta := newCount - oldCount

	if delta < 0 {
		copy(plan.Rows[oldStart+newCount:], plan.Rows[oldEnd:])
		plan.Rows = plan.Rows[:origRows+delta]
		if len(plan.arena.offsets) == origRows && len(plan.arena.lengths) == origRows {
			copy(plan.arena.offsets[oldStart+newCount:], plan.arena.offsets[oldEnd:])
			plan.arena.offsets = plan.arena.offsets[:origRows+delta]
			copy(plan.arena.lengths[oldStart+newCount:], plan.arena.lengths[oldEnd:])
			plan.arena.lengths = plan.arena.lengths[:origRows+delta]
		}
	} else if delta > 0 {
		plan.Rows = append(plan.Rows, make([]codeRow, delta)...)
		copy(plan.Rows[oldStart+newCount:], plan.Rows[oldEnd:origRows])
		if len(plan.arena.offsets) == origRows && len(plan.arena.lengths) == origRows {
			plan.arena.offsets = append(plan.arena.offsets, make([]int, delta)...)
			copy(plan.arena.offsets[oldStart+newCount:], plan.arena.offsets[oldEnd:origRows])
			plan.arena.lengths = append(plan.arena.lengths, make([]int, delta)...)
			copy(plan.arena.lengths[oldStart+newCount:], plan.arena.lengths[oldEnd:origRows])
		}
	}

	copy(plan.Rows[oldStart:oldStart+newCount], tmp.Rows)
	if len(plan.arena.offsets) == len(plan.Rows) && len(plan.arena.lengths) == len(plan.Rows) && len(tmp.arena.offsets) == newCount {
		copy(plan.arena.offsets[oldStart:oldStart+newCount], tmp.arena.offsets)
		copy(plan.arena.lengths[oldStart:oldStart+newCount], tmp.arena.lengths)
	}

	if endLine-startLine > 1 {
		rowIdx := 0
		for line := startLine + 1; line < endLine; line++ {
			for rowIdx < len(tmp.Rows) && tmp.Rows[rowIdx].Line < line {
				rowIdx++
			}
			plan.First[line] = oldStart + rowIdx
		}
	}
	if delta != 0 {
		for i := endLine; i < len(plan.First); i++ {
			plan.First[i] += delta
		}
	}

	return true
}

// saveEdit writes the live buffer to the workspace.
func (a *App) saveEdit() {
	if a.edit == nil {
		return
	}

	path := a.edit.Path
	if a.externalBlocksSave(path) {
		return
	}

	_ = a.edit.LinesSlice()
	beforeSave := a.edit.Text()
	a.trimEditForSave(path)
	beforeFormat := a.edit.Text()
	a.formatEditForSave(path)
	a.rebaseUndo(beforeSave)
	source := "save"
	if a.edit.Text() != beforeFormat {
		source = "format"
	}
	data := a.edit.Save()

	if err := a.saveEditorRevision(path, data, source); err != nil {
		a.showToast("error", "Save failed", err.Error())
		a.refresh()

		return
	}

	a.rebaseDisk(path, data)
	a.edit.MarkSaved()
	a.setDirty(path, false)
	a.docs[path] = a.ws.openDoc(path)
	a.commitEditBuffer()
	a.cancelAutoSave()
	// A save moves the file's mtime, so the cached blame lines are stale:
	// drop them and let the next frame re-request the new stat key.
	a.invalidateBlame(path)
	a.showToast("success", "File saved", path)
	a.checkpointUndo(path) // after the toast, so its warning is not replaced
	a.refresh()
}

// dirtyCount is the number of files with unsaved edits.
func (a *App) dirtyCount() int {
	n := 0

	for _, dirty := range a.dirty {
		if dirty {
			n++
		}
	}

	return n
}

// docRawEditText reconstructs the LF-normalized unexpanded edit buffer text
// from a folded document, restoring tab characters recorded in doc.Tabs.
func docRawEditText(doc *fileDoc) string {
	if doc == nil || len(doc.Lines) == 0 {
		return ""
	}

	if len(doc.Tabs) == 0 {
		return edit.JoinLines(doc.Lines)
	}

	raw := make([]string, len(doc.Lines))
	for i, line := range doc.Lines {
		raw[i] = collapseTabs(line, doc.Tabs[i])
	}

	return edit.JoinLines(raw)
}

// collapseTabs reverses expandTabs for a single line using the sorted display
// column starts recorded by tabStartsOf.
func collapseTabs(expanded string, starts []int) string {
	if len(starts) == 0 {
		return expanded
	}

	runes := []rune(expanded)
	var b strings.Builder
	b.Grow(len(expanded))

	si := 0
	for i := 0; i < len(runes); {
		if si < len(starts) && i == starts[si] && i+tabWidth <= len(runes) && allSpaces(runes[i:i+tabWidth]) {
			b.WriteByte('\t')
			i += tabWidth
			si++

			continue
		}

		for si < len(starts) && starts[si] <= i {
			si++
		}

		b.WriteRune(runes[i])
		i++
	}

	return b.String()
}

func allSpaces(runes []rune) bool {
	for _, r := range runes {
		if r != ' ' {
			return false
		}
	}

	return true
}
