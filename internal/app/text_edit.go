package app

import (
	"context"
	"math"
	"slices"
	"sort"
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
	Apply    edit.Edit // applied to the text current at pop time
	Caret    int       // caret to restore
	Anchor   int
	Cursors  edit.CursorSet // non-empty when multi-cursor was active
	open     bool
	invValid bool
	before   string      // valid while open && !invValid
	Format   *fileFormat // encoding and line ending to install on apply
}

type fileFormat struct{ enc, eol string }

// swapFormat installs f on the edited file and returns what it replaced.
func (a *App) swapFormat(f *fileFormat) *fileFormat {
	if f == nil || a.edit == nil {
		return nil
	}
	meta := a.ws.ByPath[a.edit.Path]
	if meta == nil {
		return nil
	}
	prev := &fileFormat{meta.Encoding, meta.EOL}
	meta.Encoding, meta.EOL = f.enc, f.eol
	if doc := a.docs[a.edit.Path]; doc != nil {
		doc.Encoding, doc.EOL = f.enc, f.eol
	}
	return prev
}

// resolve turns an open record into an Edit against cur, the text after the
// change it covers.
func (r *editRecord) resolve(cur string) {
	if !r.open {
		return
	}
	if r.invValid {
		r.open, r.before = false, ""

		return
	}

	if e, ok := edit.Diff(r.before, cur); ok {
		r.Apply = e.Invert(r.before)
	} else {
		r.Apply = edit.Edit{}
	}

	r.open, r.before = false, ""
}

// fieldOwnsKeys reports whether a text field or a modal overlay has the
// keyboard. Nothing typed then may change the edit buffer or its selection.
func (a *App) fieldOwnsKeys() bool {
	return a.paletteOpen || a.searchOpen || a.confirmOpen || a.commitDialogOpen || a.textFieldHasFocus()
}

// onType inserts printable text at the edit caret.
func (a *App) onType(ctx context.Context, text string) error {
	if a.settingsOpen || a.menuOpen || a.graphShowing() || text == "" {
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

	if a.fieldOwnsKeys() {
		return nil
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", tabSpaces)

	a.lspCommitBefore(text)

	if a.hasMultiCursor() {
		if err := a.insertMultiEditText(ctx, text); err != nil {
			return err
		}

		a.lspTyped(text)

		return nil
	}

	if mayAutoPair(text) {
		if handled, err := a.autoPairType(ctx, text); handled || err != nil {
			if err == nil {
				// Auto-paired brackets skip lspTyped but still trigger signature help.
				a.signatureTyped(text)
			}

			return err
		}
	}

	if err := a.insertEditText(ctx, text); err != nil {
		return err
	}

	a.lspTyped(text)

	return nil
}

// onBackspace deletes the selection or the rune before the caret.
func (a *App) onBackspace(ctx context.Context) error {
	if a.graphShowing() {
		return nil
	}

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

	if a.fieldOwnsKeys() {
		return nil
	}

	if a.hasMultiCursor() {
		runes := []rune(a.edit.Text())

		return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
			start, end := sel.Range(len(runes))
			if start == end {
				if from, to, ok := pairBackspaceSpan(runes, start); ok {
					return edit.Edit{Start: from, End: to}
				}
				if start > 0 {
					start--
				}
			}

			return edit.Edit{Start: start, End: end}
		})
	}

	start, end := a.editSelectionRange()
	if start == end && start > 0 {
		if from, to, ok := pairBackspaceSpanInText(a.edit.Text(), start); ok {
			return a.applyEditRange(ctx, from, to, "")
		}
		start--
	}

	return a.applyEditRange(ctx, start, end, "")
}

// onDeleteWord deletes the word behind the caret.
func (a *App) onDeleteWord(ctx context.Context) error {
	if a.graphShowing() {
		return nil
	}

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

	if a.fieldOwnsKeys() {
		return nil
	}

	if a.hasMultiCursor() {
		runes := []rune(a.edit.Text())

		return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
			start, end := sel.Range(len(runes))
			if start == end {
				start = wordLeft(runes, start)
			}

			return edit.Edit{Start: start, End: end}
		})
	}

	start, end := a.editSelectionRange()
	if start == end {
		start = wordLeft([]rune(a.edit.Text()), start)
	}

	return a.applyEditRange(ctx, start, end, "")
}

// onCopy returns the selected edit text.
func (a *App) onCopy(context.Context) (string, bool, error) {
	if a.terminalOwnsKeys() {
		// Ctrl+C interrupts the shell. The window's copy chord must not also
		// put the screen on the clipboard; Ctrl+Shift+C does that instead.
		if a.ctrl && !a.shift && a.termSel.text == "" {
			return "", false, nil
		}

		return a.terminalClipboardText(), true, nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return "", false, nil
	}

	if a.hasMultiCursor() {
		return a.multiCopyText()
	}

	start, end := a.editSelectionRange()
	if start == end {
		return "", false, nil
	}

	return sliceRuneRange(a.edit.Text(), start, end), true, nil
}

