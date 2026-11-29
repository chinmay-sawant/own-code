package app

import (
	"context"
	"time"
	"unicode"
)

// Undo history for the chat composer. ownframe's textarea keeps none, so the
// composer records its own, grouped the way the code editor groups typing (see
// text_edit_coalesce.go): a run of typing in one word, or a run of deletes, is
// one step; a paste, Enter, a replaced selection or a cut is a step of its own;
// a pause or a space after a word starts a new step. The composer text is at
// most 12000 bytes and the history 100 steps, so steps are plain snapshots.

const openCodeComposerUndoLimit = 100

type composerHistory struct {
	undo, redo []string // texts to restore
	// seen is the text this history last observed. A different composer text
	// means it was set from outside (send, a draft, a session switch), so the
	// history no longer applies and starts over.
	seen string

	kind     editRunKind
	lastEnd  int // rune index just after the last edit
	lastRune rune
	at       time.Time
}

func (h *composerHistory) reset() { *h = composerHistory{} }

// observe records the change from old to next, as one input event reports it.
func (h *composerHistory) observe(old, next string) {
	if old != h.seen {
		h.reset()
	}

	if next == old {
		return
	}

	oldR, nextR := []rune(old), []rune(next)
	pre := 0
	for pre < len(oldR) && pre < len(nextR) && oldR[pre] == nextR[pre] {
		pre++
	}

	suf := 0
	for suf < len(oldR)-pre && suf < len(nextR)-pre && oldR[len(oldR)-1-suf] == nextR[len(nextR)-1-suf] {
		suf++
	}

	deleted, inserted := len(oldR)-pre-suf, len(nextR)-pre-suf

	var kind editRunKind

	var ins rune

	switch {
	case deleted == 0 && inserted == 1 && nextR[pre] != '\n':
		kind, ins = editRunTyping, nextR[pre]
	case deleted == 1 && inserted == 0:
		kind = editRunDeleting
	}

	now := editClock()
	join := kind != editRunNone && h.kind == kind && len(h.undo) > 0 && now.Sub(h.at) <= editCoalesceGap

	if join {
		switch kind {
		case editRunTyping:
			// A space after a word closes that word's step.
			join = pre == h.lastEnd && (!unicode.IsSpace(ins) || unicode.IsSpace(h.lastRune))
		case editRunDeleting:
			join = pre+deleted == h.lastEnd || pre == h.lastEnd
		case editRunNone:
		}
	}

	if !join {
		h.undo = append(h.undo, old)
		if len(h.undo) > openCodeComposerUndoLimit {
			h.undo = h.undo[1:]
		}
	}

	h.redo = nil
	h.kind, h.lastRune, h.at, h.seen = kind, ins, now, next
	h.lastEnd = pre + inserted
}

// stepBack returns the text one undo step before cur.
func (h *composerHistory) stepBack(cur string) (string, bool) {
	if cur != h.seen || len(h.undo) == 0 {
		return "", false
	}

	text := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, cur)
	h.kind, h.seen = editRunNone, text

	return text, true
}

// stepForward returns the text one redo step after cur.
func (h *composerHistory) stepForward(cur string) (string, bool) {
	if cur != h.seen || len(h.redo) == 0 {
		return "", false
	}

	text := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, cur)
	h.kind, h.seen = editRunNone, text

	return text, true
}

// textFieldHasFocus reports whether any text field owns the keyboard. Undo and
// redo then belong to that field, never to the hunk-revert history.
func (a *App) textFieldHasFocus() bool {
	return a.page != nil && textFieldFocused(a.page.Form().FocusID())
}

// composerFocused reports whether the chat composer owns the keyboard.
func (a *App) composerFocused() bool {
	return a.page != nil && a.page.Form().FocusID() == "opencode-prompt"
}

// stepOpenCodeComposer undoes (back) or redoes the composer text.
func (a *App) stepOpenCodeComposer(ctx context.Context, back bool) error {
	c := &a.openCode.composer

	var (
		text string
		ok   bool
	)

	if back {
		text, ok = c.hist.stepBack(c.text)
	} else {
		text, ok = c.hist.stepForward(c.text)
	}

	if !ok {
		return nil
	}

	c.text = text
	c.mentionIndex, c.mentionDismissed = 0, false
	a.page.Form().SetFormValue("opencode-prompt", text)
	a.refresh()

	return a.page.Redraw(ctx)
}
