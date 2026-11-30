package app

import "strings"

// Editor display toggles: line-number digits and whitespace dots.
//
// Both are per-workspace view settings saved in the session, like sticky
// scroll, and both are palette commands (View: Toggle Line Numbers, View:
// Toggle Whitespace). They apply to the file views (both editor groups,
// wrapped or not, reading or editing), not to diffs or the merge view.

// wsDot stands in for a space. U+00B7 is one cell wide in monospace fonts, so
// column math, carets, and selections do not move.
const wsDot = "·"

// wsTab marks the first cell of a tab; the three cells after it stay blank, so
// a tab reads "→   " and cannot be mistaken for four dots.
const wsTab = "→"

// segmentClassWhitespace is the dim class the dots are drawn with.
const segmentClassWhitespace = "ws"

// Keymap action ids for the display toggles.
const (
	actionToggleLineNumbers = "toggle-line-numbers"
	actionToggleWhitespace  = "toggle-whitespace"
)

// toggleLineNumbers shows or hides the line-number digits. The gutter keeps
// its width: the text origin (editTextLeft) feeds caret, click, hover, and
// popup placement, so the column stays and only the digits go.
func (a *App) toggleLineNumbers() {
	a.lineNumbersOff = !a.lineNumbersOff
	a.refresh()
	a.persistSession()
}

// toggleWhitespace draws spaces as dim dots or as blanks again.
func (a *App) toggleWhitespace() {
	a.whitespaceOn = !a.whitespaceOn
	a.refresh()
	a.persistSession()
}

// decorateWhitespace rewrites the visible rows so spaces show as dim dots and
// tabs as an arrow plus three blank cells, each the same width as what it
// replaces. Rows share their token slices with the document cache, so a
// changed row gets a fresh slice and the cache is never touched. Where a tab
// began comes from the document (tab_cells.go); a document without that
// record, such as one rewritten by a workspace replace, shows tabs as dots.
func (a *App) decorateWhitespace(doc *fileDoc, rows []codeRow) {
	if !a.whitespaceOn {
		return
	}

	for i := range rows {
		var tabs []int
		if doc != nil {
			tabs = doc.Tabs[rows[i].Line]
		}

		rows[i].Segments = whitespaceSegments(rows[i].Segments, rows[i].Start, tabs)
	}
}

// whitespaceSegments splits every segment at its runs of spaces and draws each
// space cell: an arrow for the first cell of a tab, a blank for the rest of
// it, a dot for a real space. startCol is the display column of the row's
// first cell (non-zero on a wrapped continuation row) and tabs the display
// columns where the line's tabs begin. Segments without a space are reused as
// they are.
func whitespaceSegments(in []segment, startCol int, tabs []int) []segment {
	has := false

	for _, seg := range in {
		if strings.Contains(seg.Text, " ") {
			has = true

			break
		}
	}

	if !has {
		return in
	}

	out := make([]segment, 0, len(in)+4)
	col := startCol

	for _, seg := range in {
		runes := []rune(seg.Text)

		if !strings.Contains(seg.Text, " ") {
			out = append(out, seg)
			col += len(runes)

			continue
		}

		for i := 0; i < len(runes); {
			j := i

			if runes[i] != ' ' {
				for j < len(runes) && runes[j] != ' ' {
					j++
				}

				piece := seg
				piece.Text = string(runes[i:j])
				out = append(out, piece)
				col += j - i
				i = j

				continue
			}

			var cells strings.Builder

			for j < len(runes) && runes[j] == ' ' {
				head, tail := tabCellAt(tabs, col+(j-i))

				switch {
				case head:
					cells.WriteString(wsTab)
				case tail:
					cells.WriteByte(' ')
				default:
					cells.WriteString(wsDot)
				}

				j++
			}

			out = append(out, segment{Text: cells.String(), Class: segmentClassWhitespace})
			col += j - i
			i = j
		}
	}

	return out
}