// onCut returns and removes the selected edit text.
func (a *App) onCut(ctx context.Context) (string, bool, error) {
	if a.graphShowing() {
		return "", false, nil
	}

	if a.terminalOwnsKeys() {
		return "", false, nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return "", false, nil
	}

	if a.fieldOwnsKeys() {
		return "", false, nil
	}

	if a.hasMultiCursor() {
		out, ok, err := a.multiCopyText()
		if err != nil || !ok {
			return out, ok, err
		}

		n := a.edit.RuneLen()
		if err := a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
			start, end := sel.Range(n)

			return edit.Edit{Start: start, End: end}
		}); err != nil {
			return "", false, err
		}

		return out, true, nil
	}

	start, end := a.editSelectionRange()
	if start == end {
		return "", false, nil
	}

	out := sliceRuneRange(a.edit.Text(), start, end)

	if err := a.applyEditRange(ctx, start, end, ""); err != nil {
		return "", false, err
	}

	return out, true, nil
}

// onPaste inserts clipboard text at the caret. Outside the editor it pastes
// files into the explorer through the shared Ctrl+V helper, so the chord and
// the menu row behave the same way.
func (a *App) onPaste(ctx context.Context, text string) error {
	if a.graphShowing() {
		return nil
	}

	if a.settingsOpen || text == "" {
		return nil
	}

	if a.terminalOwnsKeys() {
		a.pasteTerminal(text)

		return nil
	}

	if a.editing && a.fieldOwnsKeys() {
		return nil
	}

	if a.editing && a.edit != nil {
		if a.hasMultiCursor() {
			return a.pasteMultiCursor(ctx, text)
		}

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

	if a.fieldOwnsKeys() {
		return nil
	}

	if a.settingsOpen || !a.editing || a.edit == nil {
		return nil
	}

	a.setSingleCursor(0, a.edit.RuneLen())
	a.refresh()

	return a.page.Redraw(ctx)
}

// onUndo restores the previous snapshot, or the last reverted hunk when the
// editor is closed. Hunk undo lives on its own stack so text and hunk
// histories never clobber each other.
func (a *App) onUndo(ctx context.Context) error {
	if a.graphShowing() {
		return nil
	}

	if a.terminalOwnsKeys() {
		return nil
	}

	if a.composerFocused() {
		return a.stepOpenCodeComposer(ctx, true)
	}

	if a.editing && a.fieldOwnsKeys() {
		return nil
	}

	if a.editing {
		a.waitUndoLoad()
		if len(a.editUndo) == 0 {
			return nil
		}

		last, target := a.popUndo()
		a.pushRedo(target)
		if prev := a.swapFormat(last.Format); prev != nil {
			a.editRedo[len(a.editRedo)-1].Format = prev
		}
		a.restoreEdit(target, last.Caret, last.Anchor, last.Cursors)
		a.checkpointUndoLater(a.editPath())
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
	if a.graphShowing() {
		return nil
	}

	if a.terminalOwnsKeys() {
		return nil
	}

	if a.composerFocused() {
		return a.stepOpenCodeComposer(ctx, false)
	}

	if a.editing && a.fieldOwnsKeys() {
		return nil
	}

	if a.editing {
		a.waitUndoLoad()
		if len(a.editRedo) == 0 {
			return nil
		}

		next := a.editRedo[len(a.editRedo)-1]
		a.editRedo = a.editRedo[:len(a.editRedo)-1]
		target := next.Apply.Apply(a.edit.Text())
		a.pushUndo()
		if prev := a.swapFormat(next.Format); prev != nil {
			a.editUndo[len(a.editUndo)-1].Format = prev
		}
		a.restoreEdit(target, next.Caret, next.Anchor, next.Cursors)
		a.checkpointUndoLater(a.editPath())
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

// keepsBuffer reports whether editKey's Ctrl chord on key (save, find,
// replace, go to line, symbols, quick open) leaves the text as it is.
func keepsBuffer(key string) bool {
	switch key {
	case "s", "f", "g", "h", "o", "p":
		return true
	default:
		return false
	}
}

// editKey handles caret movement and edit-only keys. Printable text arrives in
// onType, so an untouched key returns nil.
func (a *App) editKey(ctx context.Context, key string) error {
	if a.settingsOpen || !a.editing || a.edit == nil {
		return nil
	}

	// A field keeps its keys. Only chords that leave the buffer alone still
	// reach the editor.
	if a.fieldOwnsKeys() && (!a.ctrl || !keepsBuffer(key)) {
		_, err := a.dispatchOverlayAndFocusKeys(ctx, key)

		return err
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
		case "home", "end":
			// Ctrl+Home and Ctrl+End go on to the caret move below.
		case "a":
			// The window's own Ctrl+A highlights the page and never asks
			// the app, so the buffer is selected from the key.
			return a.onSelectAll(ctx)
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

			a.captureFindSelection()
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

			a.captureFindSelection()
			a.finishEdit()

			return a.openReplace(ctx)
		case "o":
			// Ctrl+Shift+O opens the file-scoped symbol overlay. A plain
			// Ctrl+O keeps its old no-op.
			if a.shift {
				return a.openSymbolPalette(ctx)
			}

			return nil
		case "p":
			// Ctrl+P opens quick open from edit mode. The palette lives in
			// the token-view chrome, so the buffer folds first (dirty text
			// kept); finishing edit also keeps the stray "p" from reaching
			// onType as inserted text.
			if !a.keymapAllows("quick-open", key) {
				return nil
			}

			a.finishEdit()

			return a.openPalette(ctx)
		case "m":
			// Ctrl+M jumps to the matching bracket; Ctrl+Shift+M selects
			// to it. Brackets inside strings and comments are skipped.
			return a.jumpToBracket(ctx, a.shift)
		case "d":
			if a.alt {
				return a.addNextOccurrence(ctx)
			}
			// Ctrl+D jumps to the definition under the caret. The allows
			// gate kills the chord when the action is rebound; the
			// dispatcher below fires the replacement.
			if !a.keymapAllows("goto-definition", key) {
				return nil
			}

			return a.gotoDefinitionAtCaret(ctx)
		case "l":
			if a.alt {
				return a.selectAllOccurrences(ctx)
			}

			return nil
		case "slash", "/":
			// Ctrl+/ toggles line comments. Both key names arrive
			// depending on layout and window mapping.
			return a.toggleLineComment(ctx)
		case "ctrl+arrowup", "arrowup":
			if a.alt {
				return a.addCursorAbove(ctx)
			}

			return nil
		case "ctrl+arrowdown", "arrowdown":
			if a.alt {
				return a.addCursorBelow(ctx)
			}

			return nil
		case "alt+arrowup":
			return a.addCursorAbove(ctx)
		case "alt+arrowdown":
			return a.addCursorBelow(ctx)
		case "alt+d":
			return a.addNextOccurrence(ctx)
		case "alt+l":
			return a.selectAllOccurrences(ctx)
		default:
			return nil
		}
	}

	if isEditMoveKey(key) {
		text := a.edit.Text()
		runes := []rune(text)
		caret := edit.ClampPos(a.editCaret, len(runes))
		anchor := edit.ClampPos(a.editAnchor, len(runes))

		if a.hasMultiCursor() {
			a.edit.BoxOrigin = nil
			nextCS := moveCursorSet(text, a.cursorSet(), key, a.ctrl, a.shift, a.editMoveVertical)
			a.clearBracket()
			a.setCursorSet(nextCS)
			a.ensureEditCaretVisible()
			a.refresh()

			return a.page.Redraw(ctx)
		}

		caret = moveEditCaret(runes, caret, key, a.ctrl, a.editMoveVertical)
		if !a.shift {
			anchor = caret
		}

		// A caret move drops the bracket-match flash.
		a.clearBracket()
		a.setSingleCursor(anchor, caret)
		a.ensureEditCaretVisible()
		a.refresh()

		return a.page.Redraw(ctx)
	}

	switch key {
	case "delete":
		n := a.edit.RuneLen()
		if a.hasMultiCursor() {
			if a.ctrl {
				runes := []rune(a.edit.Text())
				return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
					start, end := sel.Range(len(runes))
					if start == end && start < len(runes) {
						return edit.Edit{Start: start, End: wordRight(runes, start)}
					}

					return edit.Edit{Start: start, End: end}
				})
			}

			return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
				start, end := sel.Range(n)
				if start == end && start < n {
					return edit.Edit{Start: start, End: start + 1}
				}

				return edit.Edit{Start: start, End: end}
			})
		}

		caret := edit.ClampPos(a.editCaret, n)
		anchor := edit.ClampPos(a.editAnchor, n)
		if caret == anchor && caret < n {
			if a.ctrl {
				runes := []rune(a.edit.Text())

				return a.applyEditRange(ctx, caret, wordRight(runes, caret), "")
			}

			return a.applyEditRange(ctx, caret, caret+1, "")
		}

		return a.applyEditRange(ctx, min(anchor, caret), max(anchor, caret), "")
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

		if a.fieldOwnsKeys() || a.terminalOwnsKeys() || (focus != "" && focus != "editor" && focus != "edit-surface") {
			return nil
		}

		if !a.shift && !a.hasMultiCursor() && a.snippetTab() {
			return a.page.Redraw(ctx)
		}

		return a.indentSelection(ctx, a.shift)
	case "escape":
		// An open goto/symbol overlay closes first; next an active multi-cursor
		// collapses back to the primary cursor; otherwise Esc leaves edit mode.
		if a.fieldOwnsKeys() {
			return a.closePalette(ctx)
		}

		if a.hasMultiCursor() {
			a.collapseToPrimary()
			a.clearBracket()
			a.ensureEditCaretVisible()
			a.refresh()

			return a.page.Redraw(ctx)
		}

		a.finishEdit()
		a.refresh()

		return a.page.Redraw(ctx)
	default:
		return nil
	}
}

