package app

import (
	"maps"
	"slices"
	"strings"
)

// openCodeWaiting is an approval whose card is not on screen: another chat's,
// or any chat's while the panel is closed or out of room. It only leads to the
// card; approving stays on the card, where the arguments are shown.
type openCodeWaiting struct {
	SessionID, Title string
	More             int  // further waiting chats
	Offscreen        bool // no visible panel: the status bar carries the notice
}

func (a *App) openCodeWaitingApproval() *openCodeWaiting {
	w := openCodeWaiting{Offscreen: a.agentDockWidth() == 0}
	for _, id := range slices.Sorted(maps.Keys(a.openCode.runs)) {
		if a.openCode.runs[id].approval == nil || (!w.Offscreen && id == a.openCode.selectedSessionID) {
			continue
		}
		if w.SessionID != "" {
			w.More++
			continue
		}
		w.SessionID = id
	}
	if w.SessionID == "" {
		return nil
	}
	w.Title = "Untitled session"
	for _, s := range a.openCode.sessions {
		if s.ID == w.SessionID && strings.TrimSpace(s.Title) != "" {
			w.Title = s.Title
		}
	}
	return &w
}

func sameOpenCodeWaiting(a, b *openCodeWaiting) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// showOpenCodeWaiting brings a waiting chat's approval card on screen. It never
// resolves the approval.
func (a *App) showOpenCodeWaiting(sessionID string) error {
	a.openCode.historyOpen, a.openCode.modelMenuOpen, a.openCode.modeMenuOpen = false, false, false
	a.openCode.panelOpen = true
	a.detailsNewer, a.termFocus = false, false
	if a.agentDockWidth() == 0 {
		a.showToast("info", "No room for the chat", "Widen the window or zoom out.")
	}
	// While a session operation runs, picking would cancel it (the history
	// list disables its rows then too).
	if sessionID != a.openCode.selectedSessionID && a.openCode.operation < openCodeOperationSessions {
		return a.selectOpenCodeSession(sessionID)
	}
	a.refresh()
	return nil
}
