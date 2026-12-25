package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLineCardAttachesToChat(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("one\ntwo\nthree\nfour\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	ctx := context.Background()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	chips := func() []openCodeChip { return a.openCode.composer.chips }

	// Chat closed: Ctrl+I only opens the card.
	a.showInlineCardAtCurrent()
	if !a.inlineCard.Show || len(chips()) != 0 {
		t.Fatalf("closed chat: card=%v chips=%d", a.inlineCard.Show, len(chips()))
	}

	// The button opens the chat and attaches.
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	clickCentre(t, a, ctx, "inline-card-attach")
	if !a.openCode.panelOpen || len(chips()) != 1 || chips()[0].Auto {
		t.Fatalf("button: open=%v chips=%+v status=%q", a.openCode.panelOpen, chips(), a.openCode.panelStatus)
	}

	// Chat open: Ctrl+I attaches by itself and replaces its own last chip only.
	for _, line := range []int{2, 3} {
		a.showInlineCard(line)
		a.attachLineCard(true)
	}
	if len(chips()) != 2 || chips()[1].StartLine != 3 || !chips()[1].Auto {
		t.Fatalf("auto: %+v", chips())
	}
	a.showInlineCardAtCurrent()
	if len(chips()) != 1 || !strings.HasPrefix(chips()[0].Detail, "lines 1") {
		t.Fatalf("Ctrl+I on the pinned line: %+v", chips())
	}

	if _, err := a.composeOpenCodeUserText("explain"); err != nil {
		t.Fatalf("compose: %v", err)
	}
	a.docs[chips()[0].Path].Lines[0] = "changed"
	if _, err := a.composeOpenCodeUserText("explain"); err == nil {
		t.Fatal("changed lines were sent as current")
	}
}