// insertEditText replaces the selection with text and moves the caret.
func (a *App) insertEditText(ctx context.Context, insert string) error {
	start, end := a.editSelectionRange()

	return a.applyEditRange(ctx, start, end, insert)
}

// replaceEditRange applies one text change, records undo, and redraws.
func (a *App) replaceEditRange(ctx context.Context, _ string, start, end int, insert string) error {
	return a.applyEditRange(ctx, start, end, insert)
}

// applyEditRange applies one text change directly onto the PieceTable-backed
// edit buffer without converting the whole buffer to []rune, updates doc
// incrementally for single-line edits, records undo, and redraws.
func (a *App) applyEditRange(ctx context.Context, start, end int, insert string) error {
	if a.edit == nil {
		return nil
	}

	prevLen := a.edit.RuneLen()
	start = edit.ClampPos(start, prevLen)
	end = edit.ClampPos(end, prevLen)
	if start > end {
		start, end = end, start
	}

	// One undo record per run of typing or deleting, not per character.
	join, kind := a.joinsEditRun(start, end, insert)
	prevText := a.edit.Text()
	oldSlice := sliceRuneRange(prevText, start, end)
	prevLines := a.edit.LineCount()
	startLine, _ := offsetLineCol(prevText, start)

	if !join {
		a.resetEditRun()
		if n := len(a.editUndo); n > 0 {
			if a.editUndo[n-1].open && !a.editUndo[n-1].invValid {
				a.editUndo[n-1].resolve(prevText)
			} else {
				a.editUndo[n-1].open = false
				a.editUndo[n-1].before = ""
			}
		}
	}
	a.editRedo = nil
	a.clearBracket()

	// Typing auto-pins the file so a dirty preview survives.
	a.autoPinForEdit(a.edit.Path)
	prevCaret, prevAnchor := a.editCaret, a.editAnchor
	a.edit.Apply(edit.Edit{Start: start, End: end, Text: insert})
	afterLen := a.edit.RuneLen()
	produced := afterLen - (prevLen - (end - start))
	inv := edit.Edit{Start: start, End: start + produced, Text: oldSlice}

	if join {
		if !a.joinIncrementalUndo(start, end, produced, prevLen, oldSlice) {
			if n := len(a.editUndo); n > 0 && a.editUndo[n-1].invValid {
				a.editUndo[n-1].open = false
				a.pushIncrementalUndoRecord(inv, prevCaret, prevAnchor)
			}
		}
	} else {
		a.pushIncrementalUndoRecord(inv, prevCaret, prevAnchor)
	}

	a.setDirty(a.edit.Path, a.edit.Dirty)
	normInsert := insert
	if strings.Contains(normInsert, "\r\n") {
		normInsert = strings.ReplaceAll(normInsert, "\r\n", "\n")
	}
	caret := start + utf8.RuneCountInString(normInsert)
	a.setSingleCursor(caret, caret)
	a.noteEditRun(kind, insert)

	doc := a.docs[a.edit.Path]
	if doc != nil && doc.Syntax != nil {
		doc.Syntax.markDirty(startLine)
	}

	if doc != nil && prevLines > 0 && len(doc.Lines) == prevLines &&
		!strings.ContainsAny(insert, "\n\r") && !strings.ContainsAny(oldSlice, "\n\r") &&
		a.edit.LineCount() == prevLines {
		a.commitEditLine(doc, startLine, int64(len(insert)-len(oldSlice)))
	} else {
		a.commitEditBuffer()
	}

	a.ensureEditCaretVisible()
	a.scheduleAutoSave()
	a.refresh()

	return a.page.Redraw(ctx)
}

