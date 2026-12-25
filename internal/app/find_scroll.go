package app

import (
	"sort"
	"strconv"
	"strings"
)

// findPlace is a position in the searched text: a source line (a source row
// index in a diff) and a rune column.
type findPlace struct{ line, col int }

// findMark names the current diff match by what it is on rather than by its
// row index, which moves when lines are expanded or the file reloads.
type findMark struct {
	ok   bool
	old  bool
	no   int
	col  int
	text string
}

// findScrollY is the vertical offset of the group the bar searches.
func (a *App) findScrollY() int {
	if a.split && a.findGroup() != 0 {
		return a.groupScrollY(a.findGroup())
	}

	return a.scrollY
}

// findWindow is the fully visible rows [first, first+n) out of total: the
// pinned headers and the file navigator pill are already left out.
func (a *App) findWindow(total int) (int, int) {
	if a.findDiff {
		first, end, _ := a.windowSlice(total)

		return first, end - first
	}

	group := a.findGroup()
	reserve := len(a.stickyForPane(group))
	var first, end int
	if a.split && (a.splitAxis != splitAxisHorizontal || group >= 2) {
		first, end, _ = a.windowSliceForGroupReserve(group, total, reserve)
	} else {
		first, end, _ = a.windowSliceReserve(group, total, reserve)
	}

	return first, end - first
}

// findPreview reports that the active document shows as rendered Markdown.
func (a *App) findPreview(doc *fileDoc) bool {
	return a.preview && doc.Lang == langMarkdown && len(doc.PreviewLine) > 0
}

// findTop is the first place at the top of the visible text.
func (a *App) findTop() findPlace {
	if a.findDiff {
		display := a.diffDisplayRows()
		source := a.currentDiffRows()
		first, _ := a.findWindow(len(display))
		if first >= len(display) {
			return findPlace{}
		}

		line := sort.SearchInts(a.diffRowStarts(display), first+1) - 1
		if line < 0 || line >= len(source) {
			return findPlace{}
		}

		row := &display[first]
		col := row.EditStart - source[line].EditStart
		if row.Kind == "split" {
			col = min(col, row.EditStartL-source[line].EditStartL)
		}

		return findPlace{line, col}
	}

	doc := a.findDoc()
	if doc == nil {
		return findPlace{}
	}

	if a.findPreview(doc) {
		first, _ := a.findWindow(len(doc.Preview))
		for i := first; i < len(doc.Preview); i++ {
			if doc.Preview[i].No > 0 {
				return findPlace{line: doc.Preview[i].Line - 1}
			}
		}

		return findPlace{}
	}

	if plan := a.rowPlan(doc, a.findGroup()); plan != nil {
		first, _ := a.findWindow(len(plan.Rows))
		// The wrapped view starts on a whole line.
		return findPlace{line: plan.lineAt(first)}
	}

	first, _ := a.findWindow(len(doc.Lines))

	return findPlace{line: first}
}

// findFrom is the first hit at or after place, wrapping to the first hit.
func (a *App) findFrom(place findPlace) int {
	i := sort.Search(len(a.findHits), func(h int) bool {
		hit := a.findHits[h]

		return hit.Line > place.line || hit.Line == place.line && hit.Start >= place.col
	})
	if i == len(a.findHits) {
		return 0
	}

	return i
}

// seekFind makes the first match from the anchor current and shows it. The
// anchor stays while the query is edited, unless the view moved since.
func (a *App) seekFind() {
	if y := a.findScrollY(); y != a.findSeenY {
		a.findAnchor = a.findTop()
		a.findSeenY = y
	}

	if len(a.findHits) == 0 {
		a.findMark = findMark{}

		return
	}

	a.findIndex = a.findFrom(a.findAnchor)
	a.revealHit()
}

// stepFind moves delta matches and shows the new one. If the view was moved
// away from the current match, it restarts from what is on screen.
func (a *App) stepFind(delta int) {
	n := len(a.findHits)
	if n == 0 {
		return
	}

	if a.findScrollY() != a.findSeenY && !a.hitShown(a.findHits[a.findIndex]) {
		a.findIndex = a.findFrom(a.findTop())
		if delta < 0 {
			a.findIndex = (a.findIndex + n - 1) % n
		}
	} else {
		a.findIndex = (a.findIndex + delta + n) % n
	}

	a.revealHit()
	hit := a.findHits[a.findIndex]
	a.findAnchor = findPlace{hit.Line, hit.Start}
}

