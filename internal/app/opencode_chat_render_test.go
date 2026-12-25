package app

import (
	"strings"
	"testing"
)

func TestMarkdownTableRuleAndNestedBullet(t *testing.T) {
	got := string(renderOpenCodeMarkdown("| Name | Value |\n|---|:--:|\n| `a|b` | x \\| <y> |\n| short |\n\n---\n- one\n  - two\nplain a | b"))
	for _, want := range []string{
		"<th>Name</th><th>Value</th>",
		`<td><span class="md-ic">a|b</span></td><td>x | &lt;y&gt;</td>`,
		"<td>short</td><td></td></tr></table>",
		`<div class="md-hr"></div>`,
		`<p class="md-li nested">&bull; two</p>`,
		`<p class="md-p">plain a | b</p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestChatTextHoldsWhatWasSaid(t *testing.T) {
	got := openCodeChatText([]openCodeTranscriptMessage{
		{Role: "user", Text: "explain" + openCodeContextMarker + ": 1 source(s)]\n\n--- file a.go (lines 1-2, version abc) ---\nFILE BODY\n--- end of context attachments ---"},
		{Role: "assistant", Text: "first"},
		{Role: "tool", Text: "read_file"},
		{Role: "assistant", Text: "second"},
		{Role: "turn", Text: "model · Completed"},
	})
	want := "## You\n\nexplain\n\n_Attached: file a.go (lines 1-2)_\n\n## Assistant\n\nfirst\n\nsecond"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestCopyButtonsAreClickable(t *testing.T) {
	a, ctx := longTranscriptApp(t)
	for _, c := range []struct{ id, title string }{{"opencode-copy-m39", "Reply copied"}, {"opencode-copy-chat", "Chat copied"}} {
		a.clearToast()
		clickCentre(t, a, ctx, c.id)
		if a.toast.Title != c.title && a.toast.Title != "Cannot copy" {
			t.Fatalf("%s: toast %q", c.id, a.toast.Title)
		}
	}
}