func (a *App) pushIncrementalUndoRecord(inv edit.Edit, caret, anchor int) {
	a.editUndo = append(a.editUndo, editRecord{
		Apply:    inv,
		Caret:    caret,
		Anchor:   anchor,
		open:     true,
		invValid: true,
	})
	if len(a.editUndo) > editUndoLimit {
		a.editUndo = a.editUndo[1:]
	}
}

func (a *App) joinIncrementalUndo(start, end, produced, prevLen int, oldSlice string) bool {
	n := len(a.editUndo)
	if n == 0 || !a.editUndo[n-1].open || !a.editUndo[n-1].invValid {
		return false
	}

	r := &a.editUndo[n-1]
	switch {
	case end == start && produced == 1 && (start == r.Apply.End || (start == r.Apply.End-1 && r.Apply.End == prevLen)):
		r.Apply.End++
		return true
	case end-start == 1 && produced == 0:
		switch {
		case end == r.Apply.Start:
			r.Apply.Start--
			r.Apply.Text = oldSlice + r.Apply.Text
			return true
		case start == r.Apply.Start:
			r.Apply.Text += oldSlice
			return true
		}
	}

	return false
}

// editSelectionRange returns the ordered, clamped selection rune offsets.
func (a *App) editSelectionRange() (int, int) {
	if a.edit == nil {
		return 0, 0
	}

	n := a.edit.RuneLen()
	anchor := edit.ClampPos(a.editAnchor, n)
	caret := edit.ClampPos(a.editCaret, n)

	if anchor > caret {
		anchor, caret = caret, anchor
	}

	return anchor, caret
}

