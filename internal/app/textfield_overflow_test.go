package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/blinkless/layout"
)

// fieldOps returns the text ops painted inside the field with the given id, and
// the caret rect (a 1px-wide fill), in CSS pixels.
type fieldView struct {
	boxL, boxT, boxR, boxB float64
	text                   []layout.DisplayOp
	caret                  *layout.DisplayOp
	d                      *layout.Display
}

func readField(t *testing.T, a *App, id string) fieldView {
	t.Helper()

	box, ok := a.Page().BoxByID(id)
	if !ok {
		t.Fatalf("no box %q", id)
	}

	d := a.Page().Probe().Display()
	fv := fieldView{boxL: box.X, boxT: box.Y, boxR: box.X + box.W, boxB: box.Y + box.H, d: d}

	for i := range d.Ops {
		op := d.Ops[i]
		px, py := op.X*4/3, op.Y*4/3

		switch {
		case op.Kind == layout.DisplayOpText && i < len(d.OpOwners) && d.OpOwners[i] >= 0 && d.OpOwners[i] < len(d.Boxes) && d.Boxes[d.OpOwners[i]].ID == id:
			fv.text = append(fv.text, op)
		case op.Kind == layout.DisplayOpFillRect && op.W*4/3 < 2 && op.H > 0 && px >= box.X-2 && px <= box.X+box.W+2 && py >= box.Y-2 && py <= box.Y+box.H+2:
			c := op
			fv.caret = &c
		}
	}

	return fv
}

// visibleWithinBox reports whether op paints only inside the field: either its
// ink box is inside, or it carries a clip no larger than the field's box.
func (fv fieldView) visibleWithinBox(op layout.DisplayOp) bool {
	left, right := op.X*4/3, (op.X+op.W)*4/3
	bottom := (op.Y + op.InkDescent) * 4 / 3
	top := bottom - op.H*4/3

	const eps = 0.6
	if left >= fv.boxL-eps && right <= fv.boxR+eps && top >= fv.boxT-eps && bottom <= fv.boxB+eps {
		return true
	}

	cx, cy, cw, ch, ok := op.OverflowClip()
	if !ok {
		return false
	}

	return cx*4/3 >= fv.boxL-eps && cy*4/3 >= fv.boxT-eps && (cx+cw)*4/3 <= fv.boxR+eps && (cy+ch)*4/3 <= fv.boxB+eps
}

func typeAll(t *testing.T, a *App, s string) {
	t.Helper()

	for _, r := range s {
		if err := a.Page().Edit().Type(context.Background(), string(r)); err != nil {
			t.Fatal(err)
		}
	}
}

// A textarea that gets more text than fits must clip it to its box and scroll so
// the caret, at the end of the text, stays visible.
func TestTextareaOverflowScrollsAndClips(t *testing.T) {
	a := newRunTestApp(t)
	a.Page().SetSize(1580, 1032)
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.dockWidth = 330 // a narrow dock wraps sooner, so less text overflows it
	a.refresh()

	ctx := context.Background()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if err := a.Page().Form().Focus(ctx, "opencode-prompt"); err != nil {
		t.Fatal(err)
	}

	typeAll(t, a, strings.Repeat("hello can you explain me those roject what are we doing in this project ", 4))

	fv := readField(t, a, "opencode-prompt")
	if len(fv.text) < 5 {
		t.Fatalf("expected the text to wrap onto several lines, got %d", len(fv.text))
	}

	for _, op := range fv.text {
		if !fv.visibleWithinBox(op) {
			t.Fatalf("line %q paints outside the box [%.0f..%.0f] with no clip", op.Text, fv.boxT, fv.boxB)
		}
	}

	if fv.caret == nil {
		t.Fatal("no caret painted")
	}

	// The caret is at the end of the text: on the last line, inside the box.
	last := fv.text[len(fv.text)-1]
	for _, op := range fv.text {
		if op.Y > last.Y {
			last = op
		}
	}

	cy := fv.caret.Y * 4 / 3
	if cy < fv.boxT || cy+fv.caret.H*4/3 > fv.boxB+1 {
		t.Fatalf("caret y %.1f..%.1f is outside the box %.1f..%.1f", cy, cy+fv.caret.H*4/3, fv.boxT, fv.boxB)
	}

	lastTop := (last.Y + last.InkDescent - last.H) * 4 / 3
	if cy < lastTop-4 || cy > lastTop+last.H*4/3 {
		t.Fatalf("caret y %.1f is not on the last line (%.1f)", cy, lastTop)
	}
}

// A one-line input scrolls sideways the same way: typing past the right edge
// keeps the caret and the end of the text in view, and the start is clipped.
func TestInputOverflowScrollsHorizontally(t *testing.T) {
	a := newRunTestApp(t)
	a.Page().SetSize(1580, 1032)

	ctx := context.Background()
	a.paletteOpen = true
	a.refresh()

	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if err := a.Page().Form().Focus(ctx, "palette"); err != nil || a.Page().Form().FocusID() != "palette" {
		t.Fatalf("palette input is not focusable: %v focus=%q", err, a.Page().Form().FocusID())
	}

	typeAll(t, a, strings.Repeat("a-very-long-file-name-", 5))

	fv := readField(t, a, "palette")
	if len(fv.text) == 0 {
		t.Fatal("no text painted for the palette field")
	}

	for _, op := range fv.text {
		if !fv.visibleWithinBox(op) {
			t.Fatalf("text %q paints outside the field [%.0f..%.0f] with no clip", op.Text, fv.boxL, fv.boxR)
		}
	}

	if fv.caret == nil {
		t.Fatal("no caret painted")
	}

	cx := fv.caret.X * 4 / 3
	if cx < fv.boxL || cx > fv.boxR {
		t.Fatalf("caret x %.1f is outside the field %.1f..%.1f: it was not scrolled into view", cx, fv.boxL, fv.boxR)
	}
}

// Text that no longer overflows drops its offset: clearing a long value must not
// leave the next short one scrolled out of sight.
func TestFieldScrollResetsWhenValueShrinks(t *testing.T) {
	a := newRunTestApp(t)
	a.Page().SetSize(1580, 1032)
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.refresh()

	ctx := context.Background()
	_ = a.Page().Redraw(ctx)

	if err := a.Page().Form().Focus(ctx, "opencode-prompt"); err != nil {
		t.Fatal(err)
	}

	typeAll(t, a, strings.Repeat("a long message that wraps around many many times ", 6))

	a.Page().Form().SetFormValue("opencode-prompt", "hi")
	a.onOpenCodePromptChange("hi")
	a.refresh()

	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	fv := readField(t, a, "opencode-prompt")
	if len(fv.text) != 1 || !strings.Contains(fv.text[0].Text, "hi") {
		t.Fatalf("expected the single short line, got %d ops", len(fv.text))
	}

	top := (fv.text[0].Y + fv.text[0].InkDescent - fv.text[0].H) * 4 / 3
	if top < fv.boxT-1 {
		t.Fatalf("short text is scrolled above the box: top %.1f < %.1f", top, fv.boxT)
	}
}
