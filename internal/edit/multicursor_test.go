package edit

import (
	"slices"
	"testing"
	"unicode/utf8"
)

func TestMultiCursorNormalize(t *testing.T) {
	t.Parallel()

	t.Run("sorts clamps and keeps primary", func(t *testing.T) {
		t.Parallel()

		cs := CursorSet{
			Selections: []TextSelection{
				{Anchor: 20, Caret: 15},
				{Anchor: -3, Caret: 2},
				{Anchor: 6, Caret: 9},
			},
			Primary: 2,
		}
		got := cs.Normalize(12)
		want := []TextSelection{
			{Anchor: 0, Caret: 2},
			{Anchor: 6, Caret: 9},
			{Anchor: 12, Caret: 12},
		}
		if !slices.Equal(got.Selections, want) {
			t.Fatalf("Selections = %+v, want %+v", got.Selections, want)
		}
		if got.Primary != 1 {
			t.Fatalf("Primary = %d, want 1", got.Primary)
		}
		if !got.IsMulti() {
			t.Fatal("IsMulti = false, want true")
		}
		if p := got.PrimarySelection(); p != (TextSelection{Anchor: 6, Caret: 9}) {
			t.Fatalf("PrimarySelection = %+v", p)
		}
	})

	t.Run("merges overlaps and duplicate carets but keeps adjacent non-empty", func(t *testing.T) {
		t.Parallel()

		cs := CursorSet{
			Selections: []TextSelection{
				{Anchor: 3, Caret: 6},
				{Anchor: 0, Caret: 3},
				{Anchor: 10, Caret: 10},
				{Anchor: 10, Caret: 10},
				{Anchor: 14, Caret: 12}, // backward
				{Anchor: 13, Caret: 16},
			},
			Primary: 4,
		}
		got := cs.Normalize(20)
		want := []TextSelection{
			{Anchor: 0, Caret: 3},
			{Anchor: 3, Caret: 6},
			{Anchor: 10, Caret: 10},
			{Anchor: 16, Caret: 12},
		}
		if !slices.Equal(got.Selections, want) {
			t.Fatalf("Selections = %+v, want %+v", got.Selections, want)
		}
		if got.Primary != 3 {
			t.Fatalf("Primary = %d, want 3", got.Primary)
		}
	})

	t.Run("collapsed caret touching selection merges", func(t *testing.T) {
		t.Parallel()

		cs := CursorSet{
			Selections: []TextSelection{
				{Anchor: 2, Caret: 5},
				{Anchor: 5, Caret: 5},
			},
			Primary: 1,
		}
		got := cs.Normalize(10)
		want := []TextSelection{{Anchor: 2, Caret: 5}}
		if !slices.Equal(got.Selections, want) {
			t.Fatalf("Selections = %+v, want %+v", got.Selections, want)
		}
		if got.IsMulti() {
			t.Fatal("merged set should not be multi")
		}
	})
}

func TestMultiCursorAboveAndBelow(t *testing.T) {
	t.Parallel()

	text := "abcdef\nxy\n123456\n"
	// Line 0: 0..6 ("abcdef")
	// Line 1: 7..9 ("xy")
	// Line 2: 10..16 ("123456")

	// Start on line 0 col 4 (offset 4), add below -> line 1 col 2 (offset 9).
	cs := SingleCursor(TextSelection{Anchor: 4, Caret: 4})
	below := AddCursorBelow(text, cs)
	want := []TextSelection{{Anchor: 4, Caret: 4}, {Anchor: 9, Caret: 9}}
	if !slices.Equal(below.Selections, want) {
		t.Fatalf("AddCursorBelow = %+v, want %+v", below.Selections, want)
	}
	if below.Primary != 1 {
		t.Fatalf("Primary = %d, want 1", below.Primary)
	}

	// Add below again -> adds line 2 col 2 (from line 1 col 2) and stays valid.
	below2 := AddCursorBelow(text, below)
	want2 := []TextSelection{{Anchor: 4, Caret: 4}, {Anchor: 9, Caret: 9}, {Anchor: 12, Caret: 12}}
	if !slices.Equal(below2.Selections, want2) {
		t.Fatalf("second AddCursorBelow = %+v, want %+v", below2.Selections, want2)
	}

	// Add above from line 2 col 5 (offset 15) -> line 1 col 2 (offset 9), then line 0 col 2 (offset 2).
	csBottom := SingleCursor(TextSelection{Anchor: 15, Caret: 15})
	above := AddCursorAbove(text, csBottom)
	if !slices.Equal(above.Selections, []TextSelection{{Anchor: 9, Caret: 9}, {Anchor: 15, Caret: 15}}) {
		t.Fatalf("AddCursorAbove = %+v", above.Selections)
	}
	if above.Primary != 0 {
		t.Fatalf("above Primary = %d, want 0", above.Primary)
	}
	// At top line already, AddCursorAbove from line 0 stays unchanged.
	atTop := SingleCursor(TextSelection{Anchor: 2, Caret: 2})
	if got := AddCursorAbove(text, atTop); !slices.Equal(got.Selections, atTop.Selections) {
		t.Fatalf("AddCursorAbove at line 0 = %+v", got.Selections)
	}
}

