// Package edit is the text buffer and selection model behind the editor:
// the unsaved text of one open file and the anchor/caret selection over it.
package edit

import (
	"strings"
	"unicode/utf8"
)

// Buffer is the unsaved text of one open file. Lines are the editable
// form; Text serializes them with one trailing newline so a normal save keeps
// the file's last newline.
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
}

// NewBuffer parses a file into lines. CRLF becomes LF, one trailing
// newline is dropped before splitting, and an empty file has zero lines.
func NewBuffer(path string, raw []byte) *Buffer {
	lines := splitEditLines(string(raw))
	text := JoinLines(lines)

	return &Buffer{
		Path:     path,
		Lines:    lines,
		Original: text,
		Cursors:  SingleCursor(TextSelection{}),
	}
}

// Text returns the text a save would write.
func (b *Buffer) Text() string {
	return JoinLines(b.Lines)
}

// SetText replaces the lines from editor text. The buffer is dirty only when
// the new text differs from the text it opened or last saved with.
func (b *Buffer) SetText(text string) {
	b.Lines = splitEditLines(text)
	b.Dirty = b.Text() != b.Original
	if len(b.Cursors.Selections) > 0 {
		b.Cursors = b.Cursors.Normalize(utf8.RuneCountInString(b.Text()))
	}
}

// CursorSetFor returns the normalized CursorSet for the buffer. When no
// multi-cursor state is stored (len <= 1), it falls back to the supplied
// single anchor/caret pair so single-cursor callers stay authoritative.
func (b *Buffer) CursorSetFor(anchor, caret int) CursorSet {
	n := utf8.RuneCountInString(b.Text())
	if b.Cursors.IsMulti() {
		return b.Cursors.Normalize(n)
	}

	return SingleCursor(TextSelection{Anchor: anchor, Caret: caret}).Normalize(n)
}

// SetCursorSet stores cs normalized to the current buffer length and returns
// the primary anchor and caret offsets.
func (b *Buffer) SetCursorSet(cs CursorSet) (anchor, caret int) {
	n := utf8.RuneCountInString(b.Text())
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
	return len(b.Lines)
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

// splitEditLines normalizes CRLF and splits the trailing newline sentinel off
// the text. An empty file is zero lines, not one empty line; a file holding
// only a newline is one empty line.
func splitEditLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}

	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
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
