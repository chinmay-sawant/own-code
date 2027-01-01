package app

import (
	"context"
	"math"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/termui"
	"github.com/chinmay-sawant/ownframe"
)

// Padding of .term-body in components/css/terminal.css.
const termPadX, termPadY = 14, 8

// termSelection is a mouse selection over the visible terminal rows. Cells are
// [row, col]; head follows the pointer.
type termSelection struct {
	dragging     bool
	x, y         float64 // pointer, page pixels
	anchor, head [2]int
	text         string // selected text; the selection drops once the rows change
}

// bounds returns the two ends in reading order.
func (s termSelection) bounds() (from, to [2]int) {
	from, to = s.anchor, s.head
	if to[0] < from[0] || to[0] == from[0] && to[1] < from[1] {
		from, to = to, from
	}
	return from, to
}

// span is the selected rune range of a row that holds n runes.
func (s termSelection) span(row, n int) (int, int) {
	from, to := s.bounds()
	if row < from[0] || row > to[0] {
		return 0, 0
	}
	lo, hi := 0, n
	if row == from[0] {
		lo = min(from[1], n)
	}
	if row == to[0] {
		hi = min(to[1], n)
	}
	return lo, max(lo, hi)
}

func (s termSelection) textOf(rows []termui.Row) string {
	from, to := s.bounds()
	if from == to {
		return ""
	}
	var lines []string
	for row := max(0, from[0]); row <= to[0] && row < len(rows); row++ {
		var b strings.Builder
		for _, seg := range rows[row].Segments {
			b.WriteString(seg.Text)
		}
		line := []rune(b.String())
		lo, hi := s.span(row, len(line))
		lines = append(lines, strings.TrimRight(string(line[lo:hi]), " "))
	}
	return strings.Join(lines, "\n")
}

// mark returns rows with the selected cells split out and classed "sel".
func (s termSelection) mark(rows []termui.Row) []termui.Row {
	out := make([]termui.Row, len(rows))
	for i, row := range rows {
		out[i] = row
		n := 0
		for _, seg := range row.Segments {
			n += len([]rune(seg.Text))
		}
		lo, hi := s.span(i, n)
		if lo == hi {
			continue
		}
		out[i].Segments = nil
		at := 0
		for _, seg := range row.Segments {
			text := []rune(seg.Text)
			a, b := max(0, min(lo-at, len(text))), max(0, min(hi-at, len(text)))
			for _, part := range []struct {
				from, to int
				selected bool
			}{{0, a, false}, {a, b, true}, {b, len(text), false}} {
				if part.from >= part.to {
					continue
				}
				piece := seg
				piece.Text = string(text[part.from:part.to])
				if part.selected {
					piece.Class += " sel"
					piece.Foreground, piece.Background = "", ""
				}
				out[i].Segments = append(out[i].Segments, piece)
			}
			at += len(text)
		}
	}
	return out
}

// terminalCell maps a page point to the terminal cell under it.
func (a *App) terminalCell(x, y float64) ([2]int, bool) {
	box, ok := a.page.BoxByID("term-body")
	if !ok {
		return [2]int{}, false
	}
	row := int(math.Floor((y - box.Y - float64(a.zx(termPadY))) / float64(a.zx(termRowH))))
	col := int(math.Round((x - box.X - float64(a.zx(termPadX))) / a.cellW("terminal")))
	last := len(a.view.Terminal.Rows) - 1
	return [2]int{max(0, min(row, last)), max(0, col)}, true
}

// pressTerminal starts a selection where the mouse went down.
func (a *App) pressTerminal(ctx context.Context, x, y float64) (bool, error) {
	sx, sy := a.page.Scroll().ScrollOffset()
	x, y = x-float64(sx), y-float64(sy)
	cell, ok := a.terminalCell(x, y)
	if !ok {
		return false, nil
	}
	a.termSel = termSelection{dragging: a.termSel.dragging, x: x, y: y, anchor: cell, head: cell}
	a.refresh()
	// Not consumed: the click must still run and give the shell the keyboard.
	return false, a.page.Redraw(ctx)
}

func (a *App) dragTerminalSelection(ctx context.Context, dx, dy float64) error {
	a.termSel.x += dx
	a.termSel.y += dy
	cell, ok := a.terminalCell(a.termSel.x, a.termSel.y)
	if !ok || cell == a.termSel.head {
		return nil
	}
	a.termSel.head = cell
	a.termSel.text = a.termSel.textOf(a.view.Terminal.Rows)
	a.refresh()
	return a.page.Redraw(ctx)
}

// clearTerminalSelection drops the highlight.
func (a *App) clearTerminalSelection() {
	a.termSel = termSelection{}
}

const termMenuID = "term-menu-"

// keepsTerminalSelection reports whether a press on id leaves the highlight.
func keepsTerminalSelection(id string) bool {
	return id == "term-body" || id == "term-copy" || strings.HasPrefix(id, "term-link-")
}

// terminalContextMenu is the right-click menu over the output.
func (a *App) terminalContextMenu(id string) ([]contextMenuRow, bool) {
	if id != "term-body" && !strings.HasPrefix(id, "term-link-") {
		return nil, false
	}
	return []contextMenuRow{
		{ID: termMenuID + "copy", Label: "Copy", Hint: "Ctrl+Shift+C", Enabled: a.termSel.text != ""},
		{ID: termMenuID + "paste", Label: "Paste", Hint: "Ctrl+Shift+V", Enabled: a.view.Terminal.Running},
		{ID: termMenuID + "select-all", Label: "Select all", Enabled: len(a.view.Terminal.Rows) > 0},
		{ID: termMenuID + "clear", Label: "Clear", Enabled: len(a.view.Terminal.Sessions) > 0},
	}, true
}

func (a *App) terminalMenuAction(ctx context.Context, id string) (bool, error) {
	verb, ok := strings.CutPrefix(id, termMenuID)
	if !ok {
		return false, nil
	}
	a.focusTerminal(ctx)
	switch verb {
	case "copy":
		return true, a.copyTerminal(ctx)
	case "paste":
		text, err := ownframe.Read()
		if err != nil {
			a.showToast("error", "Cannot paste", err.Error())
		} else {
			a.clearTerminalSelection()
			a.pasteTerminal(text)
		}
	case "select-all":
		a.selectAllTerminal()
	case "clear":
		a.clearTerminal(ctx)
	}
	a.refresh()
	return true, a.page.Redraw(ctx)
}

// selectAllTerminal highlights every row on screen, without the blank ones
// below the last output.
func (a *App) selectAllTerminal() {
	rows := a.view.Terminal.Rows
	last := len(rows) - 1
	for last > 0 && blankRow(rows[last]) {
		last--
	}
	a.termSel = termSelection{head: [2]int{last, math.MaxInt32}}
	a.termSel.text = a.termSel.textOf(rows)
}

func blankRow(row termui.Row) bool {
	for _, seg := range row.Segments {
		if strings.TrimSpace(seg.Text) != "" {
			return false
		}
	}
	return true
}
