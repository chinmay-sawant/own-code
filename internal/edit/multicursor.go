package edit

import (
	"slices"
	"unicode/utf8"
)

// CursorSet holds an ordered, normalized set of non-overlapping selections
// and the index of the primary selection.
type CursorSet struct {
	Selections []TextSelection
	Primary    int
}

// SingleCursor builds a CursorSet holding one selection as primary.
func SingleCursor(sel TextSelection) CursorSet {
	return CursorSet{
		Selections: []TextSelection{sel},
		Primary:    0,
	}
}

// IsMulti reports whether more than one cursor or selection is active.
func (cs CursorSet) IsMulti() bool {
	return len(cs.Selections) > 1
}

// PrimarySelection returns the primary selection, or a zero selection when empty.
func (cs CursorSet) PrimarySelection() TextSelection {
	if len(cs.Selections) == 0 {
		return TextSelection{}
	}

	return cs.Selections[ClampPos(cs.Primary, len(cs.Selections)-1)]
}

type normalizedItem struct {
	sel     TextSelection
	start   int
	end     int
	primary bool
}

// Normalize clamps every selection to [0, n], sorts them by start then end
// offset, merges overlapping selections (and collapsed carets touching a
// selection), and keeps Primary pointing at a valid entry.
func (cs CursorSet) Normalize(n int) CursorSet {
	if n < 0 {
		n = 0
	}
	if len(cs.Selections) == 0 {
		return CursorSet{}
	}

	primaryIdx := ClampPos(cs.Primary, len(cs.Selections)-1)
	items := make([]normalizedItem, len(cs.Selections))
	for i, sel := range cs.Selections {
		clamped := TextSelection{
			Anchor: ClampPos(sel.Anchor, n),
			Caret:  ClampPos(sel.Caret, n),
		}
		start, end := clamped.Range(n)
		items[i] = normalizedItem{
			sel:     clamped,
			start:   start,
			end:     end,
			primary: i == primaryIdx,
		}
	}

	slices.SortStableFunc(items, func(a, b normalizedItem) int {
		if a.start != b.start {
			return a.start - b.start
		}

		return a.end - b.end
	})

	merged := make([]normalizedItem, 0, len(items))
	for _, cur := range items {
		if len(merged) == 0 {
			merged = append(merged, cur)

			continue
		}

		prev := &merged[len(merged)-1]
		if !selectionsMerge(prev.start, prev.end, cur.start, cur.end) {
			merged = append(merged, cur)

			continue
		}

		mergedStart := min(prev.start, cur.start)
		mergedEnd := max(prev.end, cur.end)
		backward := shouldPreserveBackward(prev, cur)
		prev.start = mergedStart
		prev.end = mergedEnd
		prev.primary = prev.primary || cur.primary
		if backward {
			prev.sel = TextSelection{Anchor: mergedEnd, Caret: mergedStart}
		} else {
			prev.sel = TextSelection{Anchor: mergedStart, Caret: mergedEnd}
		}
	}

	out := make([]TextSelection, len(merged))
	outPrimary := 0
	for i, item := range merged {
		out[i] = item.sel
		if item.primary {
			outPrimary = i
		}
	}

	return CursorSet{
		Selections: out,
		Primary:    outPrimary,
	}
}

func selectionsMerge(aStart, aEnd, bStart, bEnd int) bool {
	if bStart < aEnd {
		return true
	}

	return (aStart == aEnd || bStart == bEnd) && bStart <= aEnd
}

func shouldPreserveBackward(prev *normalizedItem, cur normalizedItem) bool {
	if cur.primary {
		return cur.sel.Anchor > cur.sel.Caret
	}
	if prev.primary {
		return prev.sel.Anchor > prev.sel.Caret
	}

	return prev.sel.Anchor > prev.sel.Caret
}

// AddCursorAbove adds a collapsed cursor on the line above each active cursor,
// clamping its column to the target line length.
func AddCursorAbove(text string, cs CursorSet) CursorSet {
	return addCursorVertical(text, cs, -1)
}

// AddCursorBelow adds a collapsed cursor on the line below each active cursor,
// clamping its column to the target line length.
func AddCursorBelow(text string, cs CursorSet) CursorSet {
	return addCursorVertical(text, cs, 1)
}

