package app

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// The merge header and its rows are fitted in Go for the same reason as
// toolbar.go. Widths are pixels at 100 percent zoom.
const (
	mergeCountPx = 5.5  // 9px mono
	mergeMetaPx  = 5.75 // 9.5px mono
	mergeHeadPx  = 5.45 // 9px mono
	mergeBtnPx   = 5.15 // 8.5px mono
	mergeBtnPad  = 22   // .merge-btn padding and border
	mergeRowPad  = 20   // .mrow side padding
	mergeRail    = 18   // the scroll rail lies over the right edge

	mergeNoteKeep = 36 // about the 180px the note had
)

// mergeHidden lists what the merge header leaves out. Short picks the short
// button labels and ShortCount the counter without its word.
type mergeHidden struct {
	Note, Short, ShortCount, Status, Arrows, Stage, Compare, Edit, Save, Tight bool
}

type mergeBarInput struct {
	Name, Dir, Note string
	Index, Total    int
	Dirty           bool
}

type mergeBarFit struct {
	Name, Dir, Note string
	Hide            mergeHidden
}

// mergeBar fits the merge header. With conflicts left, the file name, counter
// and arrows stay; the note, folder, long labels, status, the disabled Stage,
// the counter's word, Compare, Edit and Save give way in that order. Edit and
// Save are also in the last row and Compare beside each conflict. With none
// left the arrows go early and Stage stays.
func mergeBar(width int, font float64, in mergeBarInput) mergeBarFit {
	f := mergeBarFit{Name: in.Name, Dir: in.Dir, Note: shortenRunes(in.Note, mergeNoteKeep)}
	h := &f.Hide
	path, label := barPathPx*font, barLabelPx*font
	button := func(s string) int { return textW(s, label) + 14 + barGap }

	save := "Save"
	if in.Dirty {
		save = "Save ·"
	}

	// gives is an item that also makes way for the whole file name.
	gives := func(w int, hide *bool) barItem { return barItem{w: w, hide: hide, crumb: true} }
	drop := func(w int, hide *bool) barItem { return barItem{w: w, hide: hide} }
	longer := button("Compare Base") - button("Compare") + button("Edit Result") - button("Edit") +
		button("Mark Resolved & Stage") - button("Stage")
	arrows := 2 * (22 + barGap)

	items := []barItem{gives(textW(f.Note, label)+barGap, &h.Note)}
	if in.Total == 0 {
		items = append(items, drop(arrows, &h.Arrows))
	}

	if in.Dir != "" {
		items = append(items, textItem(&f.Dir, path, textW("/", path)+5, nil))
	}

	items = append(items, gives(longer, &h.Short), gives(16+barGap, &h.Status))

	count := textW("No conflicts", mergeCountPx*font) + 4 + barGap
	if in.Total > 0 {
		short := fmt.Sprintf("%d of %d", in.Index, in.Total)
		word := textW("Conflict ", mergeCountPx*font)
		count = textW(short, mergeCountPx*font) + 4 + barGap
		items = append(items,
			gives(button("Stage"), &h.Stage),
			drop(word, &h.ShortCount),
			drop(button("Compare"), &h.Compare),
		)
		items = append(items, drop(button("Edit"), &h.Edit), drop(button(save), &h.Save))
	} else {
		items = append(items,
			drop(button("Compare"), &h.Compare),
			drop(button("Edit"), &h.Edit),
			drop(button(save), &h.Save),
		)
	}

	items = append(items, drop(barFill, &h.Tight), barItem{floor: barNameMin})

	// What is left stays: the counter and arrows, or Stage.
	if in.Total > 0 {
		items = append(items, barItem{w: count + arrows})
	} else {
		items = append(items, barItem{w: count}, drop(button("Stage"), &h.Stage))
	}

	fitRow(width, &f.Name, path, items)

	if h.Note {
		f.Note = ""
	}

	return f
}

// mergeButtonsWidth is what a row of merge buttons needs.
func mergeButtonsWidth(font float64, labels ...string) int {
	width := mergeRowPad + mergeRail - 6
	for _, s := range labels {
		width += textW(s, mergeBtnPx*font) + mergeBtnPad + 6
	}

	return width
}

// fitMerge fits the header and the visible rows into the pane.
func (a *App) fitMerge(v *View, mv *mergeView) {
	width, font, zoom := a.rowWidth(v.PaneLeft, v.PaneWidth), a.barFont(), a.uiZoom()

	bar := mergeBar(width, font, mergeBarInput{
		Name: mv.Name, Dir: mv.Dir, Note: mv.Note,
		Index: mv.Index, Total: mv.Total, Dirty: mv.Dirty,
	})
	mv.NameShort, mv.DirShort, mv.NoteShort, mv.Hide = bar.Name, bar.Dir, bar.Note, bar.Hide

	mv.ShortActions = width < mergeButtonsWidth(font, "Accept Current", "Accept Incoming", "Accept Both", "Compare")
	mv.HideRowCompare = width < mergeButtonsWidth(font, "Current", "Incoming", "Both", "Compare")
	mv.ShortFooter = width < mergeButtonsWidth(font, "Save", "Mark Resolved & Stage", "Edit Result")

	// Source text is cut with an ellipsis at the last column that fits. The
	// side label, number column and their gaps sit left of it.
	text := float64(width)*zoom - mergeRowPad - float64(a.zx(62)+a.zx(40)+2*a.zx(8)+a.zx(mergeRail))
	cols := max(barNameMin, int(text/a.cellW("editor")))

	for i := range mv.Rows {
		row := &mv.Rows[i]

		switch row.Kind {
		case mergeRowSide:
			row.Text = shortenRunes(row.Text, cols)
		case mergeRowHeader:
			room := width - mergeRowPad - mergeRail - barGap - textW(row.Label, 6.2*font)
			row.Text = shortenRunes(row.Text, max(1, int(float64(room)/(mergeHeadPx*font))))
		}
	}
}

// mergeMetaCols is how many columns a note row holds.
func (a *App) mergeMetaCols(v *View) int {
	width := a.rowWidth(v.PaneLeft, v.PaneWidth) - mergeRowPad - mergeRail

	return max(12, int(float64(width)/(mergeMetaPx*a.barFont())))
}

// wrapMergeNotes splits note rows that are wider than cols, since every row
// has the same fixed height.
func wrapMergeNotes(rows []mergeRow, cols int) []mergeRow {
	if cols <= 0 {
		return rows
	}

	out := make([]mergeRow, 0, len(rows))

	for _, row := range rows {
		// The label is uppercase and spaced, so it takes a little more.
		label := utf8.RuneCountInString(row.Label) * 6 / 5
		if row.Kind != mergeRowMeta || label+1+utf8.RuneCountInString(row.Text) <= cols {
			out = append(out, row)

			continue
		}

		if row.Label != "" {
			head := row
			head.Text = ""
			out = append(out, head)
			row.Label = ""
		}

		line := ""
		for _, word := range strings.Fields(row.Text) {
			if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > cols {
				row.Text = line
				out = append(out, row)
				line = ""
			}

			line = strings.TrimPrefix(line+" "+word, " ")
		}

		row.Text = line
		out = append(out, row)
	}

	return out
}
