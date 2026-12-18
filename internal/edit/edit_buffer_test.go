package edit

import (
	"slices"
	"strings"
	"testing"
)

func TestEditBufferRoundTrip(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		raw   string
		text  string
		lines []string
	}{
		{
			name:  "crlf with final newline",
			raw:   "alpha\r\nbeta\r\n",
			text:  "alpha\nbeta\n",
			lines: []string{"alpha", "beta"},
		},
		{
			name:  "crlf without final newline",
			raw:   "alpha\r\nbeta",
			text:  "alpha\nbeta\n",
			lines: []string{"alpha", "beta"},
		},
		{
			name:  "lf with final newline",
			raw:   "one\ntwo\n",
			text:  "one\ntwo\n",
			lines: []string{"one", "two"},
		},
		{
			name:  "empty file",
			raw:   "",
			text:  "",
			lines: nil,
		},
		{
			name:  "one blank line",
			raw:   "\n",
			text:  "\n",
			lines: []string{""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			buf := NewBuffer("main.go", []byte(tc.raw))
			if buf.Path != "main.go" {
				t.Errorf("path = %q", buf.Path)
			}

			if buf.Dirty {
				t.Error("new buffer is dirty")
			}

			if got := buf.Text(); got != tc.text {
				t.Errorf("Text() = %q, want %q", got, tc.text)
			}

			if !slices.Equal(buf.Lines, tc.lines) {
				t.Errorf("Lines = %q, want %q", buf.Lines, tc.lines)
			}

			if buf.Original != tc.text {
				t.Errorf("Original = %q, want %q", buf.Original, tc.text)
			}

			if got := string(buf.Save()); got != tc.text {
				t.Errorf("Save() = %q, want %q", got, tc.text)
			}
		})
	}
}

func TestEditBufferDirtyTracking(t *testing.T) {
	t.Parallel()

	buf := NewBuffer("main.go", []byte("alpha\nbeta\n"))
	if buf.Dirty {
		t.Fatal("new buffer is dirty")
	}

	buf.SetText("alpha\nbeta\n")
	if buf.Dirty {
		t.Fatal("identical text marked dirty")
	}

	buf.SetText("alpha\r\nbeta\r\n")
	if buf.Dirty {
		t.Fatal("CRLF text marked dirty")
	}

	buf.SetText("alpha\nbeta")
	if buf.Dirty {
		t.Fatal("text without the final newline marked dirty")
	}

	buf.SetText("alpha\ngamma\n")
	if !buf.Dirty {
		t.Fatal("changed text is not dirty")
	}

	if got := buf.LineCount(); got != 2 {
		t.Fatalf("line count = %d", got)
	}

	if got := buf.Text(); got != "alpha\ngamma\n" {
		t.Fatalf("text = %q", got)
	}

	buf.MarkSaved()
	if buf.Dirty {
		t.Fatal("saved buffer is dirty")
	}

	if buf.Original != "alpha\ngamma\n" {
		t.Fatalf("original = %q", buf.Original)
	}

	buf.SetText("alpha\ngamma\n")
	if buf.Dirty {
		t.Fatal("text equal to the saved text marked dirty")
	}

	buf.SetText("alpha\nbeta\n")
	if !buf.Dirty {
		t.Fatal("text different from the saved text is not dirty")
	}
}

