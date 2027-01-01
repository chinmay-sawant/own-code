package app

import (
	"context"
	"time"

	"github.com/chinmay-sawant/ownframe"
)

const caretBlinkEvery = 500 * time.Millisecond

// blinkCaret hides and shows the edit caret twice a second, and keeps it
// solid for a full period after it moves.
func (a *App) blinkCaret(ctx context.Context, now time.Time) {
	if !a.editing || a.page == nil {
		a.caretDue = time.Time{}
		return
	}
	moved := a.editCaret != a.caretSeen
	if !moved && !a.caretDue.IsZero() && now.Before(a.caretDue) {
		return
	}
	off := !moved && !a.caretDue.IsZero() && !a.caretOff
	edit := ownframe.ElementEdit{ID: "code-body", RemoveClass: "caret-off"}
	if off {
		edit = ownframe.ElementEdit{ID: "code-body", AddClass: "caret-off"}
	}
	// A refused patch leaves the caret solid, which is harmless.
	_ = a.page.PatchElement(ctx, "code-body", edit)
	a.caretOff, a.caretSeen, a.caretDue = off, a.editCaret, now.Add(caretBlinkEvery)
	a.page.WantFrameIn(caretBlinkEvery)
}
