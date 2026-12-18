// Package edit is the text buffer and selection model behind the editor:
// the unsaved text of one open file and the anchor/caret selection over it.
package edit

import (
	"strings"
	"unicode/utf8"
)

// pieceTableThreshold is the byte size above which Buffer skips eager
// Line-slice splitting on load and edits, building Lines only on LinesSlice().
const pieceTableThreshold = 64 << 10

// Buffer is the unsaved text of one open file, backed by a PieceTable.
// Lines holds the split lines for small buffers or after LinesSlice(); Text
// serializes the buffer with one trailing newline so a normal save keeps the
// file's last newline.
type Buffer struct {
	Path  string
	Lines []string
	Dirty bool
	// Original is the Text value the buffer opened or last saved with.
	Original string
	// Cursors holds the active multi-cursor / selection set when more than one
	// cursor is active, synced with the primary anchor/caret.
	Cursors CursorSet
	// BoxOrigin remembers the anchor (line, col) during column/box selection.
	BoxOrigin *[2]int

	pt         *PieceTable
	linesDirty bool
}

// NewBuffer parses a file into the edit buffer. CRLF becomes LF, one trailing
// newline is ensured for non-empty buffers, and an empty file has zero lines.
func NewBuffer(path string, raw []byte) *Buffer {
	pt := newPieceTableFromNormalized(normalizeCRLFBytesEnsureTrailingNL(raw))
	text := pt.Text()

	b := &Buffer{
		Path:     path,
		Original: text,
		Cursors:  SingleCursor(TextSelection{}),
		pt:       pt,
	}
	b.syncLinesCache()

	return b
}

// Text returns the text a save would write.
func (b *Buffer) Text() string {
	b.ensurePT()

	return b.pt.Text()
}

// RuneLen returns the number of runes in the buffer.
func (b *Buffer) RuneLen() int {
	b.ensurePT()

	return b.pt.RuneLen()
}

// SetText replaces the buffer contents from editor text. The buffer is dirty
// only when the new text differs from the text it opened or last saved with.
func (b *Buffer) SetText(text string) {
	b.ensurePT()

	norm := normalizeBufferText(text)
	switch {
	case norm == "":
		if b.pt.ByteLen() != 0 {
			b.pt = NewPieceTable(nil)
		}
	case b.pt.textValid && b.pt.cachedText == norm:
		// Unchanged text; keep existing PieceTable intact.
	case b.pt.ByteLen() > pieceTableThreshold:
		b.applyTextDiffToPT(norm)
	default:
		b.pt = newPieceTableFromNormalized([]byte(norm))
		b.pt.setCachedText(norm)
	}

	b.afterMutate()
}

// Apply applies e (in rune offsets) to the buffer without splitting all lines.
func (b *Buffer) Apply(e Edit) {
	b.ensurePT()

	b.pt.Apply(e)
	if b.pt.ByteLen() > 0 && !b.pt.endsWithNewline() {
		b.pt.Insert(b.pt.RuneLen(), "\n")
	}

	b.afterMutate()
}

// CursorSetFor returns the normalized CursorSet for the buffer. When no
// multi-cursor state is stored (len <= 1), it falls back to the supplied
// single anchor/caret pair so single-cursor callers stay authoritative.
func (b *Buffer) CursorSetFor(anchor, caret int) CursorSet {
	n := b.RuneLen()
	if b.Cursors.IsMulti() {
		return b.Cursors.Normalize(n)
	}

	return SingleCursor(TextSelection{Anchor: anchor, Caret: caret}).Normalize(n)
}

// SetCursorSet stores cs normalized to the current buffer length and returns
// the primary anchor and caret offsets.
func (b *Buffer) SetCursorSet(cs CursorSet) (anchor, caret int) {
	n := b.RuneLen()
	if len(cs.Selections) == 0 {
		cs = SingleCursor(TextSelection{})
	}
	b.Cursors = cs.Normalize(n)
	p := b.Cursors.PrimarySelection()

	return p.Anchor, p.Caret
}

// SetSingleCursor resets Cursors to one selection and clears any box origin.
func (b *Buffer) SetSingleCursor(anchor, caret int) (int, int) {
	b.BoxOrigin = nil

	return b.SetCursorSet(SingleCursor(TextSelection{Anchor: anchor, Caret: caret}))
}

