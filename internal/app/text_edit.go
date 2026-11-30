package app

import (
	"context"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

const (
	editUndoLimit = 100
	editPageLines = 20
)

// editRecord is one undo or redo step. Resolved records hold only the small
// edit.Edit that moves the current text to the target text, so history costs
// the size of the changes rather than a copy of the buffer per step. The
// newest undo record is "open": the change it will describe has not been
// resolved yet, so it holds the before text until the next pushUndo (or an
// undo) diffs it against the buffer.
type editRecord struct {
	Apply  edit.Edit // applied to the text current at pop time
	Caret  int       // caret to restore
	Anchor int
	open   bool
	before string // valid while open
}

// resolve turns an open record into an Edit against cur, the text after the
// change it covers.
func (r *editRecord) resolve(cur string) {
	if !r.open {
		return
	}

	if e, ok := edit.Diff(r.before, cur); ok {
		r.Apply = e.Invert(r.before)
	} else {
		r.Apply = edit.Edit{}
	}

	r.open, r.before = false, ""
}

// onType inserts printable text at the edit caret.
func (a *App) onType(ctx context.Context, text string) error {
	if a.settingsOpen || a.menuOpen || text == "" {
		return nil
	}

	// The shell receives the raw text; tabs and newlines must not become
	// editor indentation.
	if a.terminalOwnsKeys() {
		a.writeTerminal([]byte(text))

		return nil
	}

	if !a.editing || a.edit == nil {
		return nil
	}

	// The goto and symbol overlays open while editing; the binder owns
	// their field text, so typed characters must not reach the buffer.
	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", tabSpaces)

	a.lspCommitBefore(text)

	if handled, err := a.autoPairType(ctx, text); handled || err != nil {
		if err == nil {
			// Auto-paired brackets skip lspTyped but still trigger signature help.
			a.signatureTyped(text)
		}

		return err
	}

	if err := a.insertEditText(ctx, text); err != nil {
		return err
	}

	a.lspTyped(text)

	return nil
}

// onBackspace deletes the selection or the rune before the caret.
func (a *App) onBackspace(ctx context.Context) error {
	if a.settingsOpen {
		return nil
	}

	if a.terminalOwnsKeys() {
		a.writeTerminal([]byte{0x7f})

		return nil
	}

	if !a.editing || a.edit == nil {
		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	text, start, end := a.editSelection()
	if start == end {
		if from, to, ok := pairBackspaceSpan([]rune(text), start); ok {
			return a.replaceEditRange(ctx, text, from, to, "")
		}
	}

	if start == end && start > 0 {
		start--
	}

	return a.replaceEditRange(ctx, text, start, end, "")
}

// onDeleteWord deletes the word behind the caret.
func (a *App) onDeleteWord(ctx context.Context) error {
	if a.settingsOpen {
		return nil
	}

	if a.terminalOwnsKeys() {
		a.writeTerminal([]byte{0x17})

		return nil
	}

	if !a.editing || a.edit == nil {
		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	text, start, end := a.editSelection()
	if start == end {
		start = wordLeft([]rune(text), start)
	}

	return a.replaceEditRange(ctx, text, start, end, "")
}

// onCopy returns the selected edit text.
func (a *App) onCopy(context.Context) (string, bool, error) {
	if a.terminalOwnsKeys() {
		// Ctrl+C interrupts the shell. The window's copy chord must not also
		// put the screen on the clipboard; Ctrl+Shift+C does that instead.
		if a.ctrl && !a.shift {
			return "", false, nil
		}

		return terminalCopyText(a.view.Terminal), true, nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return "", false, nil
	}

	text, start, end := a.editSelection()
	if start == end {
		return "", false, nil
	}

	return string([]rune(text)[start:end]), true, nil
}

// onCut returns and removes the selected edit text.
func (a *App) onCut(ctx context.Context) (string, bool, error) {
	if a.terminalOwnsKeys() {
		return "", false, nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return "", false, nil
	}

	if a.gotoOverlayCapturesKeys() {
		return "", false, nil
	}

	text, start, end := a.editSelection()
	if start == end {
		return "", false, nil
	}

	out := string([]rune(text)[start:end])

	if err := a.replaceEditRange(ctx, text, start, end, ""); err != nil {
		return "", false, err
	}

	return out, true, nil
}

// onPaste inserts clipboard text at the caret. Outside the editor it pastes
// files into the explorer through the shared Ctrl+V helper, so the chord and
// the menu row behave the same way.
func (a *App) onPaste(ctx context.Context, text string) error {
	if a.settingsOpen || text == "" {
		return nil
	}

	if a.terminalOwnsKeys() {
		a.pasteTerminal(text)

		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	if a.editing && a.edit != nil {
		return a.onType(ctx, text)
	}

	if a.editing {
		return nil
	}

	// Explorer paste shares the Ctrl+V helper. Overlays and text fields keep
	// the event.
	if !a.pasteTargetReady() {
		return nil
	}

	return a.pasteClipboardText(ctx, text)
}

// onSelectAll selects the whole edit buffer.
func (a *App) onSelectAll(ctx context.Context) error {
	if a.terminalOwnsKeys() {
		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return nil
	}

	a.editAnchor = 0
	a.editCaret = utf8.RuneCountInString(a.edit.Text())
	a.refresh()

	return a.page.Redraw(ctx)
}

// onUndo restores the previous snapshot, or the last reverted hunk when the
// editor is closed. Hunk undo lives on its own stack so text and hunk
// histories never clobber each other.
func (a *App) onUndo(ctx context.Context) error {
	if a.terminalOwnsKeys() {
		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	if !a.editing && a.composerFocused() {
		return a.stepOpenCodeComposer(ctx, true)
	}

	if a.editing {
		if len(a.editUndo) == 0 {
			return nil
		}

		last, target := a.popUndo()
		a.pushRedo(target)
		a.restoreEdit(target, last.Caret, last.Anchor)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.confirmOpen || a.settingsOpen || a.paletteOpen || a.branchOpen || a.searchOpen || a.textFieldHasFocus() {
		return nil
	}

	if !a.canUndoRevert() {
		return nil
	}

	return a.undoRevertHunk(ctx)
}

// onRedo restores a snapshot taken by Undo, or re-applies an undone hunk
// revert when the editor is closed.
func (a *App) onRedo(ctx context.Context) error {
	if a.terminalOwnsKeys() {
		return nil
	}

	if a.gotoOverlayCapturesKeys() {
		return nil
	}

	if !a.editing && a.composerFocused() {
		return a.stepOpenCodeComposer(ctx, false)
	}

	if a.editing {
		if len(a.editRedo) == 0 {
			return nil
		}

		next := a.editRedo[len(a.editRedo)-1]
		a.editRedo = a.editRedo[:len(a.editRedo)-1]
		target := next.Apply.Apply(a.edit.Text())
		a.pushUndo()
		a.restoreEdit(target, next.Caret, next.Anchor)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.confirmOpen || a.settingsOpen || a.paletteOpen || a.branchOpen || a.searchOpen || a.textFieldHasFocus() {
		return nil
	}

	if !a.canRedoRevert() {
		return nil
	}

	return a.redoRevertHunk(ctx)
}

// isWordKey reports whether key is one of the Ctrl word chords handled in
// editKey: Ctrl+Left and Ctrl+Right move, Ctrl+Delete deletes forward.
func isWordKey(key string) bool {
	return key == "arrowleft" || key == "arrowright" || key == "delete"
}

// editKey handles caret movement and edit-only keys. Printable text arrives in
// onType, so an untouched key returns nil.
func (a *App) editKey(ctx context.Context, key string) error {
	if a.settingsOpen || !a.editing || a.edit == nil {
		return nil
	}

	// Line operations (move, duplicate, delete, join) honor rebinding.
	if handled, err := a.lineOpKey(ctx, key); handled || err != nil {
		return err
	}

	if handled, err := a.foldKey(ctx, key); handled || err != nil {
		return err
	}

	if a.ctrl && !isWordKey(key) {
		// Rebound chords fire here too: the allows gates below kill the
		// defaults they replace, and the dispatcher runs the replacement
		// (unreachable past this branch in onKeyDown). Plain typing never
		// reaches this branch (it arrives via onType), so buffer text and
		// the window copy/paste/undo chords stay safe.
		if handled, err := a.dispatchCustomKeymap(ctx, key); handled || err != nil {
			return err
		}

		switch key {
		case "s":
			a.saveEdit()

			return a.page.Redraw(ctx)
		case "f":
			// Ctrl+F opens the find bar from edit mode, and Ctrl+Shift+F
			// the workspace search. The bar lives in the token-view
			// crumbs, so the buffer folds first (dirty text is kept) and
			// the bar becomes visible.
			if a.shift {
				if !a.keymapAllows("workspace-search", key) {
					return nil
				}

				a.finishEdit()

				return a.openWorkspaceSearch(ctx)
			}

			if !a.keymapAllows("find-in-file", key) {
				return nil
			}

			a.finishEdit()

			return a.openFind(ctx)
		case "g":
			// Ctrl+G opens the go-to-line overlay, in or out of edit mode.
			// Key recon: the window sends "g" with the ctrl flag tracked
			// from the separate control key event.
			return a.openGotoPalette(ctx)
		case "h":
			// Ctrl+H opens the replace bar from edit mode, and
			// Ctrl+Shift+H the workspace replace. The selection seeds the
			// query before the fold, like the token-view path.
			if a.shift {
				if !a.keymapAllows("workspace-replace", key) {
					return nil
				}

				a.finishEdit()

				return a.openWorkspaceReplace(ctx)
			}

			if !a.keymapAllows("replace-in-file", key) {
				return nil
			}

			if strings.TrimSpace(a.findQuery) == "" {
				if seed, ok := a.replaceSeedQuery(); ok {
					a.findQuery = clampFieldLen(seed)
					a.page.Form().SetFormValue("find", a.findQuery)
				}
			}

			a.finishEdit()

			return a.openReplace(ctx)
		case "o":
			// Ctrl+Shift+O opens the file-scoped symbol overlay. A plain
			// Ctrl+O keeps its old no-op.
			if a.shift {
				return a.openSymbolPalette(ctx)
			}

			return nil
		case "m":
			// Ctrl+M jumps to the matching bracket; Ctrl+Shift+M selects
			// to it. Brackets inside strings and comments are skipped.
			return a.jumpToBracket(ctx, a.shift)
		case "d":
			// Ctrl+D jumps to the definition under the caret. The allows
			// gate kills the chord when the action is rebound; the
			// dispatcher below fires the replacement.
			if !a.keymapAllows("goto-definition", key) {
				return nil
			}

			return a.gotoDefinitionAtCaret(ctx)
		case "slash", "/":
			// Ctrl+/ toggles line comments. Both key names arrive
			// depending on layout and window mapping.
			return a.toggleLineComment(ctx)
		default:
			return nil
		}
	}

	text, _, _ := a.editSelection()
	runes := []rune(text)
	caret := edit.ClampPos(a.editCaret, len(runes))
	anchor := edit.ClampPos(a.editAnchor, len(runes))

	switch key {
	case "arrowleft":
		if a.ctrl {
			caret = wordLeft(runes, caret)
		} else {
			caret = max(0, caret-1)
		}
	case "arrowright":
		if a.ctrl {
			caret = wordRight(runes, caret)
		} else {
			caret = min(len(runes), caret+1)
		}
	case "arrowup":
		caret = a.editMoveVertical(runes, caret, -1)
	case "arrowdown":
		caret = a.editMoveVertical(runes, caret, 1)
	case "home":
		caret = lineStart(runes, caret)
	case "end":
		caret = lineEnd(runes, caret)
	case "pageup":
		caret = editMoveLines(runes, caret, -editPageLines)
	case "pagedown":
		caret = editMoveLines(runes, caret, editPageLines)
	case "delete":
		if caret == anchor && caret < len(runes) {
			if a.ctrl {
				return a.replaceEditRange(ctx, text, caret, wordRight(runes, caret), "")
			}

			return a.replaceEditRange(ctx, text, caret, caret+1, "")
		}

		return a.replaceEditRange(ctx, text, min(anchor, caret), max(anchor, caret), "")
	case "tab":
		// Tab indents (Shift+Tab outdents) while editing, but never steals
		// focus from an overlay input, the terminal, or a form field: those
		// keep Tab for navigation. Key recon: "tab" with the shift flag.
		// onType's tab expansion stays as the fallback for windows that
		// deliver Tab as text instead of a key.
		focus := ""
		if a.page != nil {
			focus = a.page.Form().FocusID()
		}

		if a.gotoOverlayCapturesKeys() || a.terminalOwnsKeys() || (focus != "" && focus != "editor" && focus != "edit-surface") {
			return nil
		}

		if !a.shift && a.snippetTab() {
			return a.page.Redraw(ctx)
		}

		return a.indentSelection(ctx, a.shift)
	case "escape":
		// An open goto/symbol overlay closes first; otherwise Esc leaves
		// edit mode as before.
		if a.gotoOverlayCapturesKeys() {
			return a.closePalette(ctx)
		}

		a.finishEdit()
		a.refresh()

		return a.page.Redraw(ctx)
	default:
		return nil
	}

	if !a.shift {
		anchor = caret
	}

	// A caret move drops the bracket-match flash.
	a.clearBracket()
	a.editCaret, a.editAnchor = caret, anchor
	a.ensureEditCaretVisible()
	a.refresh()

	return a.page.Redraw(ctx)
}

// insertEditText replaces the selection with text and moves the caret.
func (a *App) insertEditText(ctx context.Context, insert string) error {
	text, start, end := a.editSelection()

	return a.replaceEditRange(ctx, text, start, end, insert)
}

// replaceEditRange applies one text change, records undo, and redraws.
func (a *App) replaceEditRange(ctx context.Context, text string, start, end int, insert string) error {
	runes := []rune(text)
	start = edit.ClampPos(start, len(runes))
	end = edit.ClampPos(end, len(runes))
	if start > end {
		start, end = end, start
	}

	// One undo record per run of typing or deleting, not per character.
	join, kind := a.joinsEditRun(start, end, insert)
	if !join {
		a.pushUndo()
	}
	a.editRedo = nil
	a.clearBracket()

	next := make([]rune, 0, len(runes)-(end-start)+len([]rune(insert)))
	next = append(next, runes[:start]...)
	next = append(next, []rune(insert)...)
	next = append(next, runes[end:]...)

	// Typing auto-pins the file so a dirty preview survives.
	if a.edit != nil {
		a.autoPinForEdit(a.edit.Path)
	}
	a.edit.SetText(string(next))
	a.setDirty(a.edit.Path, a.edit.Dirty)
	a.editCaret = start + utf8.RuneCountInString(insert)
	a.editAnchor = a.editCaret
	a.noteEditRun(kind, insert)
	line, _ := a.editDisplayLineCol()
	if doc := a.docs[a.edit.Path]; doc != nil && doc.Syntax != nil {
		doc.Syntax.markDirty(line)
	}
	a.commitEditBuffer()
	a.ensureEditCaretVisible()
	a.scheduleAutoSave()
	a.refresh()

	return a.page.Redraw(ctx)
}

// editSelection returns the buffer text and the ordered selection offsets.
func (a *App) editSelection() (string, int, int) {
	if a.edit == nil {
		return "", 0, 0
	}

	text := a.edit.Text()
	n := utf8.RuneCountInString(text)
	anchor := edit.ClampPos(a.editAnchor, n)
	caret := edit.ClampPos(a.editCaret, n)

	if anchor > caret {
		anchor, caret = caret, anchor
	}

	return text, anchor, caret
}

// pushUndo records the current text before a change. The previous open
// record is resolved first against the text it produced.
func (a *App) pushUndo() {
	if a.edit == nil {
		return
	}

	a.resetEditRun()

	cur := a.edit.Text()
	if n := len(a.editUndo); n > 0 {
		a.editUndo[n-1].resolve(cur)
	}

	a.editUndo = append(a.editUndo, editRecord{open: true, before: cur, Caret: a.editCaret, Anchor: a.editAnchor})
	if len(a.editUndo) > editUndoLimit {
		a.editUndo = a.editUndo[1:]
	}
}

// popUndo removes the newest undo record and returns the text it restores.
func (a *App) popUndo() (editRecord, string) {
	n := len(a.editUndo)
	rec := a.editUndo[n-1]
	a.editUndo = a.editUndo[:n-1]

	cur := a.edit.Text()
	if rec.open {
		rec.resolve(cur)
	}

	return rec, rec.Apply.Apply(cur)
}

// pushRedo records how to get back from target (the text an undo is about to
// restore) to the current text.
func (a *App) pushRedo(target string) {
	if a.edit == nil {
		return
	}

	rec := editRecord{Caret: a.editCaret, Anchor: a.editAnchor}
	if e, ok := edit.Diff(target, a.edit.Text()); ok {
		rec.Apply = e
	}

	a.editRedo = append(a.editRedo, rec)
	if len(a.editRedo) > editUndoLimit {
		a.editRedo = a.editRedo[1:]
	}
}

// restoreEdit installs text and carets without adding a new undo point.
func (a *App) restoreEdit(text string, caret, anchor int) {
	if a.edit == nil {
		return
	}

	a.resetEditRun()

	a.edit.SetText(text)
	a.setDirty(a.edit.Path, a.edit.Dirty)
	a.editCaret = caret
	a.editAnchor = anchor
	a.commitEditBuffer()
	a.scheduleAutoSave()
}

// ensureEditCaretVisible scrolls the page so the caret's visual row is inside
// the editor body.
func (a *App) ensureEditCaretVisible() {
	doc := a.groupDoc(0)
	if doc == nil || !a.editing {
		return
	}

	line, col := a.editDisplayLineCol()
	row := line
	doc.revealLine(line)
	if plan := a.rowPlan(doc, 0); plan != nil {
		row = caretVisualRow(plan.Rows, line, col)
	}

	top := a.scrollY / a.zx(rowH)
	visible := a.bodyHeight() / a.zx(rowH)
	if visible < 1 {
		visible = 1
	}

	switch {
	case row < top:
		a.scrollTo(row * a.zx(rowH))
	case row >= top+visible:
		a.scrollTo((row - visible + 1) * a.zx(rowH))
	}
}

// editDisplayLineCol returns the caret line and display column, with tabs
// expanded the same way the code view expands them.
func (a *App) editDisplayLineCol() (int, int) {
	if a.edit == nil {
		return 0, 0
	}

	text := a.edit.Text()
	line, col := offsetLineCol(text, a.editCaret)
	raw := []rune(lineTextAt(text, line))
	if col > len(raw) {
		col = len(raw)
	}

	return line, utf8.RuneCountInString(expandTabs(string(raw[:col])))
}

// decorateEditRows marks the caret and selection on the visible rows.
func (a *App) decorateEditRows(rows []codeRow) {
	if !a.editing || a.edit == nil || len(rows) == 0 {
		return
	}

	text := a.edit.Text()
	caretLine, caretCol := a.editDisplayLineCol()
	caretStart := 0
	if doc := a.groupDoc(0); doc != nil {
		if plan := a.rowPlan(doc, 0); plan != nil {
			rows := plan.Rows
			if len(rows) > 0 {
				caretStart = rows[caretVisualRow(rows, caretLine, caretCol)].Start
			}
		}
	}
	selStart, selEnd := a.editAnchor, a.editCaret
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}

	startLine, startCol := offsetLineCol(text, selStart)
	endLine, endCol := offsetLineCol(text, selEnd)

	// Map the raw selection columns to display columns for the line they sit
	// on. The prefix is expanded because the code view prints no tabs.
	startCol = displayColumn(text, startLine, startCol)
	endCol = displayColumn(text, endLine, endCol)

	for i := range rows {
		row := &rows[i]
		length := segmentRuneLen(row.Segments)

		if row.Line == caretLine && row.Start == caretStart && caretCol >= row.Start && caretCol <= row.Start+length {
			row.Caret = true
			row.CaretLeft = int(float64(caretCol-row.Start) * a.zf(codeCellW))
			if !a.wrapForGroup(0) && a.scrollX > 0 {
				row.CaretLeft -= a.scrollX
			}
		}

		if selStart == selEnd || row.Line < startLine || row.Line > endLine {
			continue
		}

		from, to := 0, row.Start+length
		if row.Line == startLine {
			from = max(from, startCol)
		}

		if row.Line == endLine {
			to = min(to, endCol)
		}

		from = max(from, row.Start)
		to = min(to, row.Start+length)
		lineLength := utf8.RuneCountInString(expandTabs(lineTextAt(text, row.Line)))
		newline := row.Line < endLine && row.Start+length >= lineLength
		if from >= to && !newline {
			continue
		}

		left, width := selectionSpan(from, to, row.Start, newline, a.zf(codeCellW))
		row.Selection = true
		row.SelectionLeft = left
		row.SelectionWidth = width
		if !a.wrapForGroup(0) {
			row.SelectionLeft -= a.scrollX
		}
	}
}

// selectionSpan is the highlight box for one visual row. The right edge is
// the ceiling of the cell grid, so the last selected glyph stays inside the
// box when the cell width is not a whole pixel.
func selectionSpan(from, to, rowStart int, newline bool, cellW float64) (int, int) {
	cols := to - rowStart
	if newline {
		cols++
	}

	if cols < 0 {
		cols = 0
	}

	left := int(math.Floor(float64(from-rowStart) * cellW))
	right := int(math.Ceil(float64(cols) * cellW))
	if right < left {
		right = left
	}

	return left, right - left
}

// caretVisualRow finds the wrapped visual row that owns a line and column.
func caretVisualRow(rows []codeRow, line, col int) int {
	match := -1
	for i := range rows {
		row := rows[i]
		length := segmentRuneLen(row.Segments)
		if row.Line != line {
			continue
		}

		if col >= row.Start && col <= row.Start+length {
			match = i
		}
	}
	if match >= 0 {
		return match
	}

	return max(0, min(line, len(rows)-1))
}

func segmentRuneLen(segs []segment) int {
	n := 0

	for _, seg := range segs {
		n += utf8.RuneCountInString(seg.Text)
	}

	return n
}

func displayColumn(text string, line, col int) int {
	raw := []rune(lineTextAt(text, line))
	if col > len(raw) {
		col = len(raw)
	}

	return utf8.RuneCountInString(expandTabs(string(raw[:col])))
}

func lineTextAt(text string, line int) string {
	lines := strings.Split(text, "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}

	return lines[line]
}

// offsetLineCol turns a rune offset into a zero-based line and column.
func offsetLineCol(text string, offset int) (int, int) {
	runes := []rune(text)
	offset = edit.ClampPos(offset, len(runes))
	line, col := 0, 0

	for _, r := range runes[:offset] {
		if r == '\n' {
			line++
			col = 0

			continue
		}

		col++
	}

	return line, col
}

// editMoveVertical follows visual rows when the editor wraps lines.
func (a *App) editMoveVertical(runes []rune, caret, delta int) int {
	plan := a.rowPlan(a.groupDoc(0), 0)
	if plan == nil {
		return editMoveLine(runes, caret, delta)
	}
	rows := plan.Rows
	if len(rows) == 0 {
		return caret
	}
	line, col := a.editDisplayLineCol()
	current := caretVisualRow(rows, line, col)
	next := current + delta
	if next < 0 || next >= len(rows) {
		return caret
	}
	row := rows[next]
	display := min(row.Start+col-rows[current].Start, row.Start+segmentRuneLen(row.Segments))
	text := string(runes)
	rawCol := rawColumnAt(lineTextAt(text, row.Line), display)
	return edit.OffsetAtPoint(edit.SelectionLines(text), row.Line, rawCol)
}

// editMoveLine keeps the raw column while moving one source line.
func editMoveLine(runes []rune, caret, delta int) int {
	line, col := offsetLineCol(string(runes), caret)
	lines := edit.SelectionLines(string(runes))
	line += delta
	if line < 0 || line >= len(lines) {
		return caret
	}

	return edit.OffsetAtPoint(lines, line, col)
}

func editMoveLines(runes []rune, caret, delta int) int {
	for range absInt(delta) {
		next := editMoveLine(runes, caret, signInt(delta))
		if next == caret {
			return caret
		}

		caret = next
	}

	return caret
}

func lineStart(runes []rune, caret int) int {
	for i := caret - 1; i >= 0; i-- {
		if runes[i] == '\n' {
			return i + 1
		}
	}

	return 0
}

func lineEnd(runes []rune, caret int) int {
	for i := caret; i < len(runes); i++ {
		if runes[i] == '\n' {
			return i
		}
	}

	return len(runes)
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}

	return n
}

func signInt(n int) int {
	if n < 0 {
		return -1
	}

	return 1
}
