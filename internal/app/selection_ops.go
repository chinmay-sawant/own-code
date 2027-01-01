package app

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/ownframe"
)

const editTextLeft = 16 + lnFullW

// Gutter geometry at 1x. The row is a 16 px mark column, then the number
// column, then the text. With line numbers hidden the number column shrinks to
// a slim 14 px stub that still holds the fold chevron.
const (
	gutterMarkW = 16
	lnFullW     = 44
	lnSlimW     = 14
)

// lnColumnW is the number column's width at 1x.
func (a *App) lnColumnW() int {
	if a.lineNumbersOff {
		return lnSlimW
	}

	return lnFullW
}

// editTextLeftPx is where code text starts inside a code body, in page pixels.
// Caret, click, hover, and popup placement all start from it, so every one of
// them follows the number column when it shrinks.
func (a *App) editTextLeftPx() int {
	return a.zx(gutterMarkW + a.lnColumnW())
}

// onPress records the selection anchor for a drag inside the edit view.
func (a *App) onPress(ctx context.Context, box ownframe.Box, x, y float64) (bool, error) {
	if a.editorPressHandled {
		// The window replays a stationary claimed gesture as a tap on release.
		// The next physical mouse-down goes through onDragStart first.
		a.editorPressHandled = false
		a.editorPressClaimed = false
		return true, nil
	}
	if a.graphShowing() {
		return false, nil // the press is the overlay's; Click handles it
	}
	if box.ID == "term-body" && a.termOpen && !a.dialogOpen() {
		return a.pressTerminal(ctx, x, y)
	}
	if a.captureTabDragPress(box, x, y) {
		return true, nil
	}
	if a.captureTreeDragPress(box, x, y) {
		return true, nil
	}
	if a.dismissOpenMenu(box.ID, box.Action) {
		if a.page == nil {
			return true, nil
		}

		return true, a.page.Redraw(ctx)
	}

	if a.confirmOpen {
		switch box.ID {
		case "confirm-ok", "confirm-cancel", "confirm-save", "confirm-dont-save", "test-run-saved", "confirm-backdrop", "external-keep", "external-reload", "external-compare", "external-compare-back":
			// Dialog presses must reach Click: a consumed press on the
			// same id makes Click redraw only, which would freeze the
			// dialog shut.
		default:
			return true, nil
		}
	}

	if a.commitDialogOpen && !a.confirmOpen {
		switch box.ID {
		case "commit-message", "commit-confirm", "commit-cancel", "commit-backdrop":
		default:
			return true, nil
		}
	}

	if strings.HasPrefix(box.ID, "diff-edit-line-") && a.mode == "changes" && a.diffSource == "working" {
		if n, ok := actionIndex(box.Action, "diff-edit-line:"); ok && n > 0 {
			displayCol := a.diffDisplayColForBox(box, x)
			a.editDiffFileAt(n-1, displayCol)

			return true, a.page.Redraw(ctx)
		}
	}

	if box.ID == "code-body" && a.mode == "changes" && a.diffSource == "working" && a.view.Diff.CanEdit {
		if row, codeBody, ok := a.diffRowAtY(y); ok && row.EditLine > 0 {
			displayCol := a.diffDisplayColForRow(row, codeBody, x)
			a.editDiffFileAt(row.EditLine-1, displayCol)

			return true, a.page.Redraw(ctx)
		}
	}

	wasEditing := a.editing
	if !a.editing && (box.ID == "edit-surface" || strings.HasPrefix(box.ID, "edit-line-")) {
		oldScroll := a.scrollY
		a.toggleEdit()
		if a.editing {
			a.scrollTo(oldScroll)
		}
	} else if box.ID != "code-body" && (!a.editing || (box.ID != "edit-surface" && !strings.HasPrefix(box.ID, "ln-"))) {
		return false, nil
	}
	if !a.editing || a.edit == nil {
		return false, nil
	}
	if err := a.page.Form().Focus(ctx, ""); err != nil {
		return false, err
	}
	pageX, pageY := a.page.Scroll().ScrollOffset()
	x -= float64(pageX)
	y -= float64(pageY)

	line, col, ok := a.editPointAt(x, y)
	if !ok {
		return false, nil
	}

	a.editorPressHandled = a.editorPressClaimed
	a.selX, a.selY = x, y
	text := a.edit.Text()
	sel := edit.SelectionFromPoints(text, line, col, line, col)
	off := sel.Caret

	if wasEditing && a.alt && !a.shift {
		a.toggleCaretAt(off)
		a.clearBracket()
		a.dragSelect = false
		a.refresh()

		return true, a.page.Redraw(ctx)
	}

	a.setSingleCursor(sel.Anchor, sel.Caret)
	if a.alt && a.shift {
		origin := [2]int{line, col}
		a.edit.BoxOrigin = &origin
	}
	a.clearBracket()
	a.dragSelect = true

	// Double-click selects the word, triple-click the line. A multi-click
	// is a finished selection, so a following drag must not replace it.
	if (!a.alt || !a.shift) && a.selectByClicks(text, sel.Caret) {
		a.setSingleCursor(a.editAnchor, a.editCaret)
		a.dragSelect = false
	}
	a.refresh()

	return true, a.page.Redraw(ctx)
}

