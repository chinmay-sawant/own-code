package app

import (
	"time"
	"unicode"
	"unicode/utf8"
)

// Undo grouping, in the manner of VS Code: undoing a run of typing or deleting
// steps back over the run, not one character at a time. A run continues while
// each edit is the same kind, in the same file, next to the previous one, and
// within editCoalesceGap of it. Pasting, Enter, a replaced selection, a word
// delete, a caret jump, and any other change that opens its own undo record
// (find and replace, formatting, an accepted agent edit) always end the run.
// Typing a space after a word also ends it, so a sentence undoes word by word.

// editCoalesceGap is the longest pause that still continues a run.
const editCoalesceGap = 1500 * time.Millisecond

// editClock is a seam so tests control time.
var editClock = time.Now

type editRunKind uint8

const (
	editRunNone editRunKind = iota
	editRunTyping
	editRunDeleting
)

// editRun describes the last single-character edit, so the next one can join
// its undo record. The zero value is "no run".
type editRun struct {
	kind     editRunKind
	path     string
	caret    int  // caret after the last edit; the next edit must touch it
	lastRune rune // typing only: the rune just inserted
	at       time.Time
}

// resetEditRun ends the current run.
func (a *App) resetEditRun() { a.editRun = editRun{} }

// joinsEditRun reports whether the edit replacing runes[start:end] with insert
// continues the current run, and returns the kind it would have. A false result
// with a non-zero kind means: start a new undo record, then begin a run of
// that kind. A zero kind means the edit is never part of a run.
func (a *App) joinsEditRun(start, end int, insert string) (bool, editRunKind) {
	if a.edit == nil {
		return false, editRunNone
	}

	insertRunes := utf8.RuneCountInString(insert)
	deleted := end - start

	var kind editRunKind

	switch {
	case deleted == 0 && insertRunes == 1 && insert != "\n":
		kind = editRunTyping
	case deleted == 1 && insertRunes == 0:
		kind = editRunDeleting
	default:
		return false, editRunNone
	}

	// The run can only join a record that is still the newest and still open;
	// clearing history or an undo leaves none.
	n := len(a.editUndo)
	if n == 0 || !a.editUndo[n-1].open {
		return false, kind
	}

	r := a.editRun
	if r.kind != kind || r.path != a.edit.Path || editClock().Sub(r.at) > editCoalesceGap {
		return false, kind
	}

	switch kind {
	case editRunTyping:
		if start != r.caret {
			return false, kind
		}
		// A space after a word closes that word's step.
		next, _ := utf8.DecodeRuneInString(insert)
		if unicode.IsSpace(next) && !unicode.IsSpace(r.lastRune) {
			return false, kind
		}
	case editRunDeleting:
		// Backspace deletes just before the caret, Delete just after it.
		if end != r.caret && start != r.caret {
			return false, kind
		}
	case editRunNone:
	}

	return true, kind
}

// noteEditRun records the edit just applied so the next one can join it.
func (a *App) noteEditRun(kind editRunKind, insert string) {
	if kind == editRunNone || a.edit == nil {
		a.resetEditRun()

		return
	}

	last, _ := utf8.DecodeLastRuneInString(insert)
	a.editRun = editRun{kind: kind, path: a.edit.Path, caret: a.editCaret, lastRune: last, at: editClock()}
}