func TestEditBufferLineCount(t *testing.T) {
	t.Parallel()

	cases := map[string]int{
		"":           0,
		"one":        1,
		"one\n":      1,
		"one\ntwo":   2,
		"one\ntwo\n": 2,
		"one\n\n":    2,
		"\n":         1,
	}

	for raw, want := range cases {
		buf := NewBuffer("x.go", []byte(raw))
		if got := buf.LineCount(); got != want {
			t.Errorf("LineCount(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestEditBufferApplyAndLines(t *testing.T) {
	t.Parallel()

	buf := NewBuffer("main.go", []byte("alpha\r\nbeta\r\n"))
	if buf.LineCount() != 2 {
		t.Fatalf("LineCount = %d, want 2", buf.LineCount())
	}
	if got := buf.Line(0); got != "alpha" {
		t.Fatalf("Line(0) = %q, want %q", got, "alpha")
	}
	if got := buf.Line(1); got != "beta" {
		t.Fatalf("Line(1) = %q, want %q", got, "beta")
	}
	if got := buf.Line(-1); got != "" {
		t.Fatalf("Line(-1) = %q, want empty", got)
	}
	if got := buf.Line(2); got != "" {
		t.Fatalf("Line(2) = %q, want empty", got)
	}

	// Insert CRLF in the middle; normalizes to LF and marks Dirty.
	buf.Apply(Edit{Start: 5, End: 6, Text: "\r\nmid\r\n"})
	if !buf.Dirty {
		t.Fatal("expected Dirty after Apply")
	}
	if got := buf.Text(); got != "alpha\nmid\nbeta\n" {
		t.Fatalf("Text() = %q", got)
	}
	if !slices.Equal(buf.LinesSlice(), []string{"alpha", "mid", "beta"}) {
		t.Fatalf("LinesSlice() = %q", buf.LinesSlice())
	}

	// Undo back to Original clears Dirty.
	buf.Apply(Edit{Start: 5, End: 10, Text: "\n"})
	if buf.Dirty {
		t.Fatalf("expected Dirty=false after reverting to Original %q, got text %q", buf.Original, buf.Text())
	}

	// Deleting trailing newline re-ensures trailing newline when non-empty.
	buf.Apply(Edit{Start: 10, End: 11, Text: ""})
	if got := buf.Text(); got != "alpha\nbeta\n" {
		t.Fatalf("after deleting trailing nl = %q", got)
	}

	// Deleting everything leaves empty buffer with 0 lines.
	buf.Apply(Edit{Start: 0, End: buf.RuneLen(), Text: ""})
	if got := buf.Text(); got != "" {
		t.Fatalf("after full delete = %q", got)
	}
	if buf.LineCount() != 0 || buf.LinesSlice() != nil {
		t.Fatalf("after full delete LineCount=%d LinesSlice=%q", buf.LineCount(), buf.LinesSlice())
	}

	// Inserting into empty buffer ensures trailing newline and MarkSaved updates Original.
	buf.Apply(Edit{Start: 0, End: 0, Text: "hello\r\nworld"})
	if got := buf.Text(); got != "hello\nworld\n" {
		t.Fatalf("after insert on empty = %q", got)
	}
	buf.MarkSaved()
	if buf.Dirty || buf.Original != "hello\nworld\n" {
		t.Fatalf("after MarkSaved Dirty=%v Original=%q", buf.Dirty, buf.Original)
	}
}

func TestEditBufferLargeLazyLinesAndSetText(t *testing.T) {
	t.Parallel()

	raw := makeBenchDoc(128 << 10)
	buf := NewBuffer("large.go", raw)
	if buf.Lines != nil {
		t.Fatalf("expected lazy nil Lines on large NewBuffer, got len=%d", len(buf.Lines))
	}

	lineCount := buf.LineCount()
	if lineCount < 1000 {
		t.Fatalf("unexpected LineCount = %d", lineCount)
	}
	midLine := lineCount / 2
	wantMid := "func handleRequest(ctx context.Context, id int) error { return nil }"
	if got := buf.Line(midLine); got != wantMid {
		t.Fatalf("Line(%d) = %q, want %q", midLine, got, wantMid)
	}
	if buf.Lines != nil {
		t.Fatal("Line(i) should not materialize full Buffer.Lines slice")
	}

	mid := buf.RuneLen() / 2
	buf.Apply(Edit{Start: mid, End: mid, Text: "// note\n"})
	if !buf.Dirty {
		t.Fatal("expected Dirty after Apply on large buffer")
	}
	if buf.LineCount() != lineCount+1 {
		t.Fatalf("LineCount = %d, want %d", buf.LineCount(), lineCount+1)
	}
	if buf.Lines != nil {
		t.Fatal("Apply on large buffer should keep Lines lazy")
	}

	// SetText on a large buffer with a small middle change patches via PieceTable.
	cur := buf.Text()
	idx := strings.Index(cur, "// note\n")
	if idx < 0 {
		t.Fatal("missing inserted marker")
	}
	updated := cur[:idx] + "// edited\n" + cur[idx+len("// note\n"):]
	buf.SetText(updated)
	if got := buf.Text(); got != updated {
		t.Fatal("SetText mismatch on large buffer")
	}
	if buf.Lines != nil {
		t.Fatal("SetText on large buffer should keep Lines lazy")
	}

	lines := buf.LinesSlice()
	if len(lines) != buf.LineCount() {
		t.Fatalf("LinesSlice len = %d, want %d", len(lines), buf.LineCount())
	}
	if buf.Lines == nil {
		t.Fatal("LinesSlice should populate Buffer.Lines")
	}
}

func TestEditBufferMultiCursorClampOnApply(t *testing.T) {
	t.Parallel()

	buf := NewBuffer("multi.go", []byte("one\ntwo\nthree\n"))
	buf.SetCursorSet(CursorSet{
		Selections: []TextSelection{
			{Anchor: 0, Caret: 3},
			{Anchor: 4, Caret: 7},
			{Anchor: 8, Caret: 13},
		},
		Primary: 2,
	})

	// Delete "two\nthree\n" (runes [4, 14)), leaving "one\n" (4 runes).
	buf.Apply(Edit{Start: 4, End: 14, Text: ""})
	if got := buf.Text(); got != "one\n" {
		t.Fatalf("Text() = %q, want %q", got, "one\n")
	}

	n := buf.RuneLen()
	for i, sel := range buf.Cursors.Selections {
		if sel.Anchor < 0 || sel.Anchor > n || sel.Caret < 0 || sel.Caret > n {
			t.Fatalf("cursor %d out of bounds [0,%d]: %+v", i, n, sel)
		}
	}
	if got := buf.Cursors.PrimarySelection(); got != (TextSelection{Anchor: 4, Caret: 4}) {
		t.Fatalf("PrimarySelection() = %+v, want {4, 4}", got)
	}
}

func BenchmarkBuffer_ApplyEdit_4MB(b *testing.B) {
	raw := makeBenchDoc(4 << 20)
	buf := NewBuffer("bench.go", raw)
	mid := buf.RuneLen() / 2

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Apply(Edit{Start: mid, End: mid, Text: "x"})
		buf.Apply(Edit{Start: mid, End: mid + 1, Text: ""})
	}
}

func BenchmarkBuffer_SetText_4MB(b *testing.B) {
	raw := makeBenchDoc(4 << 20)
	buf := NewBuffer("bench.go", raw)
	base := buf.Text()
	mid := len(base) / 2
	edited := base[:mid] + "x" + base[mid:]

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			buf.SetText(edited)
		} else {
			buf.SetText(base)
		}
	}
}
