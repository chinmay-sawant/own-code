package app

import "strings"

// joinBlankSegments folds a run of blanks that has its own segment into a
// neighbour. The layout engine drops a blank-only run that stands before "[",
// ")", "," and the like, or after another blank, even under white-space:pre,
// so the rest of the line would paint left of its columns. A decoration can
// split out such a run. The blanks join the side with the same decoration, or
// else an undecorated one, so a squiggle or highlight keeps its width. The
// input is shared with the document cache and is never changed.
func joinBlankSegments(segs []segment) []segment {
	var (
		out     []segment
		pending segment
		changed bool
	)

	for i, seg := range segs {
		if i < len(segs)-1 && strings.TrimSpace(seg.Text) == "" {
			if !changed {
				out, changed = append([]segment(nil), segs[:i]...), true
			}

			pending.Text += seg.Text
			pending.Class = seg.Class

			continue
		}

		if !changed {
			continue
		}

		if pending.Text != "" {
			if n := len(out); n > 0 && joinsBack(out[n-1], pending, seg) {
				out[n-1].Text += pending.Text
			} else {
				seg.Text = pending.Text + seg.Text
			}

			pending = segment{}
		}

		out = append(out, seg)
	}

	if !changed {
		return segs
	}

	return out
}

// joinsBack reports that blanks belong to the segment before them rather than
// the one after. MarkRange appends each decoration to the class after a space.
func joinsBack(before, blank, after segment) bool {
	decoration := func(seg segment) string {
		_, marks, _ := strings.Cut(seg.Class, " ")

		return marks
	}

	want := decoration(blank)

	switch {
	case decoration(before) == want:
		return true
	case decoration(after) == want:
		return false
	default:
		return decoration(before) == "" || decoration(after) != ""
	}
}

func joinBlankRows(rows []codeRow) {
	for i := range rows {
		rows[i].Segments = joinBlankSegments(rows[i].Segments)
	}
}
