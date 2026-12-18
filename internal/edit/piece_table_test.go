package edit

import (
	"bytes"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPieceTableBasicsAndCRLF(t *testing.T) {
	t.Parallel()

	raw := []byte("alpha\r\nbéta\r\n世")
	pt := NewPieceTable(raw)
	// Mutate caller slice to verify immutability.
	raw[0] = 'Z'

	if got := pt.Text(); got != "alpha\nbéta\n世" {
		t.Fatalf("Text() = %q", got)
	}

	if got := string(pt.Bytes()); got != "alpha\nbéta\n世" {
		t.Fatalf("Bytes() = %q", got)
	}

	if got, want := pt.RuneLen(), utf8.RuneCountInString("alpha\nbéta\n世"); got != want {
		t.Fatalf("RuneLen() = %d, want %d", got, want)
	}

	if got, want := pt.ByteLen(), len("alpha\nbéta\n世"); got != want {
		t.Fatalf("ByteLen() = %d, want %d", got, want)
	}

	if got := pt.LineCount(); got != 3 {
		t.Fatalf("LineCount() = %d, want 3", got)
	}

	wantLines := []string{"alpha", "béta", "世"}
	if got := pt.Lines(); !slices.Equal(got, wantLines) {
		t.Fatalf("Lines() = %q, want %q", got, wantLines)
	}

	for i, want := range wantLines {
		if got := pt.Line(i); got != want {
			t.Fatalf("Line(%d) = %q, want %q", i, got, want)
		}
	}

	if got := pt.Line(-1); got != "" {
		t.Fatalf("Line(-1) = %q, want empty", got)
	}

	if got := pt.Line(3); got != "" {
		t.Fatalf("Line(3) = %q, want empty", got)
	}

	if got := pt.Slice(6, 10); got != "béta" {
		t.Fatalf("Slice(6, 10) = %q, want %q", got, "béta")
	}

	if got := pt.Slice(-5, 100); got != "alpha\nbéta\n世" {
		t.Fatalf("Slice(-5, 100) = %q", got)
	}

	if got := pt.Slice(8, 3); got != "" {
		t.Fatalf("Slice(8, 3) = %q, want empty", got)
	}
}

func TestPieceTableEmptyAndTrailingNewline(t *testing.T) {
	t.Parallel()

	empty := NewPieceTable(nil)
	if empty.Text() != "" || empty.RuneLen() != 0 || empty.ByteLen() != 0 {
		t.Fatalf("empty = %q runes=%d bytes=%d", empty.Text(), empty.RuneLen(), empty.ByteLen())
	}
	if empty.LineCount() != 1 || empty.Line(0) != "" || !slices.Equal(empty.Lines(), []string{""}) {
		t.Fatalf("empty lines = %d %q", empty.LineCount(), empty.Lines())
	}
	if got := empty.OffsetAtLineCol(0, 5); got != 0 {
		t.Fatalf("empty OffsetAtLineCol = %d", got)
	}
	if l, c := empty.LineColAtOffset(5); l != 0 || c != 0 {
		t.Fatalf("empty LineColAtOffset = (%d,%d)", l, c)
	}

	empty.Insert(0, "a\r\n")
	if empty.Text() != "a\n" || empty.LineCount() != 2 || !slices.Equal(empty.Lines(), []string{"a", ""}) {
		t.Fatalf("after insert = %q lines=%q", empty.Text(), empty.Lines())
	}
	if l, c := empty.LineColAtOffset(2); l != 1 || c != 0 {
		t.Fatalf("LineColAtOffset(2) = (%d,%d), want (1,0)", l, c)
	}
}

func TestPieceTableEditsAndCoalescing(t *testing.T) {
	t.Parallel()

	pt := NewPieceTable([]byte("hello world"))
	pt.Insert(5, ",")
	pt.Insert(6, " ")
	pt.Insert(7, "世")
	pt.Insert(8, "界")
	if got := pt.Text(); got != "hello, 世界 world" {
		t.Fatalf("after sequential inserts = %q", got)
	}

	// Sequential inserts at the tail of add buffer should coalesce into one piece.
	if len(pt.pieces) != 3 {
		t.Fatalf("expected 3 pieces after coalescing, got %d (%+v)", len(pt.pieces), pt.pieces)
	}

	pt.Delete(5, 9)
	if got := pt.Text(); got != "hello world" {
		t.Fatalf("after delete = %q", got)
	}

	pt.Replace(6, 11, "go\n🚀")
	if got := pt.Text(); got != "hello go\n🚀" {
		t.Fatalf("after replace = %q", got)
	}

	pt.Apply(Edit{Start: 0, End: 5, Text: "hi"})
	if got := pt.Text(); got != "hi go\n🚀" {
		t.Fatalf("after Apply = %q", got)
	}
}

func TestPieceTableTextCacheInvalidation(t *testing.T) {
	t.Parallel()

	pt := NewPieceTable([]byte("hello world"))
	if got := pt.Text(); got != "hello world" {
		t.Fatalf("initial Text() = %q", got)
	}
	if !pt.textValid {
		t.Fatal("expected textValid after Text()")
	}

	// No-op replace leaves text intact.
	pt.Replace(3, 3, "")
	if got := pt.Text(); got != "hello world" {
		t.Fatalf("after no-op Text() = %q", got)
	}

	// Non-coalesced insert invalidates cache.
	pt.Insert(5, ",")
	if pt.textValid {
		t.Fatal("expected textValid false after Insert")
	}
	if got := pt.Text(); got != "hello, world" {
		t.Fatalf("after Insert Text() = %q", got)
	}

	// Coalesced insert at tail of add piece invalidates cache.
	pt.Insert(6, " go")
	if pt.textValid {
		t.Fatal("expected textValid false after coalesced Insert")
	}
	if got := pt.Text(); got != "hello, go world" {
		t.Fatalf("after coalesced Insert Text() = %q", got)
	}

	pt.Delete(5, 9)
	if got := pt.Text(); got != "hello world" {
		t.Fatalf("after Delete Text() = %q", got)
	}

	pt.Apply(Edit{Start: 6, End: 11, Text: "there"})
	if got := pt.Text(); got != "hello there" {
		t.Fatalf("after Apply Text() = %q", got)
	}
}

func randPieceText(r *rand.Rand, maxLen int) string {
	alphabet := []rune("abc \n\t12é世🚀")
	n := r.Intn(maxLen + 1)
	out := make([]rune, n)
	for i := range out {
		out[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(out)
}

func assertPieceTableMatchesOracle(t *testing.T, pt *PieceTable, oracle string, rng *rand.Rand) {
	t.Helper()

	if got := pt.Text(); got != oracle {
		t.Fatalf("Text() = %q, want %q", got, oracle)
	}

	if got := pt.Bytes(); !bytes.Equal(got, []byte(oracle)) {
		t.Fatalf("Bytes() = %q, want %q", got, oracle)
	}

	wantRunes := utf8.RuneCountInString(oracle)
	if got := pt.RuneLen(); got != wantRunes {
		t.Fatalf("RuneLen() = %d, want %d", got, wantRunes)
	}

	if got := pt.ByteLen(); got != len(oracle) {
		t.Fatalf("ByteLen() = %d, want %d", got, len(oracle))
	}

	selLines := SelectionLines(oracle)
	if got := pt.LineCount(); got != len(selLines) {
		t.Fatalf("LineCount() = %d, want %d (oracle=%q)", got, len(selLines), oracle)
	}

	wantLines := make([]string, len(selLines))
	for i, sl := range selLines {
		wantLines[i] = sl.Text
	}

	if got := pt.Lines(); !slices.Equal(got, wantLines) {
		t.Fatalf("Lines() = %q, want %q", got, wantLines)
	}

	for i := 0; i < len(selLines); i++ {
		if got := pt.Line(i); got != selLines[i].Text {
			t.Fatalf("Line(%d) = %q, want %q", i, got, selLines[i].Text)
		}
	}

	// Spot-check Slice, OffsetAtLineCol, LineColAtOffset against oracle.
	oracleRunes := []rune(oracle)
	for q := 0; q < 4; q++ {
		a := rng.Intn(wantRunes + 3)
		b := rng.Intn(wantRunes + 3)
		if rng.Intn(5) == 0 {
			a = -1
		}
		gotSlice := pt.Slice(a, b)
		ca, cb := ClampPos(a, len(oracleRunes)), ClampPos(b, len(oracleRunes))
		wantSlice := ""
		if cb > ca {
			wantSlice = string(oracleRunes[ca:cb])
		}
		if gotSlice != wantSlice {
			t.Fatalf("Slice(%d,%d) = %q, want %q", a, b, gotSlice, wantSlice)
		}

		off := rng.Intn(wantRunes + 3)
		gl, gc := pt.LineColAtOffset(off)
		wl, wc := PointForOffset(oracle, off)
		if gl != wl || gc != wc {
			t.Fatalf("LineColAtOffset(%d) = (%d,%d), want (%d,%d) for %q", off, gl, gc, wl, wc, oracle)
		}

		lineIdx := rng.Intn(len(selLines) + 2)
		colIdx := rng.Intn(16)
		if gotOff, wantOff := pt.OffsetAtLineCol(lineIdx, colIdx), OffsetAtPoint(selLines, lineIdx, colIdx); gotOff != wantOff {
			t.Fatalf("OffsetAtLineCol(%d,%d) = %d, want %d", lineIdx, colIdx, gotOff, wantOff)
		}
	}
}

func TestPieceTablePropertyRandomEditsAndUndoRedo(t *testing.T) {
	t.Parallel()

	for _, seed := range []int64{1, 19, 42, 1337} {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			t.Parallel()

			rng := rand.New(rand.NewSource(seed))
			initial := randPieceText(rng, 40)
			pt := NewPieceTable([]byte(initial))
			oracle := initial

			assertPieceTableMatchesOracle(t, pt, oracle, rng)

			type historyStep struct {
				redo Edit
				undo Edit
			}
			var history []historyStep

			const steps = 250
			for step := 0; step < steps; step++ {
				n := utf8.RuneCountInString(oracle)
				op := rng.Intn(4)
				var e Edit

				switch op {
				case 0: // Insert
					pos := rng.Intn(n + 1)
					e = Edit{Start: pos, End: pos, Text: randPieceText(rng, 10)}
					pt.Insert(e.Start, e.Text)
				case 1: // Delete
					a, b := rng.Intn(n+1), rng.Intn(n+1)
					if a > b {
						a, b = b, a
					}
					e = Edit{Start: a, End: b, Text: ""}
					pt.Delete(e.Start, e.End)
				case 2: // Replace
					a, b := rng.Intn(n+1), rng.Intn(n+1)
					if a > b {
						a, b = b, a
					}
					e = Edit{Start: a, End: b, Text: randPieceText(rng, 12)}
					pt.Replace(e.Start, e.End, e.Text)
				case 3: // Apply (including out-of-order / clamped bounds)
					a, b := rng.Intn(n+4)-1, rng.Intn(n+4)-1
					e = Edit{Start: a, End: b, Text: randPieceText(rng, 8)}
					pt.Apply(e)
				}

				inv := e.Invert(oracle)
				oracle = e.Apply(oracle)
				history = append(history, historyStep{redo: e, undo: inv})

				assertPieceTableMatchesOracle(t, pt, oracle, rng)
			}

			finalText := oracle

			// Undo all steps back to initial.
			for i := len(history) - 1; i >= 0; i-- {
				u := history[i].undo
				pt.Apply(u)
				oracle = u.Apply(oracle)
				if got := pt.Text(); got != oracle {
					t.Fatalf("undo step %d: got %q, want %q", i, got, oracle)
				}
			}

			if oracle != initial {
				t.Fatalf("after full undo: oracle = %q, want %q", oracle, initial)
			}
			assertPieceTableMatchesOracle(t, pt, initial, rng)

			// Redo all steps forward to finalText.
			for i, step := range history {
				pt.Apply(step.redo)
				oracle = step.redo.Apply(oracle)
				if got := pt.Text(); got != oracle {
					t.Fatalf("redo step %d: got %q, want %q", i, got, oracle)
				}
			}

			if oracle != finalText {
				t.Fatalf("after full redo: oracle = %q, want %q", oracle, finalText)
			}
			assertPieceTableMatchesOracle(t, pt, finalText, rng)
		})
	}
}

func makeBenchDoc(targetBytes int) []byte {
	line := []byte("func handleRequest(ctx context.Context, id int) error { return nil }\n")
	var b bytes.Buffer
	b.Grow(targetBytes + len(line))
	for b.Len() < targetBytes {
		b.Write(line)
	}
	return b.Bytes()
}

var benchSizes = []struct {
	name  string
	bytes int
}{
	{name: "10KB", bytes: 10 << 10},
	{name: "512KB", bytes: 512 << 10},
	{name: "5MB", bytes: 5 << 20},
}

func BenchmarkPieceTableLoad(b *testing.B) {
	for _, sz := range benchSizes {
		raw := makeBenchDoc(sz.bytes)
		text := string(raw)

		b.Run("PieceTable_"+sz.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for i := 0; i < b.N; i++ {
				pt := NewPieceTable(raw)
				_ = pt.LineCount()
			}
		})

		b.Run("Buffer_"+sz.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for i := 0; i < b.N; i++ {
				buf := NewBuffer("bench.go", raw)
				_ = buf.LineCount()
			}
		})

		b.Run("StringsSplit_"+sz.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for i := 0; i < b.N; i++ {
				lines := strings.Split(text, "\n")
				_ = len(lines)
			}
		})
	}
}

