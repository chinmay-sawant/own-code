package app

import (
	"slices"
	"strings"
)

// The overlay list is windowed by the app, like workspace search: the engine
// has no input path that scrolls an inner overflow box. These pixel values
// mirror palette.css at 1x and the zoom rules.
const (
	paletteTopPx    = 70
	paletteSearchPx = 44
	paletteFootPx   = 28
	paletteRowPx    = 38
	paletteHeadPx   = 22
	paletteGapPx    = 16
	// paletteListPad is .palette-list's vertical padding and paletteBorders
	// the panel's two borders. Neither zooms.
	paletteListPad = 5
	paletteBorders = 2

	paletteGroupRecent = "Recent"
	paletteGroupOther  = "Other"
)

// paletteGroupOf names the empty-query section of a command row.
func paletteGroupOf(row paletteRow) string {
	if row.Recent {
		return paletteGroupRecent
	}
	if prefix, _, ok := strings.Cut(row.Name, ":"); ok {
		return prefix
	}

	return paletteGroupOther
}

// groupPaletteRows makes each section contiguous. Sections keep the order of
// their first row, and rows keep their order inside a section.
func groupPaletteRows(rows []paletteRow) {
	rank := map[string]int{}
	for _, row := range rows {
		if group := paletteGroupOf(row); rank[group] == 0 {
			rank[group] = len(rank) + 1
		}
	}
	slices.SortStableFunc(rows, func(a, b paletteRow) int {
		return rank[paletteGroupOf(a)] - rank[paletteGroupOf(b)]
	})
}

// paletteItems adds the section headings to the rows of an empty `>` query.
// Headings are display only, so paletteIndex keeps counting rows.
func (a *App) paletteItems(rows []paletteRow) []paletteRow {
	query := strings.TrimSpace(a.paletteQuery)
	if a.paletteMode != paletteModeFiles || query != ">" {
		return rows
	}

	items := make([]paletteRow, 0, len(rows))
	last := ""
	for _, row := range rows {
		if group := paletteGroupOf(row); group != last {
			items = append(items, paletteRow{Head: group})
			last = group
		}
		items = append(items, row)
	}

	return items
}

// paletteListRoom is the row height that fits between the search box and the
// footer in the window.
func (a *App) paletteListRoom() int {
	room := a.viewportH - a.zx(paletteTopPx) - a.zx(paletteSearchPx) - a.zx(paletteFootPx) -
		a.zx(paletteGapPx) - 2*paletteListPad - paletteBorders

	return max(room, a.zx(paletteHeadPx)+a.zx(paletteRowPx))
}

func (a *App) paletteItemH(item paletteRow) int {
	if item.Head != "" {
		return a.zx(paletteHeadPx)
	}

	return a.zx(paletteRowPx)
}

// paletteEnd is the end of the window that starts at from.
func (a *App) paletteEnd(items []paletteRow, from, room int) int {
	end := from
	for end < len(items) && a.paletteItemH(items[end]) <= room {
		room -= a.paletteItemH(items[end])
		end++
	}

	return end
}

// paletteMaxOffset is the first window start that reaches the last item.
func (a *App) paletteMaxOffset(items []paletteRow, room int) int {
	from := 0
	for from < len(items) && a.paletteEnd(items, from, room) < len(items) {
		from++
	}

	return from
}

// windowPalette fills out with the visible slice of items, moved so that the
// selected row is inside it.
func (a *App) windowPalette(out *paletteView, items []paletteRow) {
	key := a.paletteMode + "\x00" + a.paletteQuery
	if key != a.palScrollKey {
		a.palScrollKey = key
		a.palScroll = historyScroll{}
	}

	room := a.paletteListRoom()
	last := a.paletteMaxOffset(items, room)
	if last == 0 {
		a.palScroll.Offset = 0
		out.Rows = items

		return
	}

	selected := slices.IndexFunc(items, func(row paletteRow) bool { return row.Active })
	from := max(0, min(a.palScroll.Offset, last))

	if selected >= 0 && selected <= from {
		from = selected
		if from > 0 && items[from-1].Head != "" {
			from--
		}
	}
	for selected >= 0 && from < selected && a.paletteEnd(items, from, room) <= selected {
		from++
	}

	a.palScroll.Offset = from
	end := a.paletteEnd(items, from, room)
	if end > from && items[end-1].Head != "" {
		end--
	}

	out.Rows = items[from:end]
	out.ListHeight = room + 2*paletteListPad
	out.TrackHeight = room
	out.ScrollTop, out.ScrollHeight, out.Scroll = a.palScroll.Thumb(
		room, len(items), len(items)-last, a.zx(paneThumbMin),
	)
}

// scrollPaletteTo moves the window for the wheel and the thumb, and pulls the
// selection into it so Enter always runs a visible row.
func (a *App) scrollPaletteTo(offset int) {
	view := a.paletteView()
	if !view.Scroll {
		return
	}

	rows := a.paletteRows()
	for i := range rows {
		rows[i].Active = i == a.paletteIndex
	}
	items := a.paletteItems(rows)
	room := a.paletteListRoom()
	from := max(0, min(offset, a.paletteMaxOffset(items, room)))
	a.palScroll.Offset = from
	end := a.paletteEnd(items, from, room)

	// lo and hi are the selectable rows of the new window. The item at from
	// is skipped below the top, or the selection would pull a heading back in.
	index, lo, hi := 0, -1, -1
	for i, item := range items[:end] {
		if item.Head != "" {
			continue
		}
		if lo < 0 && (i > from || from == 0) {
			lo = index
		}
		hi = index
		index++
	}
	if lo >= 0 {
		a.paletteIndex = max(lo, min(a.paletteIndex, hi))
	}
	a.refresh()
}
