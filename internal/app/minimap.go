package app

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Minimap: an optional, off-by-default overview strip beside the editor. It
// draws one thin bar per bucket of lines, sized from a cached per-line
// density (indent and text length), never from tokens, so it costs a pass over
// the lines once per edit. A band layer on top is clickable and a marker
// shows the visible range.

const (
	paletteCmdMinimap = "view-minimap-toggle"

	minimapW        = 64 // strip width in px
	minimapRight    = 18 // gap to the scrollbar rail
	minimapRowPx    = 2  // height of one bar
	minimapBands    = 40 // clickable bands
	minimapMaxCols  = 120
	minimapIndentPx = 1 // px per indent column
	// minimapDragGear divides scrub speed: the pointer travels this many px
	// per thumb-travel px. 1:1 mapping flings tall files past the target.
	minimapDragGear = 3.6
)

// minimapLine is the cached shape of one line.
type minimapLine struct {
	indent uint8
	length uint8 // text length after the indent, capped
}

// minimapDensity returns the cached per-line density of the document.
func (d *fileDoc) minimapDensity() []minimapLine {
	if d == nil || len(d.Lines) == 0 {
		return nil
	}

	if d.mmKeyLines == len(d.Lines) && d.mmKeyPtr == &d.Lines[0] {
		return d.mm
	}

	out := make([]minimapLine, len(d.Lines))

	for i, line := range d.Lines {
		trimmed := strings.TrimLeft(line, " \t")
		indent := min(len(line)-len(trimmed), minimapMaxCols)
		out[i] = minimapLine{
			indent: uint8(min(indent, 255)),
			length: uint8(min(utf8.RuneCountInString(strings.TrimRight(trimmed, " \t")), minimapMaxCols)),
		}
	}

	d.mm, d.mmKeyLines, d.mmKeyPtr = out, len(d.Lines), &d.Lines[0]

	return out
}

type minimapRow struct {
	Top   int
	Left  int
	Width int
}

type minimapBand struct {
	Top    int
	Height int
	Line   int
}

// minimapMark is a changed-line marker on the strip's left edge: one per
// bucket holding added/modified/deleted lines vs HEAD.
type minimapMark struct {
	Top    int
	Height int
	Class  string
}

type minimapView struct {
	Show     bool
	Right    int
	Width    int
	Height   int
	Rows     []minimapRow
	Bands    []minimapBand
	Marks    []minimapMark
	ThumbTop int
	ThumbH   int
}

// toggleMinimap flips the strip and saves the choice with the session.
func (a *App) toggleMinimap() {
	line := a.topSourceLine()
	a.minimapOn = !a.minimapOn
	if a.wrapNow() {
		a.viewportCols = a.codeCols()
	} else {
		a.viewportCols = 0
	}
	a.persistSession()
	if doc := a.activeDoc(); doc != nil && a.mode == "explorer" {
		a.scrollTo(a.rowOfLine(doc, a.activeGroup(), line) * a.zx(rowH))

		return
	}

	a.refresh()
}

// minimapShows reports whether group currently displays the minimap strip.
func (a *App) minimapShows(group int) bool {
	if !a.minimapOn || a.mode != "explorer" {
		return false
	}

	doc := a.groupDoc(group)
	if doc == nil || doc.Image != nil || len(doc.Lines) == 0 {
		return false
	}

	// The preview flag persists across files by design; only an actually
	// previewed Markdown group hides the strip.
	if a.previewActive(group, doc) {
		return false
	}

	return a.bodyHeight() >= a.zx(minimapRowPx)*8
}

// minimapReserveWidth returns the horizontal space reserved for group's
// minimap strip and its gap to the scrollbar rail, or 0 when hidden.
func (a *App) minimapReserveWidth(group int) int {
	if !a.minimapShows(group) {
		return 0
	}

	return a.zx(minimapW) + a.zx(minimapRight)
}