// editSelection returns the buffer text and the ordered selection offsets.
func (a *App) editSelection() (string, int, int) {
	if a.edit == nil {
		return "", 0, 0
	}

	text := a.edit.Text()
	anchor, caret := a.editSelectionRange()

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

	a.editUndo = append(a.editUndo, editRecord{open: true, before: cur, Caret: a.editCaret, Anchor: a.editAnchor, Cursors: a.snapshotCursors()})
	if len(a.editUndo) > editUndoLimit {
		a.editUndo = a.editUndo[1:]
	}
}

// rebaseUndo keeps the stacks usable after a save trimmed or formatted the
// buffer without an undo step of its own: the newest step now starts from the
// rewritten text, and the redo steps no longer fit.
func (a *App) rebaseUndo(before string) {
	after := a.edit.Text()
	if after == before {
		return
	}

	a.editRedo = nil
	a.resetEditRun()

	n := len(a.editUndo)
	if n == 0 {
		return
	}

	r := &a.editUndo[n-1]
	r.resolve(before)
	target := r.Apply.Apply(before)
	r.Apply, _ = edit.Diff(after, target)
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

	rec := editRecord{Caret: a.editCaret, Anchor: a.editAnchor, Cursors: a.snapshotCursors()}
	if e, ok := edit.Diff(target, a.edit.Text()); ok {
		rec.Apply = e
	}

	a.editRedo = append(a.editRedo, rec)
	if len(a.editRedo) > editUndoLimit {
		a.editRedo = a.editRedo[1:]
	}
}

// restoreEdit installs text and carets without adding a new undo point.
func (a *App) restoreEdit(text string, caret, anchor int, cursors edit.CursorSet) {
	if a.edit == nil {
		return
	}

	a.resetEditRun()

	a.edit.SetText(text)
	a.setDirty(a.edit.Path, a.edit.Dirty)
	if cursors.IsMulti() {
		a.setCursorSet(cursors)
	} else {
		a.setSingleCursor(anchor, caret)
	}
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

	// The file pill and the pinned headers cover part of the body. The
	// headers can change with the scroll position, so check twice.
	for range 2 {
		top := a.scrollY / a.zx(rowH)
		visible := max((a.editorClearHeight()-a.stickyTopPx(0))/a.zx(rowH), 1)

		switch {
		case row < top:
			a.scrollTo(row * a.zx(rowH))
		case row >= top+visible:
			a.scrollTo((row - visible + 1) * a.zx(rowH))
		}
	}

	if a.wrapForGroup(0) {
		return
	}

	// Without wrap the caret can also be off to either side.
	cell := a.cellW("editor")
	left, x := a.scrollXFor(0), int(float64(col)*cell)
	width := int(float64(a.codeColsForGroup(0)-1) * cell)

	switch {
	case x < left:
		a.setScrollXFor(0, x)
	case x > left+width:
		a.setScrollXFor(0, x-width)
	}
}

// editDisplayLineCol returns the caret line and display column, with tabs
// expanded the same way the code view expands them.
func (a *App) editDisplayLineCol() (int, int) {
	if a.edit == nil {
		return 0, 0
	}

	return displayLineColAt(a.edit.Text(), a.editCaret)
}

func displayLineColAt(text string, offset int) (int, int) {
	line, col, rawLine := offsetLineColLine(text, offset)

	return line, displayColumnInLine(rawLine, col)
}