// hitRow is the display row on which a hit starts, and the row count.
func (a *App) hitRow(hit findHit) (int, int) {
	if a.findDiff {
		return a.diffHitRow(hit), len(a.diffDisplayRows())
	}

	doc := a.findDoc()
	if doc == nil || hit.Line >= len(doc.Lines) {
		return 0, 0
	}

	if a.findPreview(doc) {
		row := hit.Line
		if hit.Line < len(doc.PreviewLine) && doc.PreviewLine[hit.Line] >= 0 {
			row = doc.PreviewLine[hit.Line]
		}

		return row, len(doc.Preview)
	}

	doc.revealLine(hit.Line)
	plan := a.rowPlan(doc, a.findGroup())
	if plan == nil {
		return hit.Line, len(doc.Lines)
	}

	row := plan.firstRow(hit.Line)
	for row+1 < len(plan.Rows) && plan.Rows[row+1].Line == hit.Line && plan.Rows[row+1].Start <= hit.Start {
		row++
	}

	return row, len(plan.Rows)
}

// findColumns is the text width of an unwrapped cell holding a hit.
func (a *App) findColumns() int {
	if !a.findDiff {
		return a.codeColsForGroup(a.findGroup())
	}

	unified, split := a.diffColumns()
	if a.diffSplit {
		return split
	}

	return unified
}

// findUnwrapped reports that the searched text can scroll sideways.
func (a *App) findUnwrapped() bool {
	if a.findDiff {
		return !a.wrap
	}

	doc := a.findDoc()

	return doc != nil && !a.findPreview(doc) && !a.wrapForGroup(a.findGroup())
}

// sideShown reports that the columns of a hit are inside the cell.
func (a *App) sideShown(hit findHit) bool {
	if !a.findUnwrapped() {
		return true
	}

	x, cw := float64(a.scrollXFor(a.findGroup())), a.cellW("editor")

	return float64(hit.Start)*cw >= x && float64(hit.End)*cw <= x+float64(a.findColumns())*cw
}

// hitShown reports that a hit is fully visible.
func (a *App) hitShown(hit findHit) bool {
	row, total := a.hitRow(hit)
	first, n := a.findWindow(total)

	return row >= first && row < first+n && a.sideShown(hit)
}

// revealHit scrolls only as far as needed to show the current hit, leaving a
// third of the view above it. It does not redraw.
func (a *App) revealHit() {
	hit := a.findHits[a.findIndex]
	row, total := a.hitRow(hit)

	if first, n := a.findWindow(total); row < first || row >= first+n {
		a.setFindScrollY(max(0, row-n/3) * a.zx(rowH))
	}

	if !a.sideShown(hit) {
		a.showHitColumns(hit)
	}

	a.findSeenY = a.findScrollY()
	if a.findDiff {
		a.findMark = a.markOf(hit)
	}
}

func (a *App) setFindScrollY(y int) {
	group := a.findGroup()
	if !a.split || group == 0 {
		a.setScrollY(y)

		return
	}

	a.setGroupScrollY(group, a.clampGroupScroll(group, y))
}

// showHitColumns scrolls sideways: back to the line start when the hit fits
// there, otherwise with some text kept left of it.
func (a *App) showHitColumns(hit findHit) {
	cols, group := a.findColumns(), a.findGroup()
	col := 0
	if hit.End > cols {
		col = max(0, hit.Start-max(0, min(cols/3, cols-(hit.End-hit.Start))))
	}

	x := min(int(float64(col)*a.cellW("editor")), a.maxLineWidthFor(group))
	switch {
	case !a.split || a.mode != "explorer":
		a.scrollX = x
	case group < 2:
		a.scrollXGrp[group] = x
	default:
		if g := a.group(group); g != nil {
			g.ScrollX = x
		}
	}
}

// markOf describes one diff hit.
func (a *App) markOf(hit findHit) findMark {
	source := a.currentDiffRows()
	if hit.Line >= len(source) {
		return findMark{}
	}

	row := &source[hit.Line]
	segs, oldNo, newNo := row.Left, row.OldNo, row.NewNo
	if row.Kind == "split" {
		oldNo, newNo = row.LeftNo, row.RightNo
		if hit.Side == findRight {
			segs = row.Right
		}
	}

	// A removed line is named by its old number, every other by its new one.
	old := hit.Side == findLeft && (row.Kind == rowDel || row.Kind == "split" && row.LeftKind == rowDel)
	no := newNo
	if old {
		no = oldNo
	}

	var text strings.Builder
	for _, seg := range segs {
		text.WriteString(seg.Text)
	}

	n, _ := strconv.Atoi(no)

	return findMark{ok: true, old: old, no: n, col: hit.Start, text: text.String()}
}

// findMarked is the hit mark names in the rows as they are now: the same text
// and column at the nearest line number.
func (a *App) findMarked(mark findMark) (int, bool) {
	best, far := -1, 0
	for i, hit := range a.findHits {
		if hit.Start != mark.col {
			continue
		}

		got := a.markOf(hit)
		if got.old != mark.old || got.text != mark.text {
			continue
		}

		d := max(got.no-mark.no, mark.no-got.no)
		if best < 0 || d < far {
			best, far = i, d
		}
	}

	return best, best >= 0
}