func addCursorVertical(text string, cs CursorSet, delta int) CursorSet {
	n := utf8.RuneCountInString(text)
	if len(cs.Selections) == 0 {
		cs = SingleCursor(TextSelection{})
	} else {
		cs = cs.Normalize(n)
	}

	lines := SelectionLines(text)
	sels := make([]TextSelection, 0, len(cs.Selections)*2)
	sels = append(sels, cs.Selections...)

	bestNew := -1
	for _, sel := range cs.Selections {
		line, col := PointForOffset(text, sel.Caret)
		targetLine := line + delta
		if targetLine < 0 || targetLine >= len(lines) {
			continue
		}

		offset := OffsetAtPoint(lines, targetLine, col)
		if containsOffset(cs.Selections, offset, n) {
			continue
		}

		sels = append(sels, TextSelection{Anchor: offset, Caret: offset})
		if bestNew < 0 || (delta < 0 && offset < bestNew) || (delta > 0 && offset > bestNew) {
			bestNew = offset
		}
	}

	primary := cs.Primary
	if bestNew >= 0 {
		for i, sel := range sels {
			if sel.Anchor == bestNew && sel.Caret == bestNew {
				primary = i

				break
			}
		}
	}

	return (CursorSet{Selections: sels, Primary: primary}).Normalize(n)
}

func containsOffset(sels []TextSelection, offset, n int) bool {
	for _, sel := range sels {
		start, end := sel.Range(n)
		if offset >= start && offset <= end {
			return true
		}
	}

	return false
}

// ColumnSelection builds a rectangular box selection across lines
// [minLine..maxLine] and columns [minCol..maxCol], clamping columns per line.
func ColumnSelection(text string, startLine, startCol, endLine, endCol int) CursorSet {
	lines := SelectionLines(text)
	startLine = ClampPos(startLine, len(lines)-1)
	endLine = ClampPos(endLine, len(lines)-1)
	if startCol < 0 {
		startCol = 0
	}
	if endCol < 0 {
		endCol = 0
	}

	minLine, maxLine := min(startLine, endLine), max(startLine, endLine)
	minCol, maxCol := min(startCol, endCol), max(startCol, endCol)
	reverseCol := endCol < startCol

	sels := make([]TextSelection, 0, maxLine-minLine+1)
	for line := minLine; line <= maxLine; line++ {
		lineLen := utf8.RuneCountInString(lines[line].Text)
		c0 := min(minCol, lineLen)
		c1 := min(maxCol, lineLen)
		o0 := lines[line].Start + c0
		o1 := lines[line].Start + c1
		if reverseCol {
			sels = append(sels, TextSelection{Anchor: o1, Caret: o0})
		} else {
			sels = append(sels, TextSelection{Anchor: o0, Caret: o1})
		}
	}

	primary := 0
	if endLine >= startLine && len(sels) > 0 {
		primary = len(sels) - 1
	}

	return (CursorSet{Selections: sels, Primary: primary}).Normalize(utf8.RuneCountInString(text))
}

// AddNextOccurrence selects the word under the primary caret when collapsed,
// or finds the next wrapping occurrence of the primary selection and adds it
// to the CursorSet.
func AddNextOccurrence(text string, cs CursorSet) (CursorSet, bool) {
	runes := []rune(text)
	n := len(runes)
	if len(cs.Selections) == 0 {
		cs = SingleCursor(TextSelection{})
	} else {
		cs = cs.Normalize(n)
	}

	primaryIdx := ClampPos(cs.Primary, len(cs.Selections)-1)
	primary := cs.Selections[primaryIdx]
	pStart, pEnd := primary.Range(n)

	if pStart == pEnd {
		ws, we := wordAtOffset(runes, pStart)
		if ws == we {
			return cs, false
		}

		sels := slices.Clone(cs.Selections)
		sels[primaryIdx] = TextSelection{Anchor: ws, Caret: we}

		return (CursorSet{Selections: sels, Primary: primaryIdx}).Normalize(n), true
	}

	needle := runes[pStart:pEnd]
	matchStart, found := findNextUnselected(runes, needle, pEnd, cs.Selections, n)
	if !found {
		return cs, false
	}

	match := TextSelection{Anchor: matchStart, Caret: matchStart + len(needle)}
	sels := make([]TextSelection, len(cs.Selections)+1)
	copy(sels, cs.Selections)
	sels[len(cs.Selections)] = match

	return (CursorSet{Selections: sels, Primary: len(cs.Selections)}).Normalize(n), true
}

// SelectAllOccurrences selects every non-overlapping match of the primary
// selection, or of the word under the primary caret if collapsed.
func SelectAllOccurrences(text string, cs CursorSet) (CursorSet, int) {
	runes := []rune(text)
	n := len(runes)
	if len(cs.Selections) == 0 {
		cs = SingleCursor(TextSelection{})
	} else {
		cs = cs.Normalize(n)
	}

	primary := cs.PrimarySelection()
	pStart, pEnd := primary.Range(n)
	var needle []rune
	if pStart < pEnd {
		needle = runes[pStart:pEnd]
	} else {
		ws, we := wordAtOffset(runes, pStart)
		if ws == we {
			return cs, 0
		}
		needle = runes[ws:we]
		pStart = ws
	}

	if len(needle) == 0 {
		return cs, 0
	}

	var sels []TextSelection
	primaryIdx := 0
	for i := 0; i <= n-len(needle); {
		if slices.Equal(runes[i:i+len(needle)], needle) {
			if i <= pStart && pStart <= i+len(needle) {
				primaryIdx = len(sels)
			}
			sels = append(sels, TextSelection{Anchor: i, Caret: i + len(needle)})
			i += len(needle)

			continue
		}

		i++
	}

	if len(sels) == 0 {
		return cs, 0
	}

	return (CursorSet{Selections: sels, Primary: primaryIdx}).Normalize(n), len(sels)
}

