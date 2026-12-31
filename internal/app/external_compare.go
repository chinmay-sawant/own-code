package app

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"
)

// Side-by-side compare for the changed-on-disk prompt: the file as it is on
// disk (left) against the unsaved text in the editor (right). The rows reuse
// the diff view's split-row markup and classes, so they look like a diff.
//
// The line diff trims the common head and tail, then runs a longest-common-
// subsequence table over what is left. A table over a huge middle would cost
// too much memory and time, so past compareMaxCells the middle is shown as one
// replaced block instead of aligned lines: coarser, never wrong.

const (
	// compareContext is the unchanged lines kept around each change.
	compareContext = 2
	// compareMaxCells bounds the LCS table (rows x columns).
	compareMaxCells = 4_000_000
	// compareVisible is how many rows the panel shows at once.
	compareVisible = 12
)

// compareRow is one rendered row of the compare panel. Gap is set on a
// separator row standing for a run of unchanged lines; Left/Right hold the
// text of a split row, with LeftPad/RightPad marking the empty side of a
// line that exists only on the other.
type compareRow struct {
	Gap       string
	LeftNo    string
	RightNo   string
	Left      string
	Right     string
	LeftHTML  template.HTML
	RightHTML template.HTML
	LeftKind  string
	RightKind string
	LeftPad   bool
	RightPad  bool
}

type cmpOpKind int

const (
	cmpEqual cmpOpKind = iota
	cmpDel
	cmpAdd
)

type cmpOp struct {
	kind        cmpOpKind
	left, right int // 0-based line indexes, -1 when the side has none
	text        string
}

// compareLines splits text into display lines: CRLF folded, one final newline
// dropped, tabs expanded the way the editor shows them.
func compareLines(text string) []string {
	if text == "" {
		return nil
	}

	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = expandTabs(line)
	}

	return lines
}

// diffOps aligns two line lists into equal, deleted (only on the left), and
// added (only on the right) operations, in file order.
func diffOps(left, right []string) []cmpOp {
	head := 0
	for head < len(left) && head < len(right) && left[head] == right[head] {
		head++
	}

	tail := 0
	for tail < len(left)-head && tail < len(right)-head &&
		left[len(left)-1-tail] == right[len(right)-1-tail] {
		tail++
	}

	ops := make([]cmpOp, 0, len(left)+len(right))

	for i := 0; i < head; i++ {
		ops = append(ops, cmpOp{kind: cmpEqual, left: i, right: i, text: left[i]})
	}

	ml, mr := left[head:len(left)-tail], right[head:len(right)-tail]
	ops = append(ops, diffMiddle(ml, mr, head)...)

	for i := 0; i < tail; i++ {
		l, r := len(left)-tail+i, len(right)-tail+i
		ops = append(ops, cmpOp{kind: cmpEqual, left: l, right: r, text: left[l]})
	}

	return ops
}

// diffMiddle aligns the part between the common head and tail. offset is the
// head length, added back so indexes are file-relative.
func diffMiddle(left, right []string, offset int) []cmpOp {
	var ops []cmpOp

	if len(left) == 0 || len(right) == 0 || len(left)*len(right) > compareMaxCells {
		// One side is empty, or the table would be too big: a replaced block.
		for i, text := range left {
			ops = append(ops, cmpOp{kind: cmpDel, left: offset + i, right: -1, text: text})
		}

		for j, text := range right {
			ops = append(ops, cmpOp{kind: cmpAdd, left: -1, right: offset + j, text: text})
		}

		return ops
	}

	// lcs[i][j] is the length of the LCS of left[i:] and right[j:].
	cols := len(right) + 1
	lcs := make([]int32, (len(left)+1)*cols)

	for i := len(left) - 1; i >= 0; i-- {
		for j := len(right) - 1; j >= 0; j-- {
			if left[i] == right[j] {
				lcs[i*cols+j] = lcs[(i+1)*cols+j+1] + 1
			} else {
				lcs[i*cols+j] = max(lcs[(i+1)*cols+j], lcs[i*cols+j+1])
			}
		}
	}

	i, j := 0, 0
	for i < len(left) && j < len(right) {
		switch {
		case left[i] == right[j]:
			ops = append(ops, cmpOp{kind: cmpEqual, left: offset + i, right: offset + j, text: left[i]})
			i++
			j++
		case lcs[(i+1)*cols+j] >= lcs[i*cols+j+1]:
			ops = append(ops, cmpOp{kind: cmpDel, left: offset + i, right: -1, text: left[i]})
			i++
		default:
			ops = append(ops, cmpOp{kind: cmpAdd, left: -1, right: offset + j, text: right[j]})
			j++
		}
	}

	for ; i < len(left); i++ {
		ops = append(ops, cmpOp{kind: cmpDel, left: offset + i, right: -1, text: left[i]})
	}

	for ; j < len(right); j++ {
		ops = append(ops, cmpOp{kind: cmpAdd, left: -1, right: offset + j, text: right[j]})
	}

	return ops
}