// minimapFor builds the strip for one editor group, or an empty view when it
// is off or the group shows no text.
func (a *App) minimapFor(group int) minimapView {
	if !a.minimapShows(group) {
		return minimapView{}
	}

	doc := a.groupDoc(group)
	height := a.groupBodyHeight(group)
	rowPx := a.zx(minimapRowPx)

	density := doc.minimapDensity()
	total := len(density)
	buckets := min(total, height/rowPx)
	perBucket := (total + buckets - 1) / buckets
	buckets = (total + perBucket - 1) / perBucket

	// Bars sit at a fixed rowPx pitch per line. The strip only grows to the
	// full body height once the file outgrows it; a short file clusters at
	// the top instead of stretching one bar per line over the whole strip.
	extent := min(height, total*rowPx)

	view := minimapView{Show: true, Right: a.zx(minimapRight), Width: a.zx(minimapW), Height: extent}
	px := a.zx(minimapIndentPx)

	for b := range buckets {
		from, to := b*perBucket, min((b+1)*perBucket, total)

		var indent, length, n int

		for _, line := range density[from:to] {
			if line.length == 0 {
				continue
			}

			indent += int(line.indent)
			length += int(line.length)
			n++
		}

		if n == 0 {
			continue
		}

		left := min(indent/n*px, view.Width-px*4)
		width := max(min(length/n*px+px, view.Width-left-px), px)

		view.Rows = append(view.Rows, minimapRow{Top: b * extent / buckets, Left: left, Width: width})
	}

	// Left-edge marks for lines changed vs HEAD, same change set the editor
	// gutter uses. One mark per bucket, worst kind wins.
	if changes := a.changedLinesFor(doc.Path); len(changes) > 0 {
		rank := func(k inlineKind) int {
			switch k {
			case inlineDeleted:
				return 3
			case inlineModified:
				return 2
			case inlineAdded:
				return 1
			}
			return 0
		}
		byBucket := map[int]inlineKind{}
		for ln, ch := range changes {
			if rank(ch.Kind) == 0 {
				continue
			}
			b := min(max((ln-1)/perBucket, 0), buckets-1)
			if rank(ch.Kind) > rank(byBucket[b]) {
				byBucket[b] = ch.Kind
			}
		}
		markClass := map[inlineKind]string{
			inlineAdded:    "mm-add",
			inlineModified: "mm-mod",
			inlineDeleted:  "mm-del",
		}
		markH := max(extent/buckets, rowPx)
		bs := make([]int, 0, len(byBucket))
		for b := range byBucket {
			bs = append(bs, b)
		}
		sort.Ints(bs)
		for _, b := range bs {
			view.Marks = append(view.Marks, minimapMark{Top: b * extent / buckets, Height: markH, Class: markClass[byBucket[b]]})
		}
	}

	bands := min(minimapBands, buckets)
	for i := range bands {
		from := i * total / bands
		view.Bands = append(view.Bands, minimapBand{Top: i * extent / bands, Height: extent/bands + 1, Line: from})
	}

	top := a.lineOfRow(doc, group, a.hoverScrollY(group)/a.zx(rowH))
	visible := max(height/a.zx(rowH), 1)

	view.ThumbTop = min(top*extent/total, extent-rowPx)
	view.ThumbH = max(min(visible*extent/total, extent-view.ThumbTop), min(rowPx*2, extent-view.ThumbTop))

	return view
}

// minimapJump scrolls the group under the click so the band's line is near
// the top of the view.
func (a *App) minimapJump(action string) {
	rest := strings.TrimPrefix(action, "minimap:")

	if line, err := strconv.Atoi(rest); err == nil && line >= 0 {
		a.scrollToSourceLine(line)
	}
}

// startMinimapDrag begins a vertical scrub drag on group's minimap strip.
func (a *App) startMinimapDrag(group int) bool {
	mm := a.minimapFor(group)
	limit, offset := a.scrollBounds(group)
	if !mm.Show || limit <= 0 || mm.Height <= 0 {
		return false
	}

	travel := mm.Height - mm.ThumbH
	if travel <= 0 {
		travel = mm.Height
	}
	travel = int(float64(travel) * minimapDragGear)

	a.minimapDrag = editorScrollDrag{active: true, group: group, start: offset, limit: limit, travel: travel, last: offset}

	return true
}

// moveMinimapDrag updates the dragged group's scroll offset from dy.
func (a *App) moveMinimapDrag(ctx context.Context, dy float64) error {
	return a.moveScrollDrag(ctx, &a.minimapDrag, dy)
}
