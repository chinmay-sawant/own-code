// Package undolog keeps each file's undo and redo stacks on disk so they
// survive a restart. It stores one private, versioned file per path.
//
// Every offset (Apply.Start, Apply.End, Caret, Anchor and the cursor set) is a
// rune offset, as in internal/edit. Apply is applied to the text current when
// the record is popped; Caret, Anchor and Cursors belong to the text it
// produces.
package undolog

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

// Format is the encoding and line ending a record installs when applied.
type Format struct{ Encoding, EOL string }

// Record is one undo or redo step.
type Record struct {
	Apply         edit.Edit
	Caret, Anchor int
	Cursors       edit.CursorSet // empty unless multi-cursor was active
	Format        *Format
}

// History is one file's stacks. Both are ordered oldest first: the last element
// is applied next.
type History struct {
	Path                    string
	TextDigest, SavedDigest [32]byte // Digest of the current and saved text
	DraftGeneration         uint64
	Undo, Redo              []Record
}

// Digest identifies an editor text.
func Digest(text string) [32]byte { return sha256.Sum256([]byte(text)) }

// Verify reports whether h fits text: the digest matches and both stacks replay
// on scratch copies with every range and cursor set valid.
func (h History) Verify(text string) error {
	if Digest(text) != h.TextDigest {
		return errors.New("undo history belongs to different text")
	}
	for _, stack := range [][]Record{h.Undo, h.Redo} {
		scratch := []rune(text)
		for i := len(stack) - 1; i >= 0; i-- {
			r := stack[i]
			e := r.Apply
			if e.Start < 0 || e.End < e.Start || e.End > len(scratch) || !utf8.ValidString(e.Text) {
				return fmt.Errorf("undo record %d: range %d-%d does not fit %d runes", i, e.Start, e.End, len(scratch))
			}
			scratch = slices.Replace(scratch, e.Start, e.End, []rune(e.Text)...)
			n := len(scratch)
			if r.Caret < 0 || r.Caret > n || r.Anchor < 0 || r.Anchor > n {
				return fmt.Errorf("undo record %d: caret outside the text", i)
			}
			// A stored set is already normalized, so normalizing changes nothing.
			norm := r.Cursors.Normalize(n)
			if norm.Primary != r.Cursors.Primary || !slices.Equal(norm.Selections, r.Cursors.Selections) {
				return fmt.Errorf("undo record %d: broken cursor set", i)
			}
		}
	}
	return nil
}