// buildCompareRows renders the comparison of disk text and unsaved text as
// split rows: changed blocks pair their deleted and added lines side by side,
// with compareContext unchanged lines around them and a separator for longer
// unchanged runs. It returns the rows and how many lines differ.
func buildCompareRows(disk, mine string) ([]compareRow, int) {
	ops := diffOps(compareLines(disk), compareLines(mine))

	var (
		rows    []compareRow
		differs int
	)

	for i := 0; i < len(ops); {
		if ops[i].kind != cmpEqual {
			// A changed block: collect its deletions and additions.
			var dels, adds []cmpOp

			for i < len(ops) && ops[i].kind != cmpEqual {
				if ops[i].kind == cmpDel {
					dels = append(dels, ops[i])
				} else {
					adds = append(adds, ops[i])
				}

				i++
			}

			differs += len(dels) + len(adds)

			for k := 0; k < max(len(dels), len(adds)); k++ {
				row := compareRow{LeftPad: k >= len(dels), RightPad: k >= len(adds)}

				if k < len(dels) {
					row.LeftNo, row.Left, row.LeftKind = strconv.Itoa(dels[k].left+1), dels[k].text, "del"
				}

				if k < len(adds) {
					row.RightNo, row.Right, row.RightKind = strconv.Itoa(adds[k].right+1), adds[k].text, "add"
				}

				rows = append(rows, row)
			}

			continue
		}

		// An unchanged run. Keep compareContext lines beside each change that
		// borders it and collapse the rest; a run with no change on either side
		// (the files are identical) shows nothing.
		start := i
		for i < len(ops) && ops[i].kind == cmpEqual {
			i++
		}

		run := ops[start:i]

		before, after := 0, 0
		if start > 0 {
			before = compareContext // lines that follow the change above
		}

		if i < len(ops) {
			after = compareContext // lines that lead into the change below
		}

		if before+after == 0 {
			continue
		}

		emit := func(op cmpOp) {
			rows = append(rows, compareRow{
				LeftNo: strconv.Itoa(op.left + 1), Left: op.text, LeftKind: "ctx",
				RightNo: strconv.Itoa(op.right + 1), Right: op.text, RightKind: "ctx",
			})
		}

		if before+after >= len(run) {
			for _, op := range run {
				emit(op)
			}

			continue
		}

		for _, op := range run[:before] {
			emit(op)
		}

		rows = append(rows, compareRow{Gap: gapText(len(run) - before - after)})

		for _, op := range run[len(run)-after:] {
			emit(op)
		}
	}

	return rows, differs
}

// styleCompareRows adds the same per-language tokens and changed-word
// emphasis used by the regular diff view. The rows keep their source text for
// comparisons and summaries; templates render only the escaped segments.
func styleCompareRows(rows []compareRow, lang string) {
	for i := range rows {
		row := &rows[i]
		if row.Gap != "" {
			continue
		}

		left := diffLine{Kind: ' ', Text: row.Left}
		right := diffLine{Kind: ' ', Text: row.Right}
		if row.LeftKind == "del" {
			left.Kind = '-'
		}
		if row.RightKind == "add" {
			right.Kind = '+'
		}

		if left.Kind == '-' && right.Kind == '+' {
			emphasizePair(&left, &right)
		}

		if !row.LeftPad {
			row.LeftHTML = compareSegmentsHTML(diffSegments(left, lang))
		}
		if !row.RightPad {
			row.RightHTML = compareSegmentsHTML(diffSegments(right, lang))
		}
	}
}

