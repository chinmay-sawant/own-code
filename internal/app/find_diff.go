package app

import (
	"sort"
	"strings"
)

// In a diff, findHit.Line is an index into currentDiffRows (the source rows,
// before wrapping) and Side says which cell of a split row holds the match.
const (
	findLeft  = 0
	findRight = 1
	// findNarrowW is the pane width under which the diff header holds only
	// the find bar, so its count and buttons are not clipped away.
	findNarrowW = 560
)

// diffFindKey identifies the rows the diff hits were indexed from.
type diffFindKey struct {
	source string
	path   string
	gen    uint64
	first  *diffRow
	n      int
}

func (a *App) diffFindKeyNow() diffFindKey {
	rows := a.currentDiffRows()
	key := diffFindKey{source: a.diffSource, path: a.diffViewPath(), gen: a.diffRowsGen, n: len(rows)}
	if len(rows) > 0 {
		key.first = &rows[0]
	}

	return key
}

// syncFind drops or rebuilds hits that no longer describe what is on screen.
func (a *App) syncFind() {
	if !a.findOpen {
		return
	}

	want := "explorer"
	if a.findDiff {
		want = "changes"
	}

	if a.mode != want {
		a.resetFind()

		return
	}

	if !a.findDiff {
		doc, moved := a.findDoc(), a.findGroup() != a.findPane
		// Focus went to a pane with nothing to hold the bar.
		if moved && doc == nil {
			a.resetFind()

			return
		}

		if doc != nil && (moved || doc.Path != a.findPath) {
			a.reindexFind()
			a.findSeenY = -1
			if len(a.findHits) > 0 {
				a.findIndex = a.findFrom(a.findTop())
			}
		}

		return
	}

	key := a.diffFindKeyNow()
	if key == a.findKey {
		return
	}

	// The same file redrawn keeps the same match; another file starts from
	// what is on screen. buildView is drawing, so nothing scrolls here.
	same := key.source == a.findKey.source && key.path == a.findKey.path
	mark, index := a.findMark, a.findIndex
	a.reindexFind()

	if !same {
		mark.ok = false
		// Enter shows this match first when it is off screen.
		a.findSeenY = -1
	} else {
		a.findSeenY = a.findScrollY()
	}

	if len(a.findHits) == 0 {
		// Rows still loading keep the mark for when they return.
		if !same {
			a.findMark = findMark{}
		}

		return
	}

	if at, ok := a.findMarked(mark); mark.ok && ok {
		a.findIndex = at
	} else if mark.ok && index < len(a.findHits) {
		a.findIndex = index
	} else {
		a.findIndex = a.findFrom(a.findTop())
	}

	hit := a.findHits[a.findIndex]
	a.findAnchor = findPlace{hit.Line, hit.Start}
	a.findMark = a.markOf(hit)
}

// indexDiffHits matches the text of every added, removed and context line. A
// context line of a split diff is on both sides and counts once.
func (a *App) indexDiffHits(m *matcher) {
	for i, row := range a.currentDiffRows() {
		if row.Kind == rowExpand || row.Hunk != "" {
			continue
		}

		if row.Kind != "split" {
			a.addDiffHits(m, i, findLeft, row.Left)

			continue
		}

		if !row.LeftNone && !row.LeftPad {
			a.addDiffHits(m, i, findLeft, row.Left)
		}

		if diffChangedRow(row) && !row.RightNone && !row.RightPad {
			a.addDiffHits(m, i, findRight, row.Right)
		}
	}
}

func (a *App) addDiffHits(m *matcher, row, side int, segs []segment) {
	text := ""
	if len(segs) == 1 {
		text = segs[0].Text
	} else {
		var b strings.Builder
		for _, seg := range segs {
			b.WriteString(seg.Text)
		}
		text = b.String()
	}

	for _, span := range m.spansInLine([]rune(text)) {
		a.findHits = append(a.findHits, findHit{Line: row, Side: side, Start: span.Start, End: span.End})
	}
}

// diffRowStarts is the display index of each source row. A wrapped row's later
// pieces carry one of the continuation flags.
func (a *App) diffRowStarts(display []diffRow) []int {
	if len(display) == 0 {
		return nil
	}

	if a.findStartsFor == &display[0] && a.findStartsN == len(display) {
		return a.findStarts
	}

	starts := make([]int, 0, len(display))
	for i := range display {
		if !display[i].Cont && !display[i].LeftCont && !display[i].RightCont {
			starts = append(starts, i)
		}
	}

	a.findStarts, a.findStartsFor, a.findStartsN = starts, &display[0], len(display)

	return starts
}

// markDiffFindRows marks the matches on visible, the copy of display[start:].
// markRange returns new slices, so the cached rows stay clean.
func (a *App) markDiffFindRows(display, visible []diffRow, start int) {
	if !a.findOpen || !a.findDiff || len(a.findHits) == 0 {
		return
	}

	source := a.currentDiffRows()
	starts := a.diffRowStarts(display)

	for i := range visible {
		row := &visible[i]
		if row.Kind == rowExpand || row.Hunk != "" {
			continue
		}

		line := sort.SearchInts(starts, start+i+1) - 1
		if line < 0 || line >= len(source) {
			continue
		}

		src := &source[line]
		leftAt := row.EditStart - src.EditStart
		if row.Kind == "split" {
			leftAt = row.EditStartL - src.EditStartL
		}

		rightAt := row.EditStart - src.EditStart
		context := row.Kind == "split" && !diffChangedRow(*src)

		first := sort.Search(len(a.findHits), func(h int) bool { return a.findHits[h].Line >= line })
		for h := first; h < len(a.findHits) && a.findHits[h].Line == line; h++ {
			hit := a.findHits[h]
			class := "find-hit"
			if h == a.findIndex {
				class += " find-cur"
			}

			if hit.Side == findLeft {
				row.Left = markRange(row.Left, max(hit.Start-leftAt, 0), hit.End-leftAt, class)
			}

			if hit.Side == findRight || context {
				row.Right = markRange(row.Right, max(hit.Start-rightAt, 0), hit.End-rightAt, class)
			}
		}
	}
}

// diffHitRow is the display row on which a hit starts.
func (a *App) diffHitRow(hit findHit) int {
	display := a.diffDisplayRows()
	starts := a.diffRowStarts(display)
	source := a.currentDiffRows()
	if hit.Line >= len(starts) || hit.Line >= len(source) {
		return 0
	}

	row := starts[hit.Line]
	for next := row + 1; next < len(display); next++ {
		piece := display[next]
		at := piece.EditStart - source[hit.Line].EditStart
		cont := piece.Cont || piece.RightCont
		if piece.Kind == "split" && hit.Side == findLeft {
			at = piece.EditStartL - source[hit.Line].EditStartL
			cont = piece.LeftCont
		}

		if !cont || at > hit.Start {
			break
		}

		row = next
	}

	return row
}
