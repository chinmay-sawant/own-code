package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Follow-ups sent while a turn is running wait here, per session, and are sent
// one at a time as turns complete. A message only ever goes to the session it
// was typed in. One that cannot be sent (stopped or failed turn, stale context,
// other workspace) stays listed until the user sends or removes it. The queue
// is held in memory only.
const (
	// openCodeQueueLimit keeps the list short enough that Stop and Queue stay
	// on screen; the list does not scroll.
	openCodeQueueLimit        = 5
	openCodeQueueRemoveAction = "opencode-panel-queue-remove:"
	openCodeQueueSendAction   = "opencode-panel-queue-send:"
)

type openCodeQueued struct {
	id int
	// composer is the message with its attached context, as it was sent.
	composer openCodeComposer
	// held says why the message no longer sends by itself; "" while waiting.
	held string
}

// openCodeQueuedRow is the template view of one waiting message.
type openCodeQueuedRow struct {
	ID      int
	State   string
	Text    string
	CanSend bool
}

// queueOpenCodePrompt parks the composer's message behind the live turn.
func (a *App) queueOpenCodePrompt(sessionID, prompt string) error {
	if len(a.openCode.queued[sessionID]) >= openCodeQueueLimit {
		// The Send button has already emptied the box; give the text back.
		if a.openCode.composer.text == "" {
			a.openCode.composer.text = prompt
			if a.page != nil {
				a.page.Form().SetFormValue("opencode-prompt", prompt)
			}
		}
		a.openCode.panelStatus = fmt.Sprintf("Queue full (%d). Remove one or wait.", openCodeQueueLimit)
		a.refresh()
		return nil
	}
	c := a.openCode.composer
	c.text, c.hist = prompt, composerHistory{}
	if a.openCode.queued == nil {
		a.openCode.queued = map[string][]openCodeQueued{}
	}
	a.openCode.queueSeq++
	a.openCode.queued[sessionID] = append(a.openCode.queued[sessionID], openCodeQueued{id: a.openCode.queueSeq, composer: c})
	a.clearOpenCodeComposer()
	a.openCode.panelStatus = "Queued. It is sent when this turn finishes."
	a.refresh()
	return nil
}

// openCodeQueueTurnEnded sends the next waiting message after a completed turn,
// or holds all of them when the turn was stopped or failed. A turn that ended
// before its queued message was saved to history puts that message back.
func (a *App) openCodeQueueTurnEnded(run *openCodeRun, status string, saved []openCodeTranscriptMessage) {
	sessionID := run.sessionID
	completed := status == openCodeTurnCompleted && !run.stopping
	if run.queued != nil && !slices.ContainsFunc(saved, func(m openCodeTranscriptMessage) bool {
		return m.TurnID == run.turnID && m.Role == "user"
	}) {
		item := *run.queued
		item.held, completed = status, false
		a.openCode.queued[sessionID] = slices.Insert(a.openCode.queued[sessionID], 0, item)
	}
	queue := a.openCode.queued[sessionID]
	if !completed {
		for i := range queue {
			if queue[i].held == "" {
				queue[i].held = "the turn did not complete"
			}
		}
		return
	}
	i := slices.IndexFunc(queue, func(q openCodeQueued) bool { return q.held == "" })
	if i < 0 {
		return
	}
	for _, s := range a.openCode.sessions {
		if s.ID == sessionID {
			a.sendOpenCodeQueued(sessionID, i)
			return
		}
	}
	queue[i].held = "its workspace is not open"
}

// sendOpenCodeQueued submits one waiting message to its own session, which may
// not be the one on screen. The user's draft and view are left as they were.
func (a *App) sendOpenCodeQueued(sessionID string, i int) {
	item := a.openCode.queued[sessionID][i]
	selected, draft, held := a.openCode.selectedSessionID, a.openCode.composer, a.openCode.heldDraft
	status, retry, scroll := a.openCode.panelStatus, a.openCode.retryText, a.openCode.scroll

	a.openCode.selectedSessionID, a.openCode.composer, a.openCode.heldDraft = sessionID, item.composer, ""
	// Taken off the queue first: submit queues again if a run is already live.
	a.openCode.queued[sessionID] = slices.Delete(a.openCode.queued[sessionID], i, i+1)
	err := a.submitOpenCodePrompt(item.composer.text)
	if run := a.openCodeRunFor(sessionID); run != nil {
		// Kept until the turn is known to have saved it.
		run.queued = &item
	} else {
		item.held = a.openCode.panelStatus
		if err != nil {
			item.held = err.Error()
		}
		a.openCode.queued[sessionID] = slices.Insert(a.openCode.queued[sessionID], i, item)
	}

	a.openCode.selectedSessionID, a.openCode.composer, a.openCode.heldDraft = selected, draft, held
	if selected != sessionID {
		a.openCode.panelStatus, a.openCode.retryText, a.openCode.scroll = status, retry, scroll
	}
	if a.page != nil && a.opencodeCredentialInput("opencode-prompt") != draft.text {
		a.page.Form().SetFormValue("opencode-prompt", draft.text)
	}
	a.refresh()
}

// openCodeQueueAction handles the Remove and Send buttons of the selected
// session's waiting messages.
func (a *App) openCodeQueueAction(action string) error {
	sessionID := a.openCode.selectedSessionID
	rest, send := strings.CutPrefix(action, openCodeQueueSendAction)
	if !send {
		rest = strings.TrimPrefix(action, openCodeQueueRemoveAction)
	}
	id, err := strconv.Atoi(rest)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(a.openCode.queued[sessionID], func(q openCodeQueued) bool { return q.id == id })
	switch {
	case i < 0:
		return nil
	case !send:
		a.openCode.queued[sessionID] = slices.Delete(a.openCode.queued[sessionID], i, i+1)
		a.openCode.panelStatus = "Removed the queued message."
		a.refresh()
	case a.openCodeRunFor(sessionID) == nil:
		a.sendOpenCodeQueued(sessionID, i)
	}
	return nil
}

func (a *App) openCodeQueueRows(sessionID string, running bool) []openCodeQueuedRow {
	var rows []openCodeQueuedRow
	for _, q := range a.openCode.queued[sessionID] {
		row := openCodeQueuedRow{
			ID: q.id, State: "Queued",
			Text:    truncateOpenCodeText(strings.Join(strings.Fields(openCodeTypedPart(q.composer.text)), " "), 80),
			CanSend: q.held != "" && !running,
		}
		if q.held != "" {
			row.State = "Not sent: " + truncateOpenCodeText(strings.TrimSuffix(q.held, "."), 100)
		}
		if n := len(q.composer.chips); n > 0 {
			row.State += " · " + strconv.Itoa(n) + " attached"
		}
		rows = append(rows, row)
	}
	return rows
}