// compareSegmentsHTML escapes every token and its fixed syntax class before
// marking the result safe for the template's inline spans.
func compareSegmentsHTML(segs []segment) template.HTML {
	var b strings.Builder
	for _, seg := range segs {
		b.WriteString(`<span class="t-`)
		b.WriteString(html.EscapeString(seg.Class))
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(seg.Text))
		b.WriteString(`</span>`)
	}

	return template.HTML(b.String())
}

func gapText(n int) string {
	if n == 1 {
		return "⋯ 1 unchanged line"
	}

	return fmt.Sprintf("⋯ %d unchanged lines", n)
}

// extCompareState is the open comparison and its scroll window. Offset is the
// first visible row; Accum keeps the sub-row part of a wheel delta, so a
// trackpad moves the list once its fractions add up to a whole row.
type extCompareState struct {
	open    bool
	rows    []compareRow
	differs int
	offset  int
	accum   float64
}

// maxOffset is the last scroll position that still fills the window.
func (s *extCompareState) maxOffset() int {
	return max(0, len(s.rows)-compareVisible)
}

// scrollBy moves the window by rows (positive toward the end), clamped.
func (s *extCompareState) scrollBy(rows int) {
	s.offset = max(0, min(s.offset+rows, s.maxOffset()))
}

// wheelRows turns a wheel delta in rows into whole rows, keeping the fraction.
func (s *extCompareState) wheelRows(delta float64) int {
	s.accum += delta
	rows := int(s.accum)
	s.accum -= float64(rows)

	return rows
}

// window returns the visible rows and a one-line summary.
func (s *extCompareState) window() ([]compareRow, string) {
	s.offset = max(0, min(s.offset, s.maxOffset()))

	end := min(s.offset+compareVisible, len(s.rows))
	visible := s.rows[s.offset:end]

	switch {
	case len(s.rows) == 0:
		return nil, "The two versions have the same lines."
	case len(s.rows) <= compareVisible:
		return visible, fmt.Sprintf("%d differing lines.", s.differs)
	default:
		return visible, fmt.Sprintf("%d differing lines · rows %d-%d of %d.", s.differs, s.offset+1, end, len(s.rows))
	}
}

// openExternalCompare builds the comparison of the disk version, kept when the
// prompt opened, against the unsaved text, and shows it in the prompt.
func (a *App) openExternalCompare() {
	if !a.confirmOpen || a.confirmKind != confirmKindExternal {
		return
	}

	mine, _ := a.unsavedText(a.extPath)
	disk, _, _, _ := decodeText(a.extRaw)
	rows, differs := buildCompareRows(disk, mine)
	styleCompareRows(rows, languageOf(a.extPath))

	a.extCompare = extCompareState{open: true, rows: rows, differs: differs}
	a.refresh()
}

// closeExternalCompare returns from the comparison to the prompt.
func (a *App) closeExternalCompare() {
	a.extCompare = extCompareState{}
	a.refresh()
}

// externalCompareKey handles the keys of the open comparison: scrolling, and
// Esc to go back to the prompt (a second Esc then decides later). Enter and R
// keep their prompt meanings and are left to the generic handlers.
func (a *App) externalCompareKey(ctx context.Context, key string) (bool, error) {
	if !a.confirmOpen || (a.confirmKind != confirmKindExternal && a.confirmKind != historyCompare) || !a.extCompare.open {
		return false, nil
	}

	s := &a.extCompare

	switch key {
	case "arrowdown":
		s.scrollBy(1)
	case "arrowup":
		s.scrollBy(-1)
	case "pagedown":
		s.scrollBy(compareVisible)
	case "pageup":
		s.scrollBy(-compareVisible)
	case "home":
		s.scrollBy(-len(s.rows))
	case "end":
		s.scrollBy(len(s.rows))
	case "escape":
		if a.confirmKind == historyCompare {
			return true, a.cancelConfirm(ctx)
		} else {
			a.closeExternalCompare()
		}
	default:
		return false, nil
	}

	a.refresh()

	return true, a.page.Redraw(ctx)
}
