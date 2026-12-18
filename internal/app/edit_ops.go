package app

import (
	"strings"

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
	raw, err := diskRaw, diskErr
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
			a.edit.Original = edit.NewBuffer(doc.Path, diskRaw).Original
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

	runes := []rune(a.edit.Text())
	offset := 0

	for i := 0; i < line; i++ {
		next := offset
		for next < len(runes) && runes[next] != '\n' {
			next++
		}

		if next >= len(runes) {
			break
		}

		offset = next + 1
	}

	rawLine := lineTextAt(a.edit.Text(), line)
	rawCol := rawColumnAt(rawLine, max(0, displayCol))
	if rawCol > len([]rune(rawLine)) {
		rawCol = len([]rune(rawLine))
	}

	lineStart := offset
	consumed := 0
	for lineStart+consumed < len(runes) && consumed < rawCol && runes[lineStart+consumed] != '\n' {
		consumed++
	}
	offset = lineStart + consumed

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

	text := a.edit.Text()
	editLines := a.edit.LinesSlice()
	lines := make([]string, len(editLines))

	for i, line := range editLines {
		lines[i] = expandTabs(strings.TrimSuffix(line, "\r"))
	}

	doc.Lines = lines
	doc.Tabs = tabMapOf(editLines)
	doc.Tokens = doc.tokenizeLines(lines)
	doc.Outline = outline(doc.Lang, lines)
	doc.ByteSize = int64(len(text))
	doc.Truncated = len(lines) > maxFileLines
	doc.Preview = nil
	doc.PreviewLine = nil
	doc.Wrap = nil
	a.setDirty(doc.Path, a.edit.Dirty)
	a.lspTouch(doc.Path)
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
	a.trimEditForSave(path)
	a.formatEditForSave(path)
	data := a.edit.Save()

	if err := a.ws.writeFile(path, data); err != nil {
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