func wordAtOffset(runes []rune, offset int) (int, int) {
	n := len(runes)
	offset = ClampPos(offset, n)

	idx := -1
	if offset < n && IsWordRune(runes[offset]) {
		idx = offset
	} else if offset > 0 && IsWordRune(runes[offset-1]) {
		idx = offset - 1
	}
	if idx < 0 {
		return offset, offset
	}

	start, end := idx, idx+1
	for start > 0 && IsWordRune(runes[start-1]) {
		start--
	}
	for end < n && IsWordRune(runes[end]) {
		end++
	}

	return start, end
}

func findNextUnselected(runes, needle []rune, from int, existing []TextSelection, n int) (int, bool) {
	m := len(needle)
	if m == 0 || m > n {
		return 0, false
	}

	checkAt := func(pos int) bool {
		if !slices.Equal(runes[pos:pos+m], needle) {
			return false
		}

		return !overlapsExisting(existing, pos, pos+m, n)
	}

	for i := from; i <= n-m; {
		if checkAt(i) {
			return i, true
		}
		i++
	}

	limit := min(from, n-m+1)
	for i := 0; i < limit; i++ {
		if checkAt(i) {
			return i, true
		}
	}

	return 0, false
}

func overlapsExisting(existing []TextSelection, start, end, n int) bool {
	for _, sel := range existing {
		s, e := sel.Range(n)
		if start < e && s < end {
			return true
		}
	}

	return false
}

type multiEditOp struct {
	index   int
	sel     TextSelection
	edit    Edit
	insLen  int
	primary bool
	skipped bool
}

// ApplyMultiEdit builds one Edit per cursor, applies non-overlapping edits from
// highest offset to lowest offset so earlier offsets stay valid, and maps
// every cursor to its new position.
func ApplyMultiEdit(text string, cs CursorSet, fn func(sel TextSelection) Edit) (string, CursorSet) {
	runes := []rune(text)
	n := len(runes)
	if len(cs.Selections) == 0 || fn == nil {
		return text, cs
	}

	cs = cs.Normalize(n)
	ops := make([]multiEditOp, len(cs.Selections))
	for i, sel := range cs.Selections {
		e := fn(sel)
		e.Start = ClampPos(e.Start, n)
		e.End = ClampPos(e.End, n)
		if e.End < e.Start {
			e.End = e.Start
		}
		ops[i] = multiEditOp{
			index:   i,
			sel:     sel,
			edit:    e,
			insLen:  utf8.RuneCountInString(e.Text),
			primary: i == cs.Primary,
		}
	}

	slices.SortStableFunc(ops, func(a, b multiEditOp) int {
		if a.edit.Start != b.edit.Start {
			return a.edit.Start - b.edit.Start
		}
		if a.edit.End != b.edit.End {
			return a.edit.End - b.edit.End
		}

		return a.index - b.index
	})

	lastEnd := -1
	for i := range ops {
		if i > 0 && ops[i].edit.Start < lastEnd {
			ops[i].skipped = true

			continue
		}
		lastEnd = ops[i].edit.End
	}

	buf := slices.Clone(runes)
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if op.skipped || (op.edit.Start == op.edit.End && op.edit.Text == "") {
			continue
		}

		ins := []rune(op.edit.Text)
		next := make([]rune, 0, len(buf)-(op.edit.End-op.edit.Start)+len(ins))
		next = append(next, buf[:op.edit.Start]...)
		next = append(next, ins...)
		next = append(next, buf[op.edit.End:]...)
		buf = next
	}

	out := make([]TextSelection, len(ops))
	primary := 0
	for i, op := range ops {
		var mapped TextSelection
		if !op.skipped && (op.edit.Start != op.edit.End || op.edit.Text != "") {
			pos := op.edit.Start + op.insLen
			mapped = TextSelection{Anchor: pos, Caret: pos}
		} else {
			mapped = op.sel
		}

		for j := i - 1; j >= 0; j-- {
			prev := ops[j]
			if prev.skipped || (prev.edit.Start == prev.edit.End && prev.edit.Text == "") {
				continue
			}

			mapped.Anchor = prev.edit.MapOffset(mapped.Anchor)
			mapped.Caret = prev.edit.MapOffset(mapped.Caret)
		}

		out[i] = mapped
		if op.primary {
			primary = i
		}
	}

	return string(buf), (CursorSet{Selections: out, Primary: primary}).Normalize(len(buf))
}
