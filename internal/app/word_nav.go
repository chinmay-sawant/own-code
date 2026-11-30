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
