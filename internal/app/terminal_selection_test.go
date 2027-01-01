package app

import (
	"testing"

	"github.com/chinmay-sawant/own-code/internal/termui"
	"github.com/chinmay-sawant/ownframe"
)

func TestTerminalSelection(t *testing.T) {
	rows := []termui.Row{
		{Segments: []termui.Segment{{Text: "$ ec", Foreground: "#fff"}, {Text: "ho hi  "}}},
		{Segments: []termui.Segment{{Text: "hi there"}}},
	}
	sel := termSelection{anchor: [2]int{1, 2}, head: [2]int{0, 2}} // dragged upwards
	if got := sel.textOf(rows); got != "echo hi\nhi" {
		t.Fatalf("text = %q", got)
	}
	marked := sel.mark(rows)
	var selected string
	for _, row := range marked {
		for _, seg := range row.Segments {
			if seg.Class == " sel" {
				selected += seg.Text
				if seg.Foreground != "" {
					t.Fatal("a selected cell kept its colour")
				}
			}
		}
	}
	if selected != "echo hi  hi" {
		t.Fatalf("selected = %q", selected)
	}
	if (termSelection{anchor: [2]int{0, 3}, head: [2]int{0, 3}}).textOf(rows) != "" {
		t.Fatal("a click selected text")
	}
	if rows[0].Segments[0].Text != "$ ec" {
		t.Fatal("mark changed its input")
	}
}

func TestTerminalMenuAndOutsidePress(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.termSel.text = "picked"
	rows := a.ContextMenuFor("term-body")
	if len(rows) != 4 || rows[0].Label != "Copy" || !rows[0].Enabled {
		t.Fatalf("menu = %+v", rows)
	}
	for _, c := range []struct {
		id   string
		keep bool
	}{{"term-body", true}, {"term-copy", true}, {"code-body", false}} {
		a.termSel = termSelection{text: "picked"}
		if _, err := a.onDragStart(t.Context(), ownframe.Box{ID: c.id}); err != nil {
			t.Fatal(err)
		}
		// term-body starts a new selection of its own, so it is empty there.
		if c.id != "term-body" && (a.termSel.text != "") != c.keep {
			t.Fatalf("%s: selection %q", c.id, a.termSel.text)
		}
		a.termSel = termSelection{}
	}
}

func TestTerminalSelectAll(t *testing.T) {
	a := &App{}
	row := func(text string) termui.Row { return termui.Row{Segments: []termui.Segment{{Text: text}}} }
	a.view.Terminal.Rows = []termui.Row{row("$ ls"), row("a  b"), row("   "), row("")}
	a.selectAllTerminal()
	if a.termSel.text != "$ ls\na  b" {
		t.Fatalf("selected %q", a.termSel.text)
	}
}
