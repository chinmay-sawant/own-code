package app

import (
	"slices"
	"strings"
)

// "Ask about these lines" on the line card starts a new chat in the panel,
// with the lines attached, where the answer has room and can be followed up.

const (
	cardAskInput               = "inline-card-input"
	cardExplainDefaultQuestion = "Explain these lines: what they do, why they are written this way, and anything surprising."
)

func (a *App) askFromLineCard() {
	if a.page == nil || !a.inlineCard.Show {
		return
	}
	question := strings.TrimSpace(a.page.Form().FormValue(cardAskInput))
	if question == "" {
		return
	}
	a.askFromLineCardWith(question)
}

func (a *App) explainFromLineCard() {
	if a.page == nil || !a.inlineCard.Show {
		return
	}
	question := strings.TrimSpace(a.page.Form().FormValue(cardAskInput))
	if question == "" {
		question = cardExplainDefaultQuestion
	}
	a.askFromLineCardWith(question)
}

func (a *App) askFromLineCardWith(question string) {
	if a.page == nil || !a.inlineCard.Show {
		return
	}
	question = strings.TrimSpace(question)
	if question == "" {
		return
	}
	// Check everything before touching the current chat, so a refusal leaves
	// it, and the typed question, as they were.
	fail := func(msg string) {
		a.cardNote = msg
		a.refresh()
	}
	switch {
	case a.ws == nil || a.ws.Sample:
		fail("Open a project folder to use the chat.")
		return
	case !a.anyOpenCodeConnected():
		fail("Connect a provider in Settings first.")
		return
	case a.openCode.operation == openCodeOperationCreateSession:
		fail("A chat is still being created. Try again.")
		return
	}
	settings := openCodeSettingsValue(a.settings.OpenCode)
	_, _, modelOK := a.findOpenCodeModel(openCodeModelSelection(settings.ProviderID, settings.ModelID))
	if !modelOK && a.maybeAutoSelectDefaultModel() {
		settings = openCodeSettingsValue(a.settings.OpenCode)
		_, _, modelOK = a.findOpenCodeModel(openCodeModelSelection(settings.ProviderID, settings.ModelID))
	}
	if !modelOK {
		fail("Choose an available model in the chat first.")
		return
	}
	chip, err := a.lineCardChip()
	if err != nil {
		fail(err.Error())
		return
	}
	a.openCode.panelOpen, a.detailsNewer, a.termFocus = true, false, false
	if a.agentDockWidth() == 0 {
		fail("No room for the chat. Widen the window or zoom out.")
		return
	}

	// Sources the user attached go along; Ctrl+I's own chip is replaced. A
	// half-typed message in the composer comes back after the send.
	c := &a.openCode.composer
	a.openCode.heldDraft = c.text
	c.chips = slices.DeleteFunc(c.chips, func(e openCodeChip) bool {
		return e.Auto || (e.Kind == chip.Kind && e.Path == chip.Path && e.Detail == chip.Detail)
	})
	if err := a.addOpenCodeChip(chip); err != nil {
		fail(err.Error())
		return
	}
	a.page.Form().SetFormValue(cardAskInput, "")
	a.cardDraft, a.cardNote = "", ""
	a.closeInlineCard()

	a.openCode.historyOpen, a.openCode.modelMenuOpen, a.openCode.modeMenuOpen = false, false, false
	a.openCode.selectedSessionID = ""
	if err := a.submitOpenCodePrompt(question); err != nil {
		a.openCode.panelStatus = err.Error()
	}
	a.refresh()
}