func BenchmarkPieceTableEditMiddle(b *testing.B) {
	for _, sz := range benchSizes {
		raw := makeBenchDoc(sz.bytes)
		baseText := string(raw)

		b.Run("PieceTable_"+sz.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				pt := NewPieceTable(raw)
				mid := pt.RuneLen() / 2
				b.StartTimer()
				for k := 0; k < 20; k++ {
					pt.Insert(mid+k, "x")
				}
				pt.Delete(mid, mid+20)
			}
		})

		b.Run("BufferSetText_"+sz.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				buf := NewBuffer("bench.go", raw)
				cur := baseText
				mid := len(cur) / 2
				b.StartTimer()
				for k := 0; k < 20; k++ {
					cur = Edit{Start: mid + k, End: mid + k, Text: "x"}.Apply(cur)
					buf.SetText(cur)
				}
				cur = Edit{Start: mid, End: mid + 20, Text: ""}.Apply(cur)
				buf.SetText(cur)
			}
		})
	}
}

func BenchmarkPieceTableLineLookup(b *testing.B) {
	for _, sz := range benchSizes {
		raw := makeBenchDoc(sz.bytes)

		b.Run("PieceTable_"+sz.name, func(b *testing.B) {
			pt := NewPieceTable(raw)
			pt.Insert(pt.RuneLen()/2, "// edited\n")
			midLine := pt.LineCount() / 2
			midOff := pt.OffsetAtLineCol(midLine, 4)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = pt.Line(midLine)
				_, _ = pt.LineColAtOffset(midOff)
			}
		})

		b.Run("StringsSplit_"+sz.name, func(b *testing.B) {
			text := string(raw)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				lines := strings.Split(text, "\n")
				_ = lines[len(lines)/2]
			}
		})
	}
}