// toggleCaretAt adds a collapsed caret at off (making it primary) or removes
// an existing collapsed caret at off when more than one cursor is active.
func (a *App) toggleCaretAt(off int) {
	if a.edit == nil {
		return
	}

	a.edit.BoxOrigin = nil
	cs := a.cursorSet()
	if len(cs.Selections) > 1 {
		for i, cur := range cs.Selections {
			if cur.Anchor == off && cur.Caret == off {
				next := make([]edit.TextSelection, 0, len(cs.Selections)-1)
				next = append(next, cs.Selections[:i]...)
				next = append(next, cs.Selections[i+1:]...)
				primary := cs.Primary
				if primary == i {
					primary = min(i, len(next)-1)
				} else if primary > i {
					primary--
				}
				a.setCursorSet(edit.CursorSet{Selections: next, Primary: primary})

				return
			}
		}
	}

	sels := append(slices.Clone(cs.Selections), edit.TextSelection{Anchor: off, Caret: off})
	a.setCursorSet(edit.CursorSet{Selections: sels, Primary: len(sels) - 1})
}

// onDragStart claims a drag in the edit body. A drag that starts on a line
// number while editing still selects from the line start: the number button
// shares its far edge with the text, and hit testing includes that edge, so
// the press at the text start would otherwise hit the number instead of the
// code body.
func (a *App) onDragClaim(box ownframe.Box) bool {
	return a.editing && (box.ID == "code-body" || box.ID == "edit-surface" || strings.HasPrefix(box.ID, "ln-")) ||
		!a.editing && a.view.CanEdit && (box.ID == "edit-surface" || strings.HasPrefix(box.ID, "edit-line-"))
}

// extendEditSelection extends the caret from the drag start to x,y.
func (a *App) extendEditSelection(x, y float64) {
	line, col, ok := a.editPointAt(x, y)
	if !ok || a.edit == nil {
		return
	}

	text := a.edit.Text()
	anchorLine, anchorCol := offsetLineCol(text, a.editAnchor)
	sel := edit.SelectionFromPoints(text, anchorLine, anchorCol, line, col)
	a.setSingleCursor(sel.Anchor, sel.Caret)
}

// columnSelectTo updates a rectangular column/box selection from the current
// box origin (or primary anchor) to zero-based source (line, col).
func (a *App) columnSelectTo(line, col int) {
	if a.edit == nil {
		return
	}

	text := a.edit.Text()
	if a.edit.BoxOrigin == nil {
		startLine, startCol := edit.PointForOffset(text, a.editAnchor)
		origin := [2]int{startLine, startCol}
		a.edit.BoxOrigin = &origin
	}

	origin := *a.edit.BoxOrigin
	cs := edit.ColumnSelection(text, origin[0], origin[1], line, col)
	a.clearBracket()
	a.setCursorSet(cs)
}

// editPointAt maps a page point in the code body to a source line and raw
// rune column.
func (a *App) editPointAt(x, y float64) (int, int, bool) {
	doc := a.groupDoc(0)
	if doc == nil || a.edit == nil {
		return 0, 0, false
	}

	box, ok := a.page.BoxByID("code-body")
	if !ok {
		return 0, 0, false
	}

	// The pinned headers shift the painted rows down: map the point past
	// them before resolving the visual row.
	y -= float64(a.stickyTopPx(0))

	visual := visualRowAt(int(y), int(box.Y), a.scrollY, a.zx(rowH))
	line := visual

	rowStart := 0
	if plan := a.rowPlan(doc, 0); plan != nil {
		line = plan.lineAt(visual)
		if visual >= 0 && visual < len(plan.Rows) {
			line = plan.Rows[visual].Line
			rowStart = plan.Rows[visual].Start
		}
	}

	textLeft := box.X + float64(a.editTextLeftPx())
	if !a.wrapForGroup(0) {
		x += float64(a.scrollX)
	}
	displayCol := rowStart + int((x-textLeft)/a.cellW("editor")+roundHalf)
	length := 0
	if line >= 0 && line < len(doc.Lines) {
		length = utf8.RuneCountInString(expandTabs(doc.Lines[line]))
	}

	displayCol = max(rowStart, min(displayCol, length))
	raw := utf8.RuneCountInString(expandTabs(lineTextAt(a.edit.Text(), line)))
	rawCol := rawColumnAt(lineTextAt(a.edit.Text(), line), displayCol)
	rawCol = max(0, min(rawCol, raw))

	return line, rawCol, true
}

// rawColumnAt turns a display column, with tabs expanded, back into a raw rune
// column in the buffer line.
func rawColumnAt(line string, displayCol int) int {
	if displayCol <= 0 {
		return 0
	}

	cells := 0
	for i, r := range []rune(line) {
		width := 1
		if r == '\t' {
			width = len(tabSpaces)
		}

		if cells+width > displayCol {
			return i
		}

		cells += width
		if cells == displayCol {
			return i + 1
		}
	}

	return utf8.RuneCountInString(line)
}
