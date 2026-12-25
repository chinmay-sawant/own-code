package app

import (
	"unicode"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

// Word boundaries for Ctrl+Left, Ctrl+Right, Ctrl+Backspace and Ctrl+Delete.
// A run of one class is one word: identifier runes (letters, digits, '_'),
// then a run of any other symbol, so "foo.bar(" has the words foo, ., bar, (.
// Horizontal whitespace is skipped on the way. A newline is never skipped as
// whitespace: moving across one takes its own step, so the caret stops at
// line ends and a word delete never swallows more than one line break.

type wordClass int

const (
	wordSpace wordClass = iota // horizontal whitespace
	wordIdent
	wordSymbol
	wordNewline
)

func classOf(r rune) wordClass {
	switch {
	case r == '\n':
		return wordNewline
	case unicode.IsSpace(r):
		return wordSpace
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return wordIdent
	default:
		return wordSymbol
	}
}

// wordLeft returns the caret offset one word to the left of caret.
func wordLeft(runes []rune, caret int) int {
	start := edit.ClampPos(caret, len(runes))
	i := start

	for i > 0 && classOf(runes[i-1]) == wordSpace {
		i--
	}

	switch {
	case i == 0:
		return 0
	case classOf(runes[i-1]) == wordNewline:
		if i != start {
			// Only indentation was skipped: stop at the line start.
			return i
		}

		return i - 1
	}

	class := classOf(runes[i-1])
	for i > 0 && classOf(runes[i-1]) == class {
		i--
	}

	return i
}

// wordRight returns the caret offset one word to the right of caret, at the
// end of that word.
func wordRight(runes []rune, caret int) int {
	n := len(runes)
	i := edit.ClampPos(caret, n)

	if i < n && classOf(runes[i]) == wordNewline {
		return i + 1
	}

	for i < n && classOf(runes[i]) == wordSpace {
		i++
	}

	if i == n || classOf(runes[i]) == wordNewline {
		return i
	}

	class := classOf(runes[i])
	for i < n && classOf(runes[i]) == class {
		i++
	}

	return i
}

// moveEditWord steps one word left (dir < 0) or right (dir >= 0) from caret.
func moveEditWord(runes []rune, caret, dir int) int {
	if dir < 0 {
		return wordLeft(runes, caret)
	}

	return wordRight(runes, caret)
}

// editTextEnd is the offset after the last character of the last line. The
// buffer text ends with a newline that has no row after it.
func editTextEnd(runes []rune) int {
	n := len(runes)
	if n > 0 && runes[n-1] == '\n' {
		return n - 1
	}

	return n
}

// moveEditCaret computes the next caret offset for a navigation key.
func moveEditCaret(runes []rune, caret int, key string, ctrl bool, moveVertical func([]rune, int, int) int) int {
	return min(rawEditMove(runes, caret, key, ctrl, moveVertical), editTextEnd(runes))
}

func rawEditMove(runes []rune, caret int, key string, ctrl bool, moveVertical func([]rune, int, int) int) int {
	caret = edit.ClampPos(caret, len(runes))

	switch key {
	case "arrowleft":
		if ctrl {
			return moveEditWord(runes, caret, -1)
		}

		return max(0, caret-1)
	case "arrowright":
		if ctrl {
			return moveEditWord(runes, caret, 1)
		}

		return min(len(runes), caret+1)
	case "arrowup":
		if moveVertical != nil {
			return moveVertical(runes, caret, -1)
		}

		return editMoveLine(runes, caret, -1)
	case "arrowdown":
		if moveVertical != nil {
			return moveVertical(runes, caret, 1)
		}

		return editMoveLine(runes, caret, 1)
	case "home":
		if ctrl {
			return 0
		}

		return lineStart(runes, caret)
	case "end":
		if ctrl {
			return editTextEnd(runes)
		}

		return lineEnd(runes, caret)
	case "pageup":
		return editMoveLines(runes, caret, -editPageLines)
	case "pagedown":
		return editMoveLines(runes, caret, editPageLines)
	default:
		return caret
	}
}

// moveCursorSet moves every cursor in cs independently for a navigation key and
// normalizes the resulting CursorSet (merging any colliding cursors).
func moveCursorSet(text string, cs edit.CursorSet, key string, ctrl, shift bool, moveVertical func([]rune, int, int) int) edit.CursorSet {
	runes := []rune(text)
	n := len(runes)
	cs = cs.Normalize(n)
	if len(cs.Selections) == 0 {
		return edit.SingleCursor(edit.TextSelection{})
	}

	next := make([]edit.TextSelection, len(cs.Selections))
	for i, sel := range cs.Selections {
		caret := moveEditCaret(runes, sel.Caret, key, ctrl, moveVertical)
		anchor := sel.Anchor
		if !shift {
			anchor = caret
		}
		next[i] = edit.TextSelection{Anchor: anchor, Caret: caret}
	}

	return (edit.CursorSet{Selections: next, Primary: cs.Primary}).Normalize(n)
}
