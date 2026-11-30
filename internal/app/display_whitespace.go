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

// segmentClassWhitespace is the dim class the dots are drawn with.
const segmentClassWhitespace = "ws"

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

// decorateWhitespace rewrites the visible rows so each run of spaces becomes
// a dim run of dots of the same length. Rows share their token slices with
// the document cache, so a changed row gets a fresh slice and the cache is
// never touched. Tabs were expanded to spaces when the file loaded, so a tab
// shows as a run of dots.
func (a *App) decorateWhitespace(rows []codeRow) {
	if !a.whitespaceOn {
		return
	}

	for i := range rows {
		rows[i].Segments = whitespaceSegments(rows[i].Segments)
	}
}

// whitespaceSegments splits every segment at its runs of spaces. Segments
// without a space are reused as they are.
func whitespaceSegments(in []segment) []segment {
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

	for _, seg := range in {
		if !strings.Contains(seg.Text, " ") {
			out = append(out, seg)

			continue
		}

		rest := seg.Text
		for rest != "" {
			space := rest[0] == ' '
			n := 0

			for n < len(rest) && (rest[n] == ' ') == space {
				n++
			}

			piece := seg
			piece.Text = rest[:n]

			if space {
				piece = segment{Text: strings.Repeat(wsDot, n), Class: segmentClassWhitespace}
			}

			out = append(out, piece)
			rest = rest[n:]
		}
	}

	return out
}