// decorateEditRows marks the caret and selection on the visible rows.
func (a *App) decorateEditRows(rows []codeRow) {
	if !a.editing || a.edit == nil || len(rows) == 0 {
		return
	}

	n := a.edit.RuneLen()
	cs := a.cursorSet()
	doc := a.groupDoc(0)
	var planRows []codeRow
	if doc != nil {
		if plan := a.rowPlan(doc, 0); plan != nil {
			planRows = plan.Rows
		}
	}

	rowStartFor := func(line, col int) int {
		if len(planRows) > 0 {
			return planRows[caretVisualRow(planRows, line, col)].Start
		}

		return 0
	}

	caretLine, caretCol := a.editDisplayLineCol()
	caretStart := rowStartFor(caretLine, caretCol)

	hasSelection := false
	for _, sel := range cs.Selections {
		selStart, selEnd := sel.Range(n)
		if selStart != selEnd {
			hasSelection = true
			break
		}
	}

	var text string
	if cs.IsMulti() || hasSelection {
		text = a.edit.Text()
	}

	type extraCaret struct {
		line, col, rowStart int
	}
	var extras []extraCaret
	if cs.IsMulti() {
		for i, sel := range cs.Selections {
			if i == cs.Primary {
				continue
			}

			l, c := displayLineColAt(text, sel.Caret)
			extras = append(extras, extraCaret{line: l, col: c, rowStart: rowStartFor(l, c)})
		}
	}

	for i := range rows {
		row := &rows[i]
		length := segmentRuneLen(row.Segments)

		if row.Line == caretLine && row.Start == caretStart && caretCol >= row.Start && caretCol <= row.Start+length {
			row.Caret = true
			row.CaretLeft = int(float64(caretCol-row.Start) * a.cellW("editor"))
			if !a.wrapForGroup(0) && a.scrollX > 0 {
				row.CaretLeft -= a.scrollX
			}
		}

		for _, ex := range extras {
			if row.Line == ex.line && row.Start == ex.rowStart && ex.col >= row.Start && ex.col <= row.Start+length {
				left := int(float64(ex.col-row.Start) * a.cellW("editor"))
				if !a.wrapForGroup(0) && a.scrollX > 0 {
					left -= a.scrollX
				}
				row.ExtraCarets = append(row.ExtraCarets, codeCaretSpan{Left: left})
			}
		}
	}

	if !hasSelection {
		return
	}

	for _, sel := range cs.Selections {
		selStart, selEnd := sel.Range(n)
		if selStart == selEnd {
			continue
		}

		startLine, startCol := offsetLineCol(text, selStart)
		endLine, endCol := offsetLineCol(text, selEnd)
		startCol = displayColumn(text, startLine, startCol)
		endCol = displayColumn(text, endLine, endCol)

		for i := range rows {
			row := &rows[i]
			if row.Line < startLine || row.Line > endLine {
				continue
			}

			length := segmentRuneLen(row.Segments)
			from, to := 0, row.Start+length
			if row.Line == startLine {
				from = max(from, startCol)
			}
			if row.Line == endLine {
				to = min(to, endCol)
			}

			from = max(from, row.Start)
			to = min(to, row.Start+length)
			var lineLength int
			if doc != nil && row.Line >= 0 && row.Line < len(doc.Lines) {
				lineLength = utf8.RuneCountInString(doc.Lines[row.Line])
			} else {
				lineLength = displayColumnInLine(lineTextAt(text, row.Line), math.MaxInt)
			}
			newline := row.Line < endLine && row.Start+length >= lineLength
			if from >= to && !newline {
				continue
			}

			left, width := selectionSpan(from, to, row.Start, newline, a.cellW("editor"))
			if !a.wrapForGroup(0) {
				left -= a.scrollX
			}
			if !row.Selection {
				row.Selection = true
				row.SelectionLeft = left
				row.SelectionWidth = width
			} else {
				row.ExtraSelections = append(row.ExtraSelections, codeSelectionSpan{Left: left, Width: width})
			}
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
	n := len(rows)
	if n == 0 {
		return 0
	}

	// plan.Rows is ordered by non-decreasing Line, so binary search avoids
	// scanning every row in large files.
	start := sort.Search(n, func(i int) bool {
		return rows[i].Line >= line
	})

	match := -1
	for i := start; i < n && rows[i].Line == line; i++ {
		length := segmentRuneLen(rows[i].Segments)
		if col >= rows[i].Start && col <= rows[i].Start+length {
			match = i
		}
	}
	if match >= 0 {
		return match
	}

	return max(0, min(line, n-1))
}

func segmentRuneLen(segs []segment) int {
	n := 0

	for _, seg := range segs {
		n += utf8.RuneCountInString(seg.Text)
	}

	return n
}

func displayColumn(text string, line, col int) int {
	return displayColumnInLine(lineTextAt(text, line), col)
}

func displayColumnInLine(raw string, col int) int {
	raw = strings.TrimSuffix(raw, "\r")
	if col <= 0 {
		return 0
	}

	disp, seen := 0, 0
	for _, r := range raw {
		if seen >= col {
			break
		}
		if r == '\t' {
			disp += tabWidth
		} else {
			disp++
		}
		seen++
	}

	return disp
}

func lineTextAt(text string, line int) string {
	if line < 0 {
		return ""
	}

	start := 0
	for cur := 0; cur < line; cur++ {
		nl := strings.IndexByte(text[start:], '\n')
		if nl < 0 {
			return ""
		}
		start += nl + 1
	}

	if nl := strings.IndexByte(text[start:], '\n'); nl >= 0 {
		return text[start : start+nl]
	}

	return text[start:]
}

func lineRuneOffsetInText(text string, line int) int {
	if line <= 0 {
		return 0
	}

	pos, run := 0, 0
	for cur := 0; cur < line; cur++ {
		nl := strings.IndexByte(text[pos:], '\n')
		if nl < 0 {
			return run + utf8.RuneCountInString(text[pos:])
		}
		run += utf8.RuneCountInString(text[pos:pos+nl]) + 1
		pos += nl + 1
	}

	return run
}

// offsetLineCol turns a rune offset into a zero-based line and column.
func offsetLineCol(text string, offset int) (int, int) {
	line, col, _ := offsetLineColLine(text, offset)

	return line, col
}

func offsetLineColLine(text string, offset int) (int, int, string) {
	if offset <= 0 {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			return 0, 0, text[:nl]
		}

		return 0, 0, text
	}

	pos, seen, line := 0, 0, 0
	for {
		nl := strings.IndexByte(text[pos:], '\n')
		if nl < 0 {
			rem := text[pos:]
			col := 0
			for _, r := range rem {
				_ = r
				if seen >= offset {
					break
				}
				seen++
				col++
			}

			return line, col, rem
		}

		seg := text[pos : pos+nl]
		lineRunes := utf8.RuneCountInString(seg)
		if seen+lineRunes >= offset {
			col := 0
			for _, r := range seg {
				_ = r
				if seen >= offset {
					break
				}
				seen++
				col++
			}

			return line, col, seg
		}

		seen += lineRunes + 1
		line++
		pos += nl + 1
	}
}

func mayAutoPair(text string) bool {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 || size != len(text) {
		return false
	}
	if _, opener := pairClose[r]; opener {
		return true
	}

	return isCloserRune(r)
}

func byteOffsetAtRune(text string, bytePos, runePos, target int) int {
	for bytePos < len(text) && runePos < target {
		if text[bytePos] < utf8.RuneSelf {
			bytePos++
			runePos++
			continue
		}
		_, w := utf8.DecodeRuneInString(text[bytePos:])
		bytePos += w
		runePos++
	}

	return bytePos
}

func sliceRuneRange(text string, start, end int) string {
	if end <= start || text == "" {
		return ""
	}
	if start < 0 {
		start = 0
	}

	byteStart := byteOffsetAtRune(text, 0, 0, start)
	if byteStart >= len(text) {
		return ""
	}
	byteEnd := byteOffsetAtRune(text, byteStart, start, end)

	return text[byteStart:byteEnd]
}

func pairBackspaceSpanInText(text string, caret int) (int, int, bool) {
	if caret <= 0 {
		return 0, 0, false
	}
	pos := byteOffsetAtRune(text, 0, 0, caret-1)
	if pos >= len(text) {
		return 0, 0, false
	}
	prev, w := utf8.DecodeRuneInString(text[pos:])
	closer, ok := pairClose[prev]
	if !ok || pos+w >= len(text) {
		return 0, 0, false
	}
	next, _ := utf8.DecodeRuneInString(text[pos+w:])
	if next == closer {
		return caret - 1, caret + 1, true
	}

	return 0, 0, false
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
	line, col := displayLineColAt(string(runes), caret)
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

func isEditMoveKey(key string) bool {
	switch key {
	case "arrowleft", "arrowright", "arrowup", "arrowdown", "home", "end", "pageup", "pagedown":
		return true
	default:
		return false
	}
}

func (a *App) hasMultiCursor() bool {
	return a.edit != nil && a.edit.Cursors.IsMulti()
}

func (a *App) cursorSet() edit.CursorSet {
	if a.edit == nil {
		return edit.CursorSet{}
	}

	return a.edit.CursorSetFor(a.editAnchor, a.editCaret)
}

func (a *App) setCursorSet(cs edit.CursorSet) {
	if a.edit == nil {
		return
	}

	a.editAnchor, a.editCaret = a.edit.SetCursorSet(cs)
}

func (a *App) setSingleCursor(anchor, caret int) {
	if a.edit == nil {
		a.editAnchor, a.editCaret = anchor, caret

		return
	}

	a.editAnchor, a.editCaret = a.edit.SetSingleCursor(anchor, caret)
}

func (a *App) collapseToPrimary() {
	if a.edit == nil {
		return
	}

	p := a.cursorSet().PrimarySelection()
	a.setSingleCursor(p.Anchor, p.Caret)
}

func (a *App) snapshotCursors() edit.CursorSet {
	if !a.hasMultiCursor() {
		return edit.CursorSet{}
	}

	cs := a.cursorSet()

	return edit.CursorSet{
		Selections: slices.Clone(cs.Selections),
		Primary:    cs.Primary,
	}
}

// addCursorAbove adds a cursor on the line above each active cursor.
func (a *App) addCursorAbove(ctx context.Context) error {
	return a.addCursorDirection(ctx, -1)
}

// addCursorBelow adds a cursor on the line below each active cursor.
func (a *App) addCursorBelow(ctx context.Context) error {
	return a.addCursorDirection(ctx, 1)
}

func (a *App) addCursorDirection(ctx context.Context, delta int) error {
	if a.settingsOpen || !a.editing || a.edit == nil || a.fieldOwnsKeys() {
		return nil
	}

	a.edit.BoxOrigin = nil
	a.clearBracket()
	text := a.edit.Text()
	cs := a.cursorSet()
	if delta < 0 {
		cs = edit.AddCursorAbove(text, cs)
	} else {
		cs = edit.AddCursorBelow(text, cs)
	}

	a.setCursorSet(cs)
	a.ensureEditCaretVisible()
	a.refresh()

	return a.page.Redraw(ctx)
}

// addNextOccurrence selects the word under the primary caret or adds the next
// wrapping match of the primary selection.
func (a *App) addNextOccurrence(ctx context.Context) error {
	if a.settingsOpen || !a.editing || a.edit == nil || a.fieldOwnsKeys() {
		return nil
	}

	nextCS, ok := edit.AddNextOccurrence(a.edit.Text(), a.cursorSet())
	if !ok {
		return nil
	}

	a.edit.BoxOrigin = nil
	a.clearBracket()
	a.setCursorSet(nextCS)
	a.ensureEditCaretVisible()
	a.refresh()

	return a.page.Redraw(ctx)
}

// selectAllOccurrences selects every match of the primary selection or word
// under the primary caret.
func (a *App) selectAllOccurrences(ctx context.Context) error {
	if a.settingsOpen || !a.editing || a.edit == nil || a.fieldOwnsKeys() {
		return nil
	}

	nextCS, count := edit.SelectAllOccurrences(a.edit.Text(), a.cursorSet())
	if count == 0 {
		return nil
	}

	a.edit.BoxOrigin = nil
	a.clearBracket()
	a.setCursorSet(nextCS)
	a.ensureEditCaretVisible()
	a.refresh()

	return a.page.Redraw(ctx)
}

func (a *App) insertMultiEditText(ctx context.Context, insert string) error {
	if a.edit == nil {
		return nil
	}

	n := utf8.RuneCountInString(a.edit.Text())

	return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
		start, end := sel.Range(n)

		return edit.Edit{Start: start, End: end, Text: insert}
	})
}

