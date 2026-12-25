package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

func TestCardQuestionOpensANewChat(t *testing.T) {
	a := inlineEditorApp(t, "func f() int {\n\treturn 1\n}\n", 0, 0, &inlineFake{reply: "one"})
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	a.settingsPath = t.TempDir() + "/settings.json"
	ctx := context.Background()
	a.showInlineCard(2)
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	clickCentre(t, a, ctx, cardAskInput)
	if !a.inlineCard.Show || a.page.Form().FocusID() != cardAskInput {
		t.Fatalf("show=%v focus=%q", a.inlineCard.Show, a.page.Form().FocusID())
	}

	// Refused: nothing about the current chat changes and the card stays.
	a.openCode.connected = false
	a.openCode.selectedSessionID = "old"
	a.page.Form().SetFormValue(cardAskInput, "why?")
	a.askFromLineCard()
	if !a.inlineCard.Show || a.openCode.selectedSessionID != "old" || a.cardNote == "" {
		t.Fatalf("refusal: show=%v session=%q note=%q", a.inlineCard.Show, a.openCode.selectedSessionID, a.cardNote)
	}

	a.openCode.connected = true
	a.openCode.consoleClient = &opencode.ConsoleClient{}
	a.openCode.composer.text = "half typed"
	if err := a.onSubmit(ctx); err != nil {
		t.Fatal(err)
	}
	if a.inlineCard.Show || !a.openCode.panelOpen {
		t.Fatalf("card=%v panel=%v note=%q", a.inlineCard.Show, a.openCode.panelOpen, a.cardNote)
	}
	for end := time.Now().Add(5 * time.Second); a.openCode.pendingPrompt != "" || len(a.openCode.runs) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("turn never finished: %q", a.openCode.panelStatus)
		}
		a.receiveOpenCode(ctx)
	}
	if a.openCode.selectedSessionID == "" || a.openCode.selectedSessionID == "old" {
		t.Fatalf("session %q", a.openCode.selectedSessionID)
	}
	var all strings.Builder
	for _, m := range a.openCode.messages {
		all.WriteString(m.Text + "\n")
	}
	if !strings.Contains(all.String(), "why?") || !strings.Contains(all.String(), "lines main.go") {
		t.Fatalf("messages: %q status=%q", all.String(), a.openCode.panelStatus)
	}
	if a.openCode.composer.text != "half typed" || len(a.openCode.composer.chips) != 0 {
		t.Fatalf("composer %+v", a.openCode.composer)
	}
}
