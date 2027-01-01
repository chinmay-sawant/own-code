package app

import (
	"bytes"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/termui"
)

// The expected strings below are the output of the hand-written builders the
// generated subtemplates replaced, byte for byte.

const hostile = `<a b="c">&'`
const hostileEsc = `&lt;a b=&#34;c&#34;&gt;&amp;&#39;`

func TestTerminalBodyFragment(t *testing.T) {
	session := []terminalTabRow{{ID: 1}}
	cases := []struct {
		name string
		view terminalView
		want string
	}{
		{"no sessions", terminalView{}, `<span class="term-empty">Open a session with +</span>`},
		{"no rows", terminalView{Sessions: session}, ``},
		{"segments", terminalView{Sessions: session, Rows: []termui.Row{
			{},
			{Segments: []termui.Segment{
				{Text: hostile, Class: hostile},
				{Text: "fg", Class: "a", Foreground: hostile},
				{Text: "bg", Class: "b", Background: "#000000"},
				{Text: hostile, Class: "c", Foreground: "#ffffff", Background: hostile, LinkPath: hostile, LinkLine: 7},
				{Text: "col", Class: "d", LinkPath: "a.go", LinkLine: 3, LinkCol: 9},
			}},
		}}, `<div class="term-row"></div><div class="term-row">` +
			`<span class="t-` + hostileEsc + `">` + hostileEsc + `</span>` +
			`<span class="t-a" style="color:` + hostileEsc + `;">fg</span>` +
			`<span class="t-b" style="background-color:#000000;">bg</span>` +
			`<button class="term-link t-c" style="color:#ffffff;background-color:` + hostileEsc + `;" id="term-link-1-3" data-action="term-link:1:3" type="button" tabindex="-1" title="` + hostileEsc + `:7">` + hostileEsc + `</button>` +
			`<button class="term-link t-d" id="term-link-1-4" data-action="term-link:1:4" type="button" tabindex="-1" title="a.go:3:9">col</button>` +
			`</div>`},
	}
	for _, tc := range cases {
		if got := renderTerminalBodyHTML(tc.view); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func openCodeFragmentCases() []struct {
	name string
	view openCodePanelView
	want string
} {
	const copyChat = `<div class="opencode-copy-chat"><button class="btn" id="opencode-copy-chat" data-action="opencode-panel-copy-chat" type="button" title="Copy the whole chat as Markdown, to share it">Copy chat</button></div>`
	article := func(role, id, label, rest string) string {
		return `<article class="opencode-message role-` + role + `" id="opencode-message-` + id + `"><b>` + label + `</b>` + rest + `</article>`
	}
	return []struct {
		name string
		view openCodePanelView
		want string
	}{
		{"no session", openCodePanelView{}, `<div class="opencode-transcript-empty">Choose or create a local session.</div>`},
		{"empty session", openCodePanelView{SelectedID: "s"}, `<div class="opencode-transcript-empty">No saved messages yet. Send a message to start.</div>`},
		{"messages", openCodePanelView{Messages: []openCodePanelMessageRow{
			{ID: "1", Role: "user", Body: "<p>raw &amp; kept</p>"},
			{ID: "2", Role: "tool", Note: hostile},
			{ID: "3", Role: "system"},
			{ID: "4", Role: "turn"},
			{ID: hostile, Role: "assistant", Body: "<p>ok</p>", Note: "n"},
			{ID: "6", Role: hostile},
		}}, article("user", "1", "You", "<p>raw &amp; kept</p>") +
			article("tool", "2", "Tool", `<span class="opencode-message-note">`+hostileEsc+`</span>`) +
			article("system", "3", "Notice", "") +
			article("turn", "4", "Turn", "") +
			article("assistant", hostileEsc, "Assistant", `<p>ok</p><span class="opencode-message-note">n</span><button class="opencode-mini opencode-copy" id="opencode-copy-`+hostileEsc+`" data-action="opencode-panel-copy:`+hostileEsc+`" type="button" title="Copy this reply">Copy</button>`) +
			article(hostileEsc, "6", "You", "") + copyChat},
		{"proposals", openCodePanelView{
			Proposals: []openCodePanelProposalRow{{Change: hostile, Path: hostile, Diff: hostile}},
			AgentProposals: []openCodePanelAgentProposalRow{
				{ID: hostile, Change: hostile, Path: hostile, Diff: hostile, Note: hostile},
				{ID: "p2", Change: "M", Path: "a.go", Diff: "+x\n-y"},
			},
		}, `<div class="opencode-transcript-empty">Choose or create a local session.</div>` +
			`<section class="opencode-proposals" aria-label="Isolated proposal snapshot"><header><b>Isolated proposal snapshot</b><span>Read-only</span></header>` +
			`<article class="opencode-proposal-file"><h3><span>` + hostileEsc + `</span>` + hostileEsc + `</h3><pre>` + hostileEsc + `</pre></article></section>` +
			`<section class="opencode-proposals opencode-agent-proposals" aria-label="Agent proposals"><header><b>Agent proposals</b><span>Not applied until you accept</span></header>` +
			agentProposalWant(hostileEsc, hostileEsc, hostileEsc, hostileEsc, `<span class="opencode-message-note">`+hostileEsc+`</span>`) +
			agentProposalWant("p2", "M", "a.go", "+x\n-y", "") +
			`</section>`},
	}
}

func agentProposalWant(id, change, path, diff, note string) string {
	return `<article class="opencode-proposal-file" id="` + id + `"><h3><span>` + change + `</span>` + path + `</h3><pre>` + diff + `</pre>` + note +
		`<div class="opencode-prompt-tools"><button class="btn" id="` + id + `-review" data-action="opencode-proposal-review:` + id + `" type="button">Review hunks</button><button class="btn" id="` + id + `-reject" data-action="opencode-proposal-reject:` + id + `" type="button">Reject</button><button class="btn primary" id="` + id + `-accept" data-action="opencode-proposal-accept:` + id + `" type="button">Accept</button></div></article>`
}

func TestOpenCodeTranscriptFragment(t *testing.T) {
	for _, tc := range openCodeFragmentCases() {
		if got := renderOpenCodeTranscriptHTML(tc.view); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// A patched fragment and a full frame must carry the same markup.
func TestFragmentsAppearInFullPage(t *testing.T) {
	term := terminalView{Open: true, Sessions: []terminalTabRow{{ID: 1}}, Rows: []termui.Row{{Segments: []termui.Segment{{Text: hostile, Class: "a"}}}}}
	for _, tc := range openCodeFragmentCases() {
		panel := tc.view
		panel.Open = true
		var page bytes.Buffer
		writeAppPageBuf(&page, &View{Terminal: term, OpenCodePanel: panel})
		for _, fragment := range []string{renderTerminalBodyHTML(term), renderOpenCodeTranscriptHTML(panel)} {
			if !strings.Contains(page.String(), fragment) {
				t.Errorf("%s: full page lacks fragment %q", tc.name, fragment)
			}
		}
	}
}
