package app

import (
	"testing"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

func TestOpenCodeModelSubscriptionFilter(t *testing.T) {
	a := newRunTestApp(t)
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.consoleModels = []opencode.ConsoleModel{
		menuModel("a", "Alpha", "apple", true),
		cliTestModel(agent.BackendClaude, "claude-cli", "Claude Code", "sonnet", "Claude Sonnet", agent.ProtocolCLIClaude),
	}
	if err := a.openCodeChromeAction("opencode-panel-model-toggle"); err != nil {
		t.Fatal(err)
	}

	shown := func() (string, []string) {
		v := a.openCodePanelView()
		var keys []string
		for _, g := range v.ModelGroups {
			for _, m := range g.Models {
				keys = append(keys, m.Key)
			}
		}
		return v.ModelProviderLabel, keys
	}
	selected := a.openCodePanelView().ModelLabel
	for _, want := range []struct {
		label string
		count int
		key   string
	}{{"All", 2, "a/apple"}, {"OpenCode", 1, "a/apple"}, {"Claude", 1, "claude-cli/sonnet"}, {"All", 2, "a/apple"}} {
		label, keys := shown()
		if label != want.label || len(keys) != want.count || keys[0] != want.key {
			t.Fatalf("filter = %q %v, want %+v", label, keys, want)
		}
		// Open the dropdown and pick the next entry.
		if err := a.openCodeChromeAction(openCodeModelProviderAction); err != nil {
			t.Fatal(err)
		}
		options := a.openCodePanelView().ModelProviderOptions
		if len(options) != 3 {
			t.Fatalf("dropdown = %+v", options)
		}
		next := 0
		for i, o := range options {
			if o.Selected {
				next = (i + 1) % len(options)
			}
		}
		if err := a.openCodeChromeAction(openCodeModelProviderAction + ":" + options[next].ID); err != nil {
			t.Fatal(err)
		}
		if got := a.openCodePanelView().ModelProviderOptions; got != nil {
			t.Fatalf("dropdown stayed open: %+v", got)
		}
	}
	// The loop ends on OpenCode; the text filter narrows within it.
	a.onOpenCodeModelFilterChange("sonnet")
	if v := a.openCodePanelView(); !v.ModelNoMatch || v.ModelLabel != selected {
		t.Fatalf("combined filter: noMatch=%v label=%q", v.ModelNoMatch, v.ModelLabel)
	}
}