func TestColumnSelection(t *testing.T) {
	t.Parallel()

	text := "abcdef\nxy\n123456\n"
	// Lines: 0="abcdef"(0..6), 1="xy"(7..9), 2="123456"(10..16)

	cs := ColumnSelection(text, 0, 1, 2, 4)
	want := []TextSelection{
		{Anchor: 1, Caret: 4},
		{Anchor: 8, Caret: 9}, // col 4 clamped to line 1 len (2)
		{Anchor: 11, Caret: 14},
	}
	if !slices.Equal(cs.Selections, want) {
		t.Fatalf("ColumnSelection = %+v, want %+v", cs.Selections, want)
	}
	if cs.Primary != 2 {
		t.Fatalf("Primary = %d, want 2", cs.Primary)
	}

	// Reversed both vertically and horizontally: (2, 4) -> (0, 1).
	rev := ColumnSelection(text, 2, 4, 0, 1)
	wantRev := []TextSelection{
		{Anchor: 4, Caret: 1},
		{Anchor: 9, Caret: 8},
		{Anchor: 14, Caret: 11},
	}
	if !slices.Equal(rev.Selections, wantRev) {
		t.Fatalf("reversed ColumnSelection = %+v, want %+v", rev.Selections, wantRev)
	}
	if rev.Primary != 0 {
		t.Fatalf("reversed Primary = %d, want 0", rev.Primary)
	}
}

func TestMultiCursorOccurrences(t *testing.T) {
	t.Parallel()

	text := "foo bar foo baz foo"

	t.Run("add next occurrence from collapsed word and wrap", func(t *testing.T) {
		t.Parallel()

		// Start collapsed inside middle "foo" (8..11).
		cs := SingleCursor(TextSelection{Anchor: 9, Caret: 9})
		var ok bool

		cs, ok = AddNextOccurrence(text, cs)
		if !ok || !slices.Equal(cs.Selections, []TextSelection{{Anchor: 8, Caret: 11}}) {
			t.Fatalf("step 1 = %+v, ok=%v", cs, ok)
		}

		cs, ok = AddNextOccurrence(text, cs)
		if !ok || !slices.Equal(cs.Selections, []TextSelection{{Anchor: 8, Caret: 11}, {Anchor: 16, Caret: 19}}) || cs.Primary != 1 {
			t.Fatalf("step 2 = %+v, ok=%v", cs, ok)
		}

		// Wraps around to first "foo".
		cs, ok = AddNextOccurrence(text, cs)
		if !ok || !slices.Equal(cs.Selections, []TextSelection{{Anchor: 0, Caret: 3}, {Anchor: 8, Caret: 11}, {Anchor: 16, Caret: 19}}) || cs.Primary != 0 {
			t.Fatalf("step 3 (wrap) = %+v, ok=%v", cs, ok)
		}

		// No more occurrences left.
		_, ok = AddNextOccurrence(text, cs)
		if ok {
			t.Fatal("expected ok=false when all matches already selected")
		}
	})

	t.Run("add next from caret at word end", func(t *testing.T) {
		t.Parallel()

		cs := SingleCursor(TextSelection{Anchor: 3, Caret: 3}) // "foo| bar..."
		got, ok := AddNextOccurrence(text, cs)
		if !ok || !slices.Equal(got.Selections, []TextSelection{{Anchor: 0, Caret: 3}}) {
			t.Fatalf("word end = %+v, ok=%v", got, ok)
		}
	})

	t.Run("whitespace caret returns false", func(t *testing.T) {
		t.Parallel()

		cs := SingleCursor(TextSelection{Anchor: 2, Caret: 2})
		if _, ok := AddNextOccurrence("a   b", cs); ok {
			t.Fatal("expected false on whitespace")
		}
	})

	t.Run("select all occurrences non-overlapping", func(t *testing.T) {
		t.Parallel()

		cs := SingleCursor(TextSelection{Anchor: 0, Caret: 2}) // "aa" in "aaaa"
		all, count := SelectAllOccurrences("aaaa", cs)
		if count != 2 {
			t.Fatalf("count = %d, want 2", count)
		}
		want := []TextSelection{{Anchor: 0, Caret: 2}, {Anchor: 2, Caret: 4}}
		if !slices.Equal(all.Selections, want) {
			t.Fatalf("SelectAllOccurrences = %+v, want %+v", all.Selections, want)
		}

		// From collapsed caret inside middle "foo".
		all2, count2 := SelectAllOccurrences(text, SingleCursor(TextSelection{Anchor: 10, Caret: 10}))
		if count2 != 3 || all2.Primary != 1 {
			t.Fatalf("SelectAllOccurrences word = %+v count=%d", all2, count2)
		}
	})
}