// LineCount returns the number of editable lines.
func (b *Buffer) LineCount() int {
	b.ensurePT()
	if b.pt.ByteLen() == 0 {
		return 0
	}
	if b.pt.endsWithNewline() {
		return b.pt.totalLineBreaks
	}

	return b.pt.totalLineBreaks + 1
}

// Line returns the zero-based editable line without its trailing newline, or ""
// if index is out of range.
func (b *Buffer) Line(index int) string {
	b.ensurePT()
	if index < 0 || index >= b.LineCount() {
		return ""
	}

	return b.pt.Line(index)
}

// LinesSlice returns the editable lines, building and caching Buffer.Lines on
// demand when the buffer was edited lazily.
func (b *Buffer) LinesSlice() []string {
	b.ensurePT()
	if !b.linesDirty {
		return b.Lines
	}

	b.Lines = b.buildLinesSlice()
	b.linesDirty = false

	return b.Lines
}

// Save serializes the buffer for the workspace writer. It does not touch
// disk.
func (b *Buffer) Save() []byte {
	return []byte(b.Text())
}

// MarkSaved records the current text as the saved text.
func (b *Buffer) MarkSaved() {
	b.Original = b.Text()
	b.Dirty = false
}

func (b *Buffer) ensurePT() {
	if b.pt != nil {
		return
	}

	b.pt = newPieceTableFromNormalized([]byte(JoinLines(b.Lines)))
}

func (b *Buffer) afterMutate() {
	b.Dirty = !b.pt.equalsString(b.Original)

	if len(b.Cursors.Selections) > 0 {
		b.Cursors = b.Cursors.Normalize(b.pt.RuneLen())
	}

	b.syncLinesCache()
}

func (b *Buffer) syncLinesCache() {
	if b.pt.ByteLen() <= pieceTableThreshold {
		b.Lines = b.buildLinesSlice()
		b.linesDirty = false

		return
	}

	b.Lines = nil
	b.linesDirty = true
}

func (b *Buffer) buildLinesSlice() []string {
	if b.pt.ByteLen() == 0 {
		return nil
	}

	return strings.Split(strings.TrimSuffix(b.pt.Text(), "\n"), "\n")
}

func (b *Buffer) applyTextDiffToPT(norm string) {
	old := b.pt.Text()
	if old == norm {
		return
	}

	limit := min(len(old), len(norm))
	prefix := 0
	for prefix < limit && old[prefix] == norm[prefix] {
		prefix++
	}
	if prefix < len(old) {
		for prefix > 0 && !utf8.RuneStart(old[prefix]) {
			prefix--
		}
	}

	maxSuffix := min(len(old)-prefix, len(norm)-prefix)
	suffix := 0
	for suffix < maxSuffix && old[len(old)-1-suffix] == norm[len(norm)-1-suffix] {
		suffix++
	}
	for suffix > 0 && (!utf8.RuneStart(old[len(old)-suffix]) || !utf8.RuneStart(norm[len(norm)-suffix])) {
		suffix--
	}

	if prefix+suffix > len(old)/2 {
		startRune := utf8.RuneCountInString(old[:prefix])
		delRunes := utf8.RuneCountInString(old[prefix : len(old)-suffix])
		b.pt.Replace(startRune, startRune+delRunes, norm[prefix:len(norm)-suffix])
		b.pt.setCachedText(norm)

		return
	}

	b.pt = newPieceTableFromNormalized([]byte(norm))
	b.pt.setCachedText(norm)
}

func normalizeBufferText(text string) string {
	text = normalizeCRLFString(text)
	if text == "" {
		return ""
	}
	if text[len(text)-1] != '\n' {
		return text + "\n"
	}

	return text
}

// JoinLines writes lines as text with one trailing newline. A zero-line
// buffer writes nothing.
func JoinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}

	return strings.Join(lines, "\n") + "\n"
}

// ClampPos bounds a buffer position to [0, n].
func ClampPos(pos, n int) int {
	if pos < 0 {
		return 0
	}

	if pos > n {
		return n
	}

	return pos
}