func (a *App) applyMultiEdit(ctx context.Context, fn func(sel edit.TextSelection) edit.Edit) error {
	if a.edit == nil {
		return nil
	}

	text := a.edit.Text()
	cs := a.cursorSet()

	a.pushUndo()
	a.editRedo = nil
	a.clearBracket()
	a.edit.BoxOrigin = nil

	nextText, nextCS := edit.ApplyMultiEdit(text, cs, fn)
	a.autoPinForEdit(a.edit.Path)
	a.edit.SetText(nextText)
	a.setDirty(a.edit.Path, a.edit.Dirty)
	a.setCursorSet(nextCS)

	if doc := a.docs[a.edit.Path]; doc != nil && doc.Syntax != nil && len(cs.Selections) > 0 {
		s, _ := cs.Selections[0].Range(utf8.RuneCountInString(text))
		line, _ := offsetLineCol(text, s)
		doc.Syntax.markDirty(line)
	}

	a.commitEditBuffer()
	a.ensureEditCaretVisible()
	a.scheduleAutoSave()
	a.refresh()

	return a.page.Redraw(ctx)
}

func (a *App) multiCopyText() (string, bool, error) {
	if a.edit == nil {
		return "", false, nil
	}

	text := a.edit.Text()
	runes := []rune(text)
	cs := a.cursorSet()

	hasSel := false
	parts := make([]string, len(cs.Selections))
	for i, sel := range cs.Selections {
		start, end := sel.Range(len(runes))
		if start < end {
			hasSel = true
			parts[i] = string(runes[start:end])
		}
	}

	if !hasSel {
		return "", false, nil
	}

	return strings.Join(parts, "\n"), true, nil
}

func (a *App) pasteMultiCursor(ctx context.Context, text string) error {
	norm := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	norm = strings.ReplaceAll(norm, "\t", tabSpaces)
	lines := strings.Split(norm, "\n")
	cs := a.cursorSet()
	if len(lines) != len(cs.Selections) {
		return a.onType(ctx, text)
	}

	n := utf8.RuneCountInString(a.edit.Text())
	idxBySel := make(map[edit.TextSelection]int, len(cs.Selections))
	for i, sel := range cs.Selections {
		idxBySel[sel] = i
	}

	return a.applyMultiEdit(ctx, func(sel edit.TextSelection) edit.Edit {
		start, end := sel.Range(n)
		i := idxBySel[sel]

		return edit.Edit{Start: start, End: end, Text: lines[i]}
	})
}