func TestApplyMultiEdit(t *testing.T) {
	t.Parallel()

	t.Run("replace multiple occurrences of varying lengths", func(t *testing.T) {
		t.Parallel()

		text := "foo + foo = foofoo"
		cs, _ := SelectAllOccurrences(text, SingleCursor(TextSelection{Anchor: 1, Caret: 1}))

		nextText, nextCS := ApplyMultiEdit(text, cs, func(sel TextSelection) Edit {
			s, e := sel.Range(utf8.RuneCountInString(text))
			return Edit{Start: s, End: e, Text: "héllo"}
		})

		wantText := "héllo + héllo = héllohéllo"
		if nextText != wantText {
			t.Fatalf("nextText = %q, want %q", nextText, wantText)
		}
		wantSels := []TextSelection{
			{Anchor: 5, Caret: 5},
			{Anchor: 13, Caret: 13},
			{Anchor: 21, Caret: 21},
			{Anchor: 26, Caret: 26},
		}
		if !slices.Equal(nextCS.Selections, wantSels) {
			t.Fatalf("nextCS = %+v, want %+v", nextCS.Selections, wantSels)
		}
	})

	t.Run("backspace at offset 0 and middle cursor", func(t *testing.T) {
		t.Parallel()

		text := "ab\ncd"
		cs := CursorSet{
			Selections: []TextSelection{
				{Anchor: 0, Caret: 0},
				{Anchor: 4, Caret: 4},
			},
			Primary: 1,
		}
		nextText, nextCS := ApplyMultiEdit(text, cs, func(sel TextSelection) Edit {
			s, e := sel.Range(utf8.RuneCountInString(text))
			if s == e && s > 0 {
				return Edit{Start: s - 1, End: e}
			}

			return Edit{Start: s, End: e}
		})

		if nextText != "ab\nd" {
			t.Fatalf("nextText = %q, want %q", nextText, "ab\\nd")
		}
		want := []TextSelection{{Anchor: 0, Caret: 0}, {Anchor: 3, Caret: 3}}
		if !slices.Equal(nextCS.Selections, want) || nextCS.Primary != 1 {
			t.Fatalf("nextCS = %+v, want %+v", nextCS, want)
		}
	})

	t.Run("adjacent deletions merge into single cursor", func(t *testing.T) {
		t.Parallel()

		text := "abcd"
		cs := CursorSet{
			Selections: []TextSelection{
				{Anchor: 1, Caret: 2},
				{Anchor: 2, Caret: 3},
			},
			Primary: 0,
		}
		nextText, nextCS := ApplyMultiEdit(text, cs, func(sel TextSelection) Edit {
			s, e := sel.Range(utf8.RuneCountInString(text))
			return Edit{Start: s, End: e}
		})
		if nextText != "ad" {
			t.Fatalf("nextText = %q, want %q", nextText, "ad")
		}
		if !slices.Equal(nextCS.Selections, []TextSelection{{Anchor: 1, Caret: 1}}) || nextCS.IsMulti() {
			t.Fatalf("nextCS = %+v", nextCS)
		}
	})
}

func TestBufferCursorSync(t *testing.T) {
	t.Parallel()

	buf := NewBuffer("main.go", []byte("one\ntwo\n"))
	if cs := buf.CursorSetFor(2, 2); cs.IsMulti() || cs.PrimarySelection() != (TextSelection{Anchor: 2, Caret: 2}) {
		t.Fatalf("single CursorSetFor = %+v", cs)
	}

	a, c := buf.SetCursorSet(CursorSet{
		Selections: []TextSelection{{Anchor: 0, Caret: 3}, {Anchor: 4, Caret: 7}},
		Primary:    1,
	})
	if a != 4 || c != 7 || !buf.Cursors.IsMulti() {
		t.Fatalf("SetCursorSet = (%d, %d), cursors=%+v", a, c, buf.Cursors)
	}

	buf.SetText("x\n")
	if buf.Cursors.PrimarySelection() != (TextSelection{Anchor: 0, Caret: 2}) {
		t.Fatalf("SetText did not clamp cursors: %+v", buf.Cursors)
	}

	a, c = buf.SetSingleCursor(1, 1)
	if a != 1 || c != 1 || buf.Cursors.IsMulti() {
		t.Fatalf("SetSingleCursor = (%d, %d), cursors=%+v", a, c, buf.Cursors)
	}
}
